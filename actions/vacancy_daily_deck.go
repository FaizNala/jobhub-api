package actions

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"go.laravel.com/model"

	"app/app/scraper"
	"app/models"
)

type DailyDeckInput struct {
	Limit           int
	CVDocumentID    int64
	ExcludePipeline bool
}

type DailyDeckCVSummary struct {
	ID           int64  `json:"id"`
	Title        string `json:"title"`
	TargetRole   string `json:"target_role"`
	IsPrimary    bool   `json:"is_primary"`
	MatchedCount int    `json:"matched_count"`
}

type DailyDeckResult struct {
	Items          []models.Vacancy     `json:"items"`
	ActiveCVs      []DailyDeckCVSummary `json:"active_cvs"`
	MultiCVEnabled bool                 `json:"multi_cv_enabled"`
}

func LoadUserMatchingCVs(
	ctx context.Context,
	user *models.User,
	requestedCVID int64,
) (*models.CandidateProfile, []models.CVDocument, *models.CVDocument, ResolvedEntitlements, error) {
	ent, err := ResolveEntitlements(ctx, user.ID)
	if err != nil {
		return nil, nil, nil, ent, err
	}

	profile, err := GetOrBuildCandidateProfile(ctx, user)
	if err != nil {
		return nil, nil, nil, ent, err
	}

	if requestedCVID > 0 {
		doc, findErr := FindOwnedCVDocument(ctx, user, requestedCVID)
		if findErr != nil {
			return nil, nil, nil, ent, findErr
		}
		var primary *models.CVDocument
		if doc.IsPrimary {
			p := doc
			primary = &p
		}
		return profile, []models.CVDocument{doc}, primary, ent, nil
	}

	baseDocs, err := model.Query[models.CVDocument]().
		WhereEq("user_id", user.ID).
		WhereEq("kind", models.CVKindBase).
		WhereNull("archived_at").
		OrderByDesc("is_primary").
		OrderBy("id").
		Get(ctx)
	if err != nil {
		return nil, nil, nil, ent, fmt.Errorf("load matching base cvs: %w", err)
	}

	roIDs := computeReadOnlyBaseCVIDs(baseDocs, ent.MaxBaseCVs)
	var primary *models.CVDocument
	eligible := make([]models.CVDocument, 0, len(baseDocs))
	for i := range baseDocs {
		if _, ro := roIDs[baseDocs[i].ID]; ro {
			baseDocs[i].IsReadOnly = true
		}
		if baseDocs[i].IsPrimary {
			p := baseDocs[i]
			primary = &p
		}
		if !ent.MultiCVMatching {
			if baseDocs[i].IsPrimary {
				eligible = append(eligible, baseDocs[i])
			}
			continue
		}
		if !baseDocs[i].IsReadOnly && (baseDocs[i].IsPrimary || baseDocs[i].IncludeInMatching) {
			eligible = append(eligible, baseDocs[i])
		}
	}

	return profile, eligible, primary, ent, nil
}

// ScoreVacancyForCV computes a normalized 0-100 relevance score for a single CV using its own overrides.
func ScoreVacancyForCV(
	v models.Vacancy,
	profile *models.CandidateProfile,
	cv *models.CVDocument,
	targetCountries map[string]struct{},
) (int, []string, bool) {
	roleTokens := make(map[string]struct{})
	skillTokens := make(map[string]struct{})
	skillLabels := make(map[string]string)

	addRoleWords := func(raw string) {
		for _, tok := range splitMeaningfulWords(raw) {
			roleTokens[tok] = struct{}{}
		}
	}
	addSkillList := func(items []string) {
		for _, item := range items {
			trimmed := strings.TrimSpace(item)
			if trimmed == "" {
				continue
			}
			lower := strings.ToLower(trimmed)
			if !isRankingStopWord(lower) {
				skillLabels[lower] = trimmed
			}
			for _, tok := range splitMeaningfulWords(trimmed) {
				skillTokens[tok] = struct{}{}
				if _, exists := skillLabels[tok]; !exists {
					skillLabels[tok] = trimmed
				}
			}
		}
	}

	var workModels []string
	var minSalaryMonthlyUSD int64
	if profile != nil && profile.Preferences != nil {
		workModels = profile.Preferences.V.WorkModels
		if profile.Preferences.V.SalaryMin != nil && *profile.Preferences.V.SalaryMin > 0 {
			minSalaryMonthlyUSD = scraper.EstimateMonthlyUSD(
				*profile.Preferences.V.SalaryMin,
				profile.Preferences.V.SalaryCurrency,
				profile.Preferences.V.SalaryPeriod,
			)
		}
	}

	if cv != nil {
		addRoleWords(cv.TargetRole)
		addRoleWords(cv.Headline)
		addSkillList(cv.HardSkills.V)
		addSkillList(cv.Skills.V)
		if cv.WorkplaceTypesOverride != nil && len(cv.WorkplaceTypesOverride.V) > 0 {
			workModels = cv.WorkplaceTypesOverride.V
		}
		if cv.SalaryMinOverride != nil && *cv.SalaryMinOverride > 0 {
			curr := "IDR"
			period := "monthly"
			if profile != nil && profile.Preferences != nil {
				curr = cmp.Or(profile.Preferences.V.SalaryCurrency, curr)
				period = cmp.Or(profile.Preferences.V.SalaryPeriod, period)
			}
			minSalaryMonthlyUSD = scraper.EstimateMonthlyUSD(*cv.SalaryMinOverride, curr, period)
		}
	} else if profile != nil {
		addRoleWords(profile.Headline)
		if profile.Preferences != nil {
			for _, r := range profile.Preferences.V.TargetRoles {
				addRoleWords(r)
			}
		}
		addSkillList(profile.HardSkills.V)
		addSkillList(profile.Skills.V)
	}

	// 1. Role / title alignment (up to 35 pts).
	titleTokens := splitMeaningfulWords(v.Title + " " + v.Category)
	roleHits := 0
	seenRole := make(map[string]struct{})
	for _, tok := range titleTokens {
		if _, dup := seenRole[tok]; dup {
			continue
		}
		seenRole[tok] = struct{}{}
		if _, hit := roleTokens[tok]; hit {
			roleHits++
		}
	}
	roleAligned := roleHits > 0
	roleScore := 0
	if roleHits >= 2 {
		roleScore = 35
	} else if roleHits == 1 {
		roleScore = 24
	}

	// 2. Skill / tag / requirement overlap (up to 35 pts).
	vacSkillFields := make([]string, 0, len(v.Tags.V)+len(v.Requirements.V)+1)
	vacSkillFields = append(vacSkillFields, v.Tags.V...)
	vacSkillFields = append(vacSkillFields, v.Requirements.V...)
	vacSkillFields = append(vacSkillFields, v.Title)

	matchedSkills := make([]string, 0, 5)
	seenMatchedSkill := make(map[string]struct{})
	skillHits := 0
	for _, field := range vacSkillFields {
		for _, tok := range splitMeaningfulWords(field) {
			if _, hit := skillTokens[tok]; !hit {
				continue
			}
			if _, dup := seenMatchedSkill[tok]; dup {
				continue
			}
			seenMatchedSkill[tok] = struct{}{}
			skillHits++
			if len(matchedSkills) < 5 {
				label := cmp.Or(skillLabels[tok], tok)
				if !slices.ContainsFunc(matchedSkills, func(s string) bool { return strings.EqualFold(s, label) }) {
					matchedSkills = append(matchedSkills, label)
				}
			}
		}
	}
	skillScore := min(35, skillHits*10)

	// 3. Location / country compatibility (up to 15 pts).
	locationScore := 5
	if v.CountryCode != nil && *v.CountryCode != "" {
		if _, ok := targetCountries[strings.ToUpper(*v.CountryCode)]; ok {
			locationScore = 15
		} else if len(targetCountries) > 0 {
			locationScore = 0
		}
	} else if v.WorkplaceType == models.WorkplaceRemote {
		locationScore = 10
	}

	// 4. Workplace type match (up to 10 pts).
	workplaceScore := 5
	if len(workModels) > 0 {
		workplaceScore = 0
		for _, wm := range workModels {
			if strings.EqualFold(strings.TrimSpace(wm), v.WorkplaceType) {
				workplaceScore = 10
				break
			}
		}
	}

	// 5. Salary floor match (up to 5 pts).
	salaryScore := 3
	if minSalaryMonthlyUSD > 0 && v.SalaryCurrency != nil && (v.SalaryMax != nil || v.SalaryMin != nil) {
		amt := int64(0)
		if v.SalaryMax != nil {
			amt = *v.SalaryMax
		} else if v.SalaryMin != nil {
			amt = *v.SalaryMin
		}
		estUSD := scraper.EstimateMonthlyUSD(amt, *v.SalaryCurrency, derefPtrStr(v.SalaryPeriod))
		if estUSD >= minSalaryMonthlyUSD {
			salaryScore = 5
		} else {
			salaryScore = 0
		}
	}

	total := min(100, max(0, roleScore+skillScore+locationScore+workplaceScore+salaryScore))
	return total, matchedSkills, roleAligned
}

func AnnotateVacanciesWithMatchMeta(
	vacancies []models.Vacancy,
	profile *models.CandidateProfile,
	eligibleCVs []models.CVDocument,
) {
	if len(vacancies) == 0 {
		return
	}
	var targetCountries map[string]struct{}
	if profile != nil {
		targetCountries = extractProfileCountries(profile)
	}

	for i := range vacancies {
		if len(eligibleCVs) == 0 {
			score, matchedSkills, roleAligned := ScoreVacancyForCV(vacancies[i], profile, nil, targetCountries)
			vacancies[i].MatchMeta = &models.VacancyMatchMeta{
				Score:         score,
				IsFallback:    !roleAligned,
				MatchedSkills: matchedSkills,
			}
			continue
		}

		bestIdx := 0
		bestScore := -1
		var bestSkills []string
		bestAligned := false
		for j := range eligibleCVs {
			cv := &eligibleCVs[j]
			score, skills, aligned := ScoreVacancyForCV(vacancies[i], profile, cv, targetCountries)
			better := score > bestScore
			if score == bestScore {
				cur := &eligibleCVs[bestIdx]
				if cv.IsPrimary && !cur.IsPrimary {
					better = true
				} else if cv.IsPrimary == cur.IsPrimary && cv.ID < cur.ID {
					better = true
				}
			}
			if better {
				bestIdx = j
				bestScore = score
				bestSkills = skills
				bestAligned = aligned
			}
		}

		winner := eligibleCVs[bestIdx]
		winID := winner.ID
		vacancies[i].MatchMeta = &models.VacancyMatchMeta{
			Score:          bestScore,
			MatchedCVID:    &winID,
			MatchedCVTitle: winner.Title,
			MatchedCVRole:  winner.TargetRole,
			IsFallback:     winner.IsPrimary && !bestAligned,
			MatchedSkills:  bestSkills,
		}
	}
}

func BuildDailyMatchDeck(ctx context.Context, user *models.User, input DailyDeckInput) (*DailyDeckResult, error) {
	limit := input.Limit
	if limit <= 0 {
		limit = 20
	}
	if limit > 50 {
		limit = 50
	}

	profile, eligibleCVs, _, ent, err := LoadUserMatchingCVs(ctx, user, input.CVDocumentID)
	if err != nil {
		return nil, err
	}

	excludedVacancyIDs := make(map[int64]struct{})
	if input.ExcludePipeline {
		if rows, pErr := model.Query[models.PipelineItem]().
			WhereEq("user_id", user.ID).
			Get(ctx); pErr == nil {
			for _, row := range rows {
				if row.VacancyID > 0 {
					excludedVacancyIDs[row.VacancyID] = struct{}{}
				}
			}
		}
	}

	pool, err := model.Query[models.Vacancy]().
		WhereEq("is_active", true).
		OrderByRaw("posted_at_ts DESC NULLS LAST").
		OrderByDesc("id").
		Limit(300).
		Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("query daily deck pool: %w", err)
	}

	targetCountries := extractProfileCountries(profile)
	candidates := make([]models.Vacancy, 0, len(pool))
	for _, v := range pool {
		if _, excluded := excludedVacancyIDs[v.ID]; excluded {
			continue
		}
		if len(targetCountries) > 0 && !vacancyCompatibleWithCountries(v, targetCountries) {
			continue
		}
		candidates = append(candidates, v)
	}

	AnnotateVacanciesWithMatchMeta(candidates, profile, eligibleCVs)
	slices.SortStableFunc(candidates, func(a, b models.Vacancy) int {
		aScore, bScore := 0, 0
		if a.MatchMeta != nil {
			aScore = a.MatchMeta.Score
		}
		if b.MatchMeta != nil {
			bScore = b.MatchMeta.Score
		}
		if aScore != bScore {
			return cmp.Compare(bScore, aScore)
		}
		if a.PostedAtTS != nil || b.PostedAtTS != nil {
			if a.PostedAtTS == nil {
				return 1
			}
			if b.PostedAtTS == nil {
				return -1
			}
			if !a.PostedAtTS.Equal(*b.PostedAtTS) {
				if a.PostedAtTS.After(*b.PostedAtTS) {
					return -1
				}
				return 1
			}
		}
		return cmp.Compare(b.ID, a.ID)
	})

	ordered := candidates
	if ent.MultiCVMatching && input.CVDocumentID == 0 && len(eligibleCVs) > 1 {
		ordered = interleaveVacanciesByCV(candidates, eligibleCVs)
	}
	ordered = CapConsecutiveCompany(ordered, 2)
	if len(ordered) > limit {
		ordered = ordered[:limit]
	}

	countsByCV := make(map[int64]int, len(eligibleCVs))
	for _, v := range ordered {
		if v.MatchMeta != nil && v.MatchMeta.MatchedCVID != nil {
			countsByCV[*v.MatchMeta.MatchedCVID]++
		}
	}

	summaries := make([]DailyDeckCVSummary, 0, len(eligibleCVs))
	for _, d := range eligibleCVs {
		summaries = append(summaries, DailyDeckCVSummary{
			ID:           d.ID,
			Title:        d.Title,
			TargetRole:   d.TargetRole,
			IsPrimary:    d.IsPrimary,
			MatchedCount: countsByCV[d.ID],
		})
	}

	return &DailyDeckResult{
		Items:          ordered,
		ActiveCVs:      summaries,
		MultiCVEnabled: ent.MultiCVMatching && len(eligibleCVs) > 1,
	}, nil
}

// interleaveVacanciesByCV round-robins matches across active Role CVs so high-volume roles cannot bury secondary ones.
func interleaveVacanciesByCV(items []models.Vacancy, cvs []models.CVDocument) []models.Vacancy {
	queues := make(map[int64][]models.Vacancy, len(cvs))
	order := make([]int64, 0, len(cvs))
	for _, cv := range cvs {
		order = append(order, cv.ID)
	}
	var unassigned []models.Vacancy
	for _, v := range items {
		if v.MatchMeta != nil && v.MatchMeta.MatchedCVID != nil {
			id := *v.MatchMeta.MatchedCVID
			queues[id] = append(queues[id], v)
		} else {
			unassigned = append(unassigned, v)
		}
	}

	out := make([]models.Vacancy, 0, len(items))
	for len(out)+len(unassigned) < len(items) {
		progressed := false
		for _, id := range order {
			q := queues[id]
			if len(q) == 0 {
				continue
			}
			out = append(out, q[0])
			queues[id] = q[1:]
			progressed = true
		}
		if !progressed {
			break
		}
	}
	return append(out, unassigned...)
}

func CapConsecutiveCompany(items []models.Vacancy, maxConsecutive int) []models.Vacancy {
	if len(items) <= maxConsecutive || maxConsecutive <= 0 {
		return items
	}
	out := make([]models.Vacancy, 0, len(items))
	deferred := make([]models.Vacancy, 0)
	lastCompany := ""
	streak := 0

	for _, item := range items {
		comp := strings.ToLower(strings.TrimSpace(item.Company))
		if comp != "" && comp == lastCompany && streak >= maxConsecutive {
			deferred = append(deferred, item)
			continue
		}
		out = append(out, item)
		if comp == lastCompany {
			streak++
		} else {
			lastCompany = comp
			streak = 1
		}
	}
	return append(out, deferred...)
}
