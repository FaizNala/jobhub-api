package actions

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"go.laravel.com/model"

	"app/app/ai"
	"app/app/scraper"
	"app/models"
)

type HunterSearchResult struct {
	Vacancies   []models.Vacancy
	StrictCount int
	Relaxed     bool
}

var countryLevelLocations = map[string]struct{}{
	"indonesia": {}, "id": {},
	"singapore": {}, "sg": {},
	"malaysia": {}, "my": {},
	"philippines": {}, "ph": {},
	"vietnam": {}, "vn": {},
	"india": {}, "in": {},
	"japan": {}, "jp": {},
	"australia": {}, "au": {},
	"united states": {}, "usa": {}, "us": {},
	"united kingdom": {}, "uk": {}, "gb": {},
	"germany": {}, "de": {},
	"netherlands": {}, "nl": {},
	"remote": {}, "worldwide": {}, "global": {}, "anywhere": {}, "all": {},
	"remote / worldwide": {}, "remote / flexible": {}, "remote (global)": {},
}

var cityAliases = map[string]string{
	"jogja":           "yogyakarta",
	"jogjakarta":      "yogyakarta",
	"sby":             "surabaya",
	"bdg":             "bandung",
	"jkt":             "jakarta",
	"tangsel":         "tangerang selatan",
	"south tangerang": "tangerang selatan",
	"jaksel":          "jakarta selatan",
	"south jakarta":   "jakarta selatan",
	"jakpus":          "jakarta pusat",
	"central jakarta": "jakarta pusat",
	"jakbar":          "jakarta barat",
	"west jakarta":    "jakarta barat",
	"jaktim":          "jakarta timur",
	"east jakarta":    "jakarta timur",
	"jakut":           "jakarta utara",
	"north jakarta":   "jakarta utara",
	"surakarta":       "solo",
}

func cityMatchVariants(canonical string) []string {
	switch canonical {
	case "jakarta selatan":
		return []string{"jakarta selatan", "south jakarta"}
	case "jakarta pusat":
		return []string{"jakarta pusat", "central jakarta"}
	case "jakarta barat":
		return []string{"jakarta barat", "west jakarta"}
	case "jakarta timur":
		return []string{"jakarta timur", "east jakarta"}
	case "jakarta utara":
		return []string{"jakarta utara", "north jakarta"}
	case "tangerang selatan":
		return []string{"tangerang selatan", "south tangerang"}
	case "solo":
		return []string{"solo", "surakarta"}
	case "yogyakarta":
		return []string{"yogyakarta", "jogja"}
	default:
		if canonical == "" {
			return nil
		}
		return []string{canonical}
	}
}

func locationMatchesCity(locLower, specificCity string) bool {
	for _, variant := range cityMatchVariants(specificCity) {
		if strings.Contains(locLower, variant) {
			return true
		}
	}
	return false
}

func isGlobalRemoteLocation(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "remote", "worldwide", "global", "anywhere", "remote / worldwide", "remote / flexible", "remote (global)":
		return true
	default:
		return false
	}
}

func isGlobalScopeLocation(raw string) bool {
	return isGlobalRemoteLocation(raw) || strings.EqualFold(strings.TrimSpace(raw), "all")
}

func isCountryLevelLocation(raw string) bool {
	cleaned := strings.ToLower(strings.TrimSpace(raw))
	if cleaned == "" {
		return true
	}
	_, ok := countryLevelLocations[cleaned]
	return ok
}

func extractSpecificCity(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || isCountryLevelLocation(trimmed) || isGlobalScopeLocation(trimmed) {
		return ""
	}
	part := strings.ToLower(strings.TrimSpace(strings.Split(trimmed, ",")[0]))
	for _, prefix := range []string{"kota ", "kab. ", "kabupaten "} {
		if strings.HasPrefix(part, prefix) {
			part = strings.TrimSpace(strings.TrimPrefix(part, prefix))
			break
		}
	}
	if part == "" || isCountryLevelLocation(part) || isGlobalScopeLocation(part) {
		return ""
	}
	if canonical, ok := cityAliases[part]; ok {
		return canonical
	}
	return part
}

func searchHunterVacancies(ctx context.Context, intent ai.HunterIntent) ([]models.Vacancy, error) {
	res, err := searchHunterVacanciesDetailed(ctx, intent, nil)
	if err != nil {
		return nil, err
	}
	return res.Vacancies, nil
}

// SearchHunterVacanciesDetailed executes tiered vacancy search for Hunter and reports whether filters were relaxed.
func SearchHunterVacanciesDetailed(ctx context.Context, intent ai.HunterIntent, boostIDs []int64) (HunterSearchResult, error) {
	return searchHunterVacanciesDetailed(ctx, intent, boostIDs)
}

func searchHunterVacanciesDetailed(ctx context.Context, intent ai.HunterIntent, boostIDs []int64) (HunterSearchResult, error) {
	boostSet := make(map[int64]struct{}, len(boostIDs))
	cleanBoostIDs := make([]int64, 0, len(boostIDs))
	for _, id := range boostIDs {
		if id > 0 {
			if _, ok := boostSet[id]; !ok {
				boostSet[id] = struct{}{}
				cleanBoostIDs = append(cleanBoostIDs, id)
			}
		}
	}

	specificCity := extractSpecificCity(intent.Location)
	scoutQueryTokens := strings.Fields(strings.ToLower(shapeLiveScoutQuery(intent)))
	effectiveWorkplace := intent.WorkplaceType
	if effectiveWorkplace == "" && isGlobalRemoteLocation(intent.Location) {
		effectiveWorkplace = models.WorkplaceRemote
	}
	isStrictGlobalOnly := isGlobalRemoteLocation(intent.Location) && !strings.EqualFold(strings.TrimSpace(intent.Location), "remote")

	runQuery := func(withCategory, withWorkplace, withLocation, cityStrict, withKeywords bool) ([]models.Vacancy, error) {
		q := model.Query[models.Vacancy]().WhereEq("is_active", true)

		if withWorkplace && effectiveWorkplace != "" {
			q = q.WhereEq("workplace_type", effectiveWorkplace)
		}
		if withCategory && intent.Category != "" {
			q = q.WhereEq("category", intent.Category)
		}
		if withLocation && isStrictGlobalOnly && cityStrict {
			q = q.WhereNull("country_code")
		}
		if withLocation && intent.Location != "" && !isGlobalScopeLocation(intent.Location) {
			countryCode := scraper.InferCountryCode(intent.Location)
			if specificCity != "" && cityStrict {
				variants := cityMatchVariants(specificCity)
				q = q.WhereGroup(func(group *model.Builder[models.Vacancy]) *model.Builder[models.Vacancy] {
					for i, variant := range variants {
						pat := "%" + variant + "%"
						if i == 0 {
							group = group.WhereLike("location", pat, false)
						} else {
							group = group.OrWhereLike("location", pat, false)
						}
					}
					if effectiveWorkplace == models.WorkplaceRemote {
						group = group.OrWhereGroup(func(rem *model.Builder[models.Vacancy]) *model.Builder[models.Vacancy] {
							return rem.WhereEq("workplace_type", models.WorkplaceRemote).WhereNull("country_code")
						})
					}
					return group
				})
			} else if countryCode != nil {
				cc := *countryCode
				locPattern := "%" + intent.Location + "%"
				q = q.WhereGroup(func(group *model.Builder[models.Vacancy]) *model.Builder[models.Vacancy] {
					group = group.WhereEq("country_code", cc).OrWhereLike("location", locPattern, false)
					if effectiveWorkplace == "" || effectiveWorkplace == models.WorkplaceRemote {
						group = group.OrWhereGroup(func(rem *model.Builder[models.Vacancy]) *model.Builder[models.Vacancy] {
							return rem.WhereEq("workplace_type", models.WorkplaceRemote).WhereNull("country_code")
						})
					}
					return group
				})
			} else {
				locPattern := "%" + intent.Location + "%"
				q = q.WhereLike("location", locPattern, false)
			}
		}

		candidates, err := q.
			OrderByRaw("last_seen_at DESC NULLS LAST").
			OrderByDesc("is_featured").
			OrderByDesc("id").
			Limit(250).
			Get(ctx)
		if err != nil {
			return nil, err
		}

		if len(cleanBoostIDs) > 0 {
			present := make(map[int64]struct{}, len(candidates))
			for _, v := range candidates {
				present[v.ID] = struct{}{}
			}
			missing := make([]int64, 0, len(cleanBoostIDs))
			for _, id := range cleanBoostIDs {
				if _, ok := present[id]; !ok {
					missing = append(missing, id)
				}
			}
			if len(missing) > 0 {
				if extra, eErr := model.Query[models.Vacancy]().
					WhereEq("is_active", true).
					WhereIn("id", missing).
					Get(ctx); eErr == nil {
					for _, v := range extra {
						if withCategory && intent.Category != "" && !strings.EqualFold(v.Category, intent.Category) {
							continue
						}
						if withWorkplace && effectiveWorkplace != "" && !strings.EqualFold(v.WorkplaceType, effectiveWorkplace) {
							continue
						}
						if withLocation && isStrictGlobalOnly && cityStrict && v.CountryCode != nil {
							continue
						}
						if withLocation && intent.Location != "" && !isGlobalScopeLocation(intent.Location) {
							isGlobalRemote := v.WorkplaceType == models.WorkplaceRemote && v.CountryCode == nil
							locLower := strings.ToLower(v.Location)
							if specificCity != "" && cityStrict {
								matchesCity := locationMatchesCity(locLower, specificCity)
								if !matchesCity && !(isGlobalRemote && effectiveWorkplace == models.WorkplaceRemote) {
									continue
								}
							} else if cc := scraper.InferCountryCode(intent.Location); cc != nil {
								matchesCC := v.CountryCode != nil && strings.EqualFold(*v.CountryCode, *cc)
								matchesLoc := strings.Contains(locLower, strings.ToLower(intent.Location))
								if !matchesCC && !matchesLoc && !isGlobalRemote {
									continue
								}
							} else if !strings.Contains(locLower, strings.ToLower(intent.Location)) {
								continue
							}
						}
						candidates = append(candidates, v)
					}
				}
			}
		}

		if !withKeywords || len(intent.Keywords) == 0 {
			if len(candidates) > 8 {
				return candidates[:8], nil
			}
			return candidates, nil
		}

		return filterAndRankHunterVacanciesWithOptions(
			candidates,
			intent.Keywords,
			8,
			boostSet,
			scoutQueryTokens,
			specificCity,
		), nil
	}

	items, err := runQuery(true, true, true, true, true)
	if err != nil {
		return HunterSearchResult{}, fmt.Errorf("search hunter vacancies: %w", err)
	}
	if len(items) > 0 {
		return HunterSearchResult{Vacancies: items, StrictCount: len(items), Relaxed: false}, nil
	}

	if intent.Category != "" {
		if relaxed, rErr := runQuery(false, true, true, true, true); rErr == nil && len(relaxed) > 0 {
			return HunterSearchResult{Vacancies: relaxed, StrictCount: 0, Relaxed: true}, nil
		}
	}
	if specificCity != "" || isStrictGlobalOnly {
		if relaxed, rErr := runQuery(false, true, true, false, true); rErr == nil && len(relaxed) > 0 {
			return HunterSearchResult{Vacancies: relaxed, StrictCount: 0, Relaxed: true}, nil
		}
	}
	if (intent.WorkplaceType != "" || intent.Location != "") && len(intent.Keywords) > 0 {
		if relaxed, rErr := runQuery(false, false, false, false, true); rErr == nil && len(relaxed) > 0 {
			return HunterSearchResult{Vacancies: relaxed, StrictCount: 0, Relaxed: true}, nil
		}
	}

	return HunterSearchResult{Vacancies: []models.Vacancy{}, StrictCount: 0, Relaxed: false}, nil
}

type scoredVacancy struct {
	vacancy models.Vacancy
	score   int
}

func filterAndRankHunterVacancies(candidates []models.Vacancy, keywords []string, limit int) []models.Vacancy {
	return filterAndRankHunterVacanciesWithOptions(candidates, keywords, limit, nil, nil, "")
}

func filterAndRankHunterVacanciesWithOptions(
	candidates []models.Vacancy,
	keywords []string,
	limit int,
	boostSet map[int64]struct{},
	scoutTokens []string,
	specificCity string,
) []models.Vacancy {
	normKeywords := make([]string, 0, len(keywords))
	for _, kw := range keywords {
		if k := strings.ToLower(strings.TrimSpace(kw)); k != "" {
			normKeywords = append(normKeywords, k)
		}
	}
	if len(normKeywords) == 0 {
		if len(candidates) > limit {
			return candidates[:limit]
		}
		return candidates
	}

	scored := make([]scoredVacancy, 0, len(candidates))
	for _, v := range candidates {
		s := scoreVacancyByKeywords(v, normKeywords)
		_, boosted := boostSet[v.ID]
		if s == 0 && boosted && isVacancyUnhydratedOrTeaser(v) && len(scoutTokens) > 0 {
			// Allow freshly scouted unhydrated rows only when a core shaped token matches title, company, or tags.
			primary := strings.ToLower(v.Title + " " + v.Company + " " + strings.Join(v.Tags.V, " "))
			for _, tok := range scoutTokens {
				if containsToken(primary, tok) {
					s = 1
					break
				}
			}
		}
		if s > 0 {
			if boosted {
				s += 1
			}
			if specificCity != "" && locationMatchesCity(strings.ToLower(v.Location), specificCity) {
				s += 4
			}
			scored = append(scored, scoredVacancy{vacancy: v, score: s})
		}
	}
	slices.SortStableFunc(scored, func(a, b scoredVacancy) int {
		return cmp.Compare(b.score, a.score)
	})

	out := make([]models.Vacancy, 0, min(len(scored), limit))
	for _, entry := range scored {
		out = append(out, entry.vacancy)
		if len(out) >= limit {
			break
		}
	}
	return out
}

func containsToken(haystack, needle string) bool {
	if needle == "" || haystack == "" {
		return false
	}
	if len(needle) > 3 {
		return strings.Contains(haystack, needle)
	}
	// Word-boundary matching prevents short terms like "go" or "ui" from matching "good" or "build".
	start := 0
	for {
		idx := strings.Index(haystack[start:], needle)
		if idx < 0 {
			return false
		}
		abs := start + idx
		leftOK := abs == 0 || !isWordChar(rune(haystack[abs-1]))
		end := abs + len(needle)
		rightOK := end >= len(haystack) || !isWordChar(rune(haystack[end]))
		if leftOK && rightOK {
			return true
		}
		start = abs + 1
	}
}

func isWordChar(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r)
}

func scoreVacancyByKeywords(v models.Vacancy, keywords []string) int {
	titleLower := strings.ToLower(v.Title)
	companyLower := strings.ToLower(v.Company)
	tagsLower := strings.ToLower(strings.Join(v.Tags.V, " "))
	reqsLower := strings.ToLower(strings.Join(v.Requirements.V, " "))
	descLower := ""
	if v.Description != nil {
		descLower = strings.ToLower(*v.Description)
	}

	total := 0
	for _, kw := range keywords {
		hit := 0
		if containsToken(titleLower, kw) {
			hit += 4
		}
		if containsToken(companyLower, kw) {
			hit += 4
		}
		if containsToken(tagsLower, kw) {
			hit += 3
		}
		if containsToken(reqsLower, kw) {
			hit += 2
		}
		if descLower != "" && containsToken(descLower, kw) {
			hit += 1
		}
		total += hit
	}
	return total
}

func buildLegacySearchSummaryPrompt(vacancies []models.Vacancy) string {
	if len(vacancies) == 0 {
		return "The vacancy search returned 0 active matches. Reply naturally in the user's language and suggest 1 practical adjustment."
	}
	var b strings.Builder
	b.WriteString("Matched active vacancies from database:\n")
	for i, v := range vacancies {
		fmt.Fprintf(&b, "%d. #%d %s @ %s (%s, %s, %s)\n", i+1, v.ID, v.Title, v.Company, v.Location, v.WorkplaceType, v.Salary)
	}
	b.WriteString("Summarize these matches naturally in the user's language.")
	return b.String()
}

func enqueueHunterDemand(ctx context.Context, intent ai.HunterIntent, markSynced ...bool) {
	query := shapeLiveScoutQuery(intent)
	if query == "" {
		query = intent.Category
	}
	if query == "" {
		return
	}
	synced := len(markSynced) > 0 && markSynced[0]
	_ = RecordScrapeDemand(ctx, ScrapeDemandInput{
		Query:         query,
		Location:      intent.Location,
		CountryCode:   scraper.InferCountryCode(intent.Location),
		WorkplaceType: intent.WorkplaceType,
		Category:      intent.Category,
		MarkSynced:    synced,
	})
}

func pluralizeRole(n int) string {
	if n == 1 {
		return "role"
	}
	return "roles"
}
