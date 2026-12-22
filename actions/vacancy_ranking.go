package actions

import (
	"slices"
	"strings"
	"unicode"

	"app/app/scraper"
	"app/models"
)

// RankVacanciesForProfile filters incompatible foreign On-Site roles and ranks vacancies by candidate preferences.
func RankVacanciesForProfile(vacancies []models.Vacancy, profile *models.CandidateProfile) []models.Vacancy {
	if profile == nil || len(vacancies) == 0 {
		return vacancies
	}

	targetCountries := extractProfileCountries(profile)
	var preferredWorkModels []string
	var profileTokens map[string]struct{}
	var minSalaryMonthlyUSD int64

	if profile.Preferences != nil {
		preferredWorkModels = profile.Preferences.V.WorkModels
		profileTokens = collectProfileTokens(profile)
		if profile.Preferences.V.SalaryMin != nil && *profile.Preferences.V.SalaryMin > 0 {
			minSalaryMonthlyUSD = scraper.EstimateMonthlyUSD(
				*profile.Preferences.V.SalaryMin,
				profile.Preferences.V.SalaryCurrency,
				profile.Preferences.V.SalaryPeriod,
			)
		}
	} else {
		profileTokens = collectProfileTokens(profile)
	}

	filtered := vacancies
	if len(targetCountries) > 0 {
		subset := make([]models.Vacancy, 0, len(vacancies))
		for _, v := range vacancies {
			if vacancyCompatibleWithCountries(v, targetCountries) {
				subset = append(subset, v)
			}
		}
		if len(subset) > 0 {
			filtered = subset
		}
	}

	type scoredVacancy struct {
		vacancy models.Vacancy
		score   int
	}
	scored := make([]scoredVacancy, 0, len(filtered))
	for _, v := range filtered {
		scored = append(scored, scoredVacancy{
			vacancy: v,
			score:   scoreVacancyForProfile(v, targetCountries, preferredWorkModels, profileTokens, minSalaryMonthlyUSD),
		})
	}

	slices.SortStableFunc(scored, func(a, b scoredVacancy) int {
		if a.score != b.score {
			if a.score > b.score {
				return -1
			}
			return 1
		}
		if a.vacancy.ID != b.vacancy.ID {
			if a.vacancy.ID > b.vacancy.ID {
				return -1
			}
			return 1
		}
		return 0
	})

	out := make([]models.Vacancy, len(scored))
	for i, s := range scored {
		out[i] = s.vacancy
	}
	return out
}

func ExtractProfileCountries(profile *models.CandidateProfile) map[string]struct{} {
	return extractProfileCountries(profile)
}

func extractProfileCountries(profile *models.CandidateProfile) map[string]struct{} {
	countries := make(map[string]struct{})
	candidates := make([]string, 0, 6)
	if profile.Preferences != nil {
		candidates = append(candidates, profile.Preferences.V.TargetLocations...)
	}
	if strings.TrimSpace(profile.Location) != "" {
		candidates = append(candidates, profile.Location)
	}

	for _, loc := range candidates {
		lower := strings.ToLower(strings.TrimSpace(loc))
		if lower == "" ||
			strings.Contains(lower, "flexible") ||
			strings.Contains(lower, "worldwide") ||
			strings.Contains(lower, "anywhere") ||
			strings.Contains(lower, "global") {
			continue
		}
		if cc := scraper.InferCountryCode(loc); cc != nil && *cc != "" {
			countries[*cc] = struct{}{}
		}
	}
	return countries
}

func vacancyCompatibleWithCountries(v models.Vacancy, targetCountries map[string]struct{}) bool {
	if v.CountryCode == nil || *v.CountryCode == "" {
		return true
	}
	if _, ok := targetCountries[strings.ToUpper(*v.CountryCode)]; ok {
		return true
	}
	// Strictly filter out foreign On-Site/Hybrid roles and country-locked foreign Remote listings when user specified concrete countries.
	return false
}

func scoreVacancyForProfile(
	v models.Vacancy,
	targetCountries map[string]struct{},
	workModels []string,
	profileTokens map[string]struct{},
	minSalaryMonthlyUSD int64,
) int {
	score := 0

	if v.CountryCode != nil && *v.CountryCode != "" {
		if _, ok := targetCountries[strings.ToUpper(*v.CountryCode)]; ok {
			score += 40
		}
	} else if v.WorkplaceType == models.WorkplaceRemote {
		score += 25
	}

	for _, wm := range workModels {
		if strings.EqualFold(strings.TrimSpace(wm), v.WorkplaceType) {
			score += 25
			break
		}
	}

	if len(profileTokens) > 0 {
		matches := 0
		roleFields := append([]string{v.Title, v.Category}, v.Tags.V...)
		seenVacancyToken := make(map[string]struct{})
		for _, field := range roleFields {
			for _, tok := range splitMeaningfulWords(field) {
				if _, already := seenVacancyToken[tok]; already {
					continue
				}
				seenVacancyToken[tok] = struct{}{}
				if _, hit := profileTokens[tok]; hit {
					matches++
					if matches >= 4 {
						break
					}
				}
			}
		}
		score += matches * 8
	}

	if minSalaryMonthlyUSD > 0 && v.SalaryCurrency != nil && (v.SalaryMax != nil || v.SalaryMin != nil) {
		var amt int64
		if v.SalaryMax != nil {
			amt = *v.SalaryMax
		} else if v.SalaryMin != nil {
			amt = *v.SalaryMin
		}
		estUSD := scraper.EstimateMonthlyUSD(amt, *v.SalaryCurrency, derefPtrStr(v.SalaryPeriod))
		if estUSD >= minSalaryMonthlyUSD {
			score += 12
		}
	}

	if v.IsFeatured {
		score += 5
	}
	return score
}

func collectProfileTokens(profile *models.CandidateProfile) map[string]struct{} {
	tokens := make(map[string]struct{})
	sources := make([]string, 0, 16)
	sources = append(sources, profile.Headline)
	sources = append(sources, profile.Skills.V...)
	sources = append(sources, profile.HardSkills.V...)
	if profile.Preferences != nil {
		sources = append(sources, profile.Preferences.V.TargetRoles...)
	}
	for _, src := range sources {
		for _, tok := range splitMeaningfulWords(src) {
			tokens[tok] = struct{}{}
		}
	}
	return tokens
}

var rankingStopWords = map[string]struct{}{
	"the": {}, "and": {}, "for": {}, "with": {}, "from": {}, "this": {}, "that": {},
	"our": {}, "you": {}, "your": {}, "are": {}, "will": {}, "have": {}, "has": {},
	"into": {}, "over": {}, "all": {}, "any": {}, "new": {}, "role": {}, "job": {},
	"work": {}, "team": {}, "based": {}, "full": {}, "part": {}, "time": {},
	"di": {}, "dan": {}, "atau": {}, "untuk": {}, "yang": {}, "dengan": {}, "dari": {},
	"pada": {}, "ke": {}, "in": {}, "of": {}, "to": {}, "at": {}, "on": {}, "by": {},
	"an": {}, "as": {}, "is": {}, "be": {}, "or": {}, "pt": {}, "cv": {}, "tbk": {},
	"inc": {}, "ltd": {}, "llc": {}, "co": {}, "corp": {},
}

var shortAllowedTokens = map[string]struct{}{
	"go": {}, "c": {}, "r": {}, "ai": {}, "ui": {}, "ux": {}, "qa": {}, "pm": {},
	"hr": {}, "it": {}, "bi": {}, "ml": {}, "db": {}, "js": {}, "ts": {},
}

func isRankingStopWord(tok string) bool {
	if _, banned := rankingStopWords[tok]; banned {
		return true
	}
	if len(tok) <= 2 {
		_, allowed := shortAllowedTokens[tok]
		return !allowed
	}
	return false
}

func splitMeaningfulWords(raw string) []string {
	parts := strings.FieldsFunc(strings.ToLower(raw), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	out := make([]string, 0, len(parts))
	for _, tok := range parts {
		if !isRankingStopWord(tok) {
			out = append(out, tok)
		}
	}
	return out
}

func derefPtrStr(ptr *string) string {
	if ptr == nil {
		return ""
	}
	return *ptr
}
