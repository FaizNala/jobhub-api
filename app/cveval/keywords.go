package cveval

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

var (
	leadingListMarkerRegexp  = regexp.MustCompile(`^(?:[-*\x{2022}]|\d+[.)])\s+`)
	leadingDurationReqRegexp = regexp.MustCompile(`(?i)^\d+\s*\+?\s*(?:years?|yrs?|tahun|months?|bulan)\b`)
	trailingParensRegexp     = regexp.MustCompile(`\s*\(([^()]+)\)\s*$`)
	proseSpacesRegexp        = regexp.MustCompile(`\s+`)

	bannedSkillSubstrings = []string{
		"years of",
		"tahun pengalaman",
		"experience with",
		"experience in",
		"demonstrated",
		"ability to",
		"strong understanding",
		"proficiency in",
		"familiarity with",
		"knowledge of",
		"case study",
		"deployment proof",
		"must have",
		"required",
		"named specifically",
		"human-escalation",
		"fallback patterns",
	}
)

// SanitizeSkillTerms keeps only concise, real skill or tooling terms and rejects JD prose clauses.
func SanitizeSkillTerms(raw []string, maxItems int) []string {
	out := make([]string, 0, len(raw))
	seen := make(map[string]struct{}, len(raw))

	for _, item := range raw {
		term := normalizeSkillCandidate(item)
		if term == "" {
			continue
		}
		key := strings.ToLower(term)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, term)
		if maxItems > 0 && len(out) >= maxItems {
			break
		}
	}
	return out
}

func normalizeSkillCandidate(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	s = leadingListMarkerRegexp.ReplaceAllString(s, "")
	s = proseSpacesRegexp.ReplaceAllString(strings.TrimSpace(s), " ")
	if s == "" {
		return ""
	}

	if m := trailingParensRegexp.FindStringSubmatchIndex(s); len(m) == 4 {
		inner := strings.TrimSpace(s[m[2]:m[3]])
		if utf8.RuneCountInString(inner) > 18 {
			s = strings.TrimSpace(s[:m[0]])
		}
	}
	if s == "" {
		return ""
	}
	if strings.HasSuffix(s, ".") || strings.HasSuffix(s, ";") {
		return ""
	}
	if leadingDurationReqRegexp.MatchString(s) {
		return ""
	}

	lower := strings.ToLower(s)
	for _, banned := range bannedSkillSubstrings {
		if strings.Contains(lower, banned) {
			return ""
		}
	}

	runeCount := utf8.RuneCountInString(s)
	if runeCount < 2 || runeCount > 48 {
		return ""
	}
	if len(strings.Fields(s)) > 5 {
		return ""
	}
	return s
}
