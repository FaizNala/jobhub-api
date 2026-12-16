package ats

import (
	"fmt"
	"slices"
	"strings"
)

type CandidateSnapshot struct {
	Skills              []string
	HardSkills          []string
	SoftSkills          []string
	TargetRoles         []string
	Headline            string
	Summary             string
	ExperienceHighlight []string
}

type VacancySnapshot struct {
	Title        string
	Company      string
	Tags         []string
	Requirements []string
	Description  string
}

type MatchResult struct {
	Score           int      `json:"score"`
	MatchedKeywords []string `json:"matched_keywords"`
	MissingKeywords []string `json:"missing_keywords"`
	Suggestions     []string `json:"suggestions"`
}

func ScoreMatch(candidate CandidateSnapshot, vacancy VacancySnapshot) MatchResult {
	targetTerms := collectTargetTerms(vacancy)
	candidateText := buildCandidateCorpus(candidate)

	matched := make([]string, 0, len(targetTerms))
	missing := make([]string, 0, len(targetTerms))

	for _, term := range targetTerms {
		if matchesCandidate(term, candidateText, candidate) {
			matched = append(matched, term)
		} else {
			missing = append(missing, term)
		}
	}

	score := computeScore(len(matched), len(targetTerms), candidate)
	suggestions := buildSuggestions(vacancy.Company, missing, len(candidate.ExperienceHighlight))

	return MatchResult{
		Score:           score,
		MatchedKeywords: matched,
		MissingKeywords: missing,
		Suggestions:     suggestions,
	}
}

func collectTargetTerms(v VacancySnapshot) []string {
	seen := make(map[string]struct{})
	out := make([]string, 0, len(v.Tags)+len(v.Requirements))

	add := func(raw string) {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			return
		}
		key := strings.ToLower(trimmed)
		if _, exists := seen[key]; exists {
			return
		}
		seen[key] = struct{}{}
		out = append(out, trimmed)
	}

	for _, tag := range v.Tags {
		add(tag)
	}
	for _, req := range v.Requirements {
		add(req)
	}
	if len(out) == 0 && strings.TrimSpace(v.Title) != "" {
		add(v.Title)
	}
	return out
}

func buildCandidateCorpus(c CandidateSnapshot) string {
	parts := make([]string, 0, 2+len(c.Skills)+len(c.HardSkills)+len(c.SoftSkills)+len(c.TargetRoles)+len(c.ExperienceHighlight))
	parts = append(parts, c.Headline, c.Summary)
	parts = append(parts, c.Skills...)
	parts = append(parts, c.HardSkills...)
	parts = append(parts, c.SoftSkills...)
	parts = append(parts, c.TargetRoles...)
	parts = append(parts, c.ExperienceHighlight...)
	return strings.ToLower(strings.Join(parts, " | "))
}

var atsStopWords = map[string]struct{}{
	"the": {}, "and": {}, "for": {}, "with": {}, "years": {}, "year": {},
	"experience": {}, "using": {}, "strong": {}, "good": {}, "ability": {},
	"skills": {}, "skill": {}, "dan": {}, "yang": {}, "dengan": {}, "untuk": {},
	"pengalaman": {}, "minimal": {}, "tahun": {}, "senior": {}, "junior": {},
	"mid": {}, "level": {}, "lead": {}, "staff": {}, "in": {}, "of": {}, "to": {},
}

func tokenizeWords(text string) []string {
	return strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		switch r {
		case ' ', '\t', '\n', '\r', ',', '.', ';', ':', '/', '|', '(', ')', '[', ']', '&', '-':
			return true
		default:
			return false
		}
	})
}

func matchesCandidate(term, corpus string, c CandidateSnapshot) bool {
	lower := strings.ToLower(term)
	if strings.Contains(corpus, lower) {
		return true
	}

	// Compare individual skills bi-directionally for partial matches like "React Native" vs "React Native & Expo".
	for _, list := range [][]string{c.Skills, c.HardSkills, c.SoftSkills, c.TargetRoles} {
		for _, skill := range list {
			s := strings.ToLower(strings.TrimSpace(skill))
			if s != "" && (strings.Contains(s, lower) || strings.Contains(lower, s)) {
				return true
			}
		}
	}

	termWords := tokenizeWords(lower)
	if len(termWords) >= 3 {
		for _, list := range [][]string{c.Skills, c.HardSkills, c.SoftSkills, c.TargetRoles} {
			for _, entry := range list {
				for _, tok := range tokenizeWords(entry) {
					if len([]rune(tok)) < 2 {
						continue
					}
					if _, stop := atsStopWords[tok]; stop {
						continue
					}
					if slices.Contains(termWords, tok) {
						return true
					}
				}
			}
		}
	}

	return false
}

func computeScore(matchedCount, totalCount int, c CandidateSnapshot) int {
	if totalCount == 0 {
		if len(c.Skills)+len(c.HardSkills) > 0 {
			return 75
		}
		return 50
	}

	ratio := float64(matchedCount) / float64(totalCount)
	base := int(ratio*75 + 0.5)
	profileBonus := 0
	if strings.TrimSpace(c.Headline) != "" {
		profileBonus += 5
	}
	if len(strings.TrimSpace(c.Summary)) >= 80 {
		profileBonus += 10
	}
	if len(c.ExperienceHighlight) > 0 {
		profileBonus += 10
	}

	score := min(100, base+profileBonus)
	return max(0, score)
}

func buildSuggestions(company string, missing []string, highlightCount int) []string {
	suggestions := make([]string, 0, 3)
	if len(missing) > 0 {
		top := missing
		if len(top) > 3 {
			top = top[:3]
		}
		suggestions = append(suggestions, fmt.Sprintf("Add concrete evidence for missing keywords: %s.", strings.Join(top, ", ")))
	}
	if company != "" {
		suggestions = append(suggestions, fmt.Sprintf("Highlight production achievements relevant to %s.", company))
	}
	if highlightCount == 0 {
		suggestions = append(suggestions, "Include quantified impact metrics (%, latency, revenue, or scale) in work experience bullets.")
	}
	slices.Sort(suggestions)
	return suggestions
}
