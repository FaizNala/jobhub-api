package ats

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

type CandidateSnapshot struct {
	FullName            string
	Location            string
	Email               string
	Skills              []string
	HardSkills          []string
	SoftSkills          []string
	TargetRoles         []string
	Headline            string
	Summary             string
	ExperienceCount     int
	ExperienceHeaders   []string
	ExperienceHighlight []string
	ProjectTexts        []string
	OrganizationTexts   []string
	EducationTexts      []string
	CertificationTexts  []string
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

// Quantified pattern covers EN/ID metrics and non-tech units while excluding dosages like 20mg or 100ml.
var quantifiedHighlightRegexp = regexp.MustCompile(`(?i)(?:[$€£]\s*\d|\brp\.?\s*\d|\bidr\s*\d|\busd\s*\d|\d[\d.,]*\s*%|\bp(?:95|99)\b|\b\d[\d.,]*\+?\s*(?:k|m|b|x|jt|juta|rb|ribu|tps|records?|pasien|patients?|pelanggan|customers?|guests?|users?|klien|clients?|outlets?|cabang|cups?|orders?|tiket|tickets?|sku|jam|hours?|requests?|ms|detik|seconds?|menit|minutes?)\b)`)

var bulletPlaceholderRegexp = regexp.MustCompile(`(?i)(?:\[\s*(?:x|n|\d*\s*isi\s*angka|jumlah|metric|angka|number)\s*\]%?|\btbd\b|\bpending measurement\b|\bsupply verified figure\b|\bbelum terukur\b|\bmasih dalam pengukuran\b|\btambahkan metrik\b|\bakan dilengkapi\b|\bxxx+\b)`)

var canonicalSynonyms = [][]string{
	{"go", "golang"},
	{"k8s", "kubernetes"},
	{"postgres", "postgresql"},
	{"js", "javascript"},
	{"ts", "typescript"},
	{"reactjs", "react", "react.js"},
	{"nodejs", "node.js", "node"},
	{"nextjs", "next.js"},
	{"aws", "amazon web services"},
	{"gcp", "google cloud", "google cloud platform"},
	{"pos", "point of sale"},
	{"sop", "standard operating procedure"},
	{"pelayanan pelanggan", "customer service"},
	{"qa", "quality assurance"},
	{"llm", "large language model", "large language models"},
	{"ml", "machine learning"},
	{"ai", "artificial intelligence"},
	{"ci/cd", "cicd", "continuous integration"},
	{"microservice", "microservices"},
}

var synonymMap = func() map[string][]string {
	m := make(map[string][]string)
	for _, group := range canonicalSynonyms {
		for _, term := range group {
			m[term] = group
		}
	}
	return m
}()

var genericSingleWordSkills = map[string]struct{}{
	"design": {}, "data": {}, "go": {}, "c": {}, "r": {}, "ai": {},
	"cloud": {}, "sales": {}, "lead": {}, "manager": {}, "system": {},
	"product": {}, "service": {}, "team": {}, "web": {}, "app": {},
	"api": {}, "apis": {}, "sql": {}, "database": {}, "testing": {},
	"security": {}, "code": {}, "engineering": {}, "software": {},
	"backend": {}, "frontend": {}, "fullstack": {}, "architecture": {},
}

func ScoreMatch(candidate CandidateSnapshot, vacancy VacancySnapshot) MatchResult {
	targetTerms := collectTargetTerms(vacancy)
	candidateText := buildCandidateCorpus(candidate)
	corpusTokens := tokenizeSet(candidateText)

	matched := make([]string, 0, len(targetTerms))
	missing := make([]string, 0, len(targetTerms))

	for _, term := range targetTerms {
		if matchesCandidate(term, candidateText, corpusTokens, candidate) {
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

// ComputeGeneralCVScore scores overall CV completeness on a deterministic 0-100 rubric aligned with the frontend.
func ComputeGeneralCVScore(c CandidateSnapshot) int {
	score := 0

	// 1. Identity & Contact (15 pts)
	if strings.TrimSpace(c.FullName) != "" {
		score += 5
	}
	if strings.TrimSpace(c.Headline) != "" {
		score += 5
	}
	if strings.TrimSpace(c.Email) != "" {
		score += 5
	}

	// 2. Professional Summary (15 pts) with softened rune-based steps.
	summaryRunes := len([]rune(strings.TrimSpace(c.Summary)))
	if summaryRunes >= 80 {
		score += 15
	} else if summaryRunes >= 40 {
		score += 10
	} else if summaryRunes > 0 {
		score += 5
	}

	// 3. Work Experience (30 pts) based on actual bullets only, never Role/Company headers.
	expCount := c.ExperienceCount
	if expCount == 0 && len(c.ExperienceHighlight) > 0 {
		expCount = 1
	}
	cleanBullets := 0
	hasQuantified := false
	for _, h := range c.ExperienceHighlight {
		trimmed := strings.TrimSpace(h)
		if trimmed == "" {
			continue
		}
		if bulletPlaceholderRegexp.MatchString(trimmed) {
			continue
		}
		cleanBullets++
		if quantifiedHighlightRegexp.MatchString(trimmed) {
			hasQuantified = true
		}
	}
	if expCount >= 2 && hasQuantified && cleanBullets >= 4 {
		score += 30
	} else if expCount >= 1 && (hasQuantified || cleanBullets >= 3) {
		score += 24
	} else if expCount >= 1 && cleanBullets >= 1 {
		score += 16
	} else if expCount >= 1 {
		score += 8
	}

	// 4. Hard & Soft Skills (20 pts)
	hardCount := len(c.HardSkills)
	if hardCount == 0 {
		hardCount = len(c.Skills)
	}
	softCount := len(c.SoftSkills)
	if hardCount >= 4 && softCount >= 2 {
		score += 20
	} else if hardCount >= 3 || softCount >= 2 {
		score += 12
	} else if hardCount >= 1 || softCount >= 1 {
		score += 4
	}

	// 5. Education (10 pts)
	if len(c.EducationTexts) >= 1 {
		score += 10
	}

	// 6. Supporting Proof: Projects, Organizations, or Certifications (10 pts)
	if len(c.ProjectTexts) >= 1 || len(c.OrganizationTexts) >= 1 || len(c.CertificationTexts) >= 1 {
		score += 10
	}

	return min(100, max(0, score))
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
		if isScrapedHeadingRequirement(req) {
			continue
		}
		add(req)
	}
	if strings.TrimSpace(v.Description) != "" {
		descLower := strings.ToLower(v.Description)
		addedFromDesc := 0
		hasExplicitTerms := len(out) > 0
		for _, term := range knownDescriptionTerms {
			if hasExplicitTerms && addedFromDesc >= 10 {
				break
			}
			if containsWholePhrase(descLower, term) {
				before := len(out)
				add(term)
				if len(out) > before {
					addedFromDesc++
				}
			}
		}
	}
	if len(out) == 0 && strings.TrimSpace(v.Title) != "" {
		add(v.Title)
	}
	return out
}

func isScrapedHeadingRequirement(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return true
	}
	lower := strings.ToLower(trimmed)
	if strings.HasSuffix(trimmed, ":") {
		return true
	}
	boilerplates := []string{
		"you need to have",
		"in order to",
		"what you'll need",
		"what you will need",
		"requirements",
		"qualifications",
		"persyaratan",
		"kualifikasi",
		"responsibilities",
		"about the role",
	}
	for _, bp := range boilerplates {
		if strings.Contains(lower, bp) && len(strings.Fields(lower)) <= 14 {
			if bp == "in order to" || bp == "you need to have" || bp == "what you'll need" || bp == "what you will need" || bp == "about the role" || len(strings.Fields(lower)) <= 4 {
				return true
			}
		}
	}
	if strings.HasSuffix(trimmed, "...") || strings.HasSuffix(trimmed, "\u2026") {
		hasTech := false
		for _, term := range knownDescriptionTerms {
			if containsWholePhrase(lower, term) {
				hasTech = true
				break
			}
		}
		if !hasTech {
			return true
		}
	}
	return false
}

var knownDescriptionTerms = []string{
	"go", "golang", "python", "java", "javascript", "typescript", "react", "next.js",
	"node.js", "vue", "angular", "flutter", "kotlin", "swift", "php", "laravel", "ruby",
	"rust", "c++", "c#", ".net", "sql", "postgresql", "mysql", "mongodb", "redis",
	"neo4j", "elasticsearch", "docker", "kubernetes", "aws", "gcp", "azure", "terraform",
	"ci/cd", "graphql", "rest", "grpc", "kafka", "rabbitmq", "fastapi", "llm", "rag",
	"machine learning", "ml", "deep learning", "pytorch", "tensorflow", "langchain",
	"microservices", "distributed systems", "system design", "observability", "prometheus",
	"grafana", "figma", "seo", "excel", "tableau", "erp", "crm", "pos", "sop",
	"customer service", "quality assurance", "espresso", "latte art",
}

func buildCandidateCorpus(c CandidateSnapshot) string {
	// Exclude aspirational TargetRoles so desired titles never inflate keyword match scores.
	total := 2 + len(c.Skills) + len(c.HardSkills) + len(c.SoftSkills) +
		len(c.ExperienceHeaders) + len(c.ExperienceHighlight) + len(c.ProjectTexts) +
		len(c.OrganizationTexts) + len(c.EducationTexts) + len(c.CertificationTexts)
	parts := make([]string, 0, total)
	parts = append(parts, c.Headline, c.Summary)
	parts = append(parts, c.Skills...)
	parts = append(parts, c.HardSkills...)
	parts = append(parts, c.SoftSkills...)
	parts = append(parts, c.ExperienceHeaders...)
	parts = append(parts, c.ExperienceHighlight...)
	parts = append(parts, c.ProjectTexts...)
	parts = append(parts, c.OrganizationTexts...)
	parts = append(parts, c.EducationTexts...)
	parts = append(parts, c.CertificationTexts...)
	return strings.ToLower(strings.Join(parts, " | "))
}

var atsStopWords = map[string]struct{}{
	"the": {}, "and": {}, "for": {}, "with": {}, "years": {}, "year": {},
	"experience": {}, "using": {}, "strong": {}, "good": {}, "ability": {},
	"skills": {}, "skill": {}, "dan": {}, "yang": {}, "dengan": {}, "untuk": {},
	"pengalaman": {}, "minimal": {}, "tahun": {}, "level": {}, "in": {}, "of": {}, "to": {},
	"on": {}, "at": {}, "is": {}, "are": {}, "an": {}, "a": {}, "or": {}, "as": {},
	"atau": {}, "build": {}, "building": {}, "design": {}, "designing": {}, "develop": {},
	"developing": {}, "work": {}, "working": {}, "manage": {}, "managing": {},
	"maintain": {}, "maintaining": {}, "hands": {}, "plus": {}, "proven": {},
	"scalable": {}, "proficiency": {}, "proficient": {}, "familiar": {}, "familiarity": {},
	"mampu": {}, "memiliki": {}, "menguasai": {}, "berpengalaman": {}, "diutamakan": {},
}

func isTechTokenChar(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '+' || r == '#'
}

func isBoundaryBlockingChar(r rune, needle string) bool {
	if isTechTokenChar(r) {
		return true
	}
	// Treat hyphen as part of the word for short terms so "Go" does not match "Go-to-Market" or "C" in "C-Suite".
	if r == '-' && len([]rune(needle)) <= 2 {
		return true
	}
	return false
}

func foldTokenVariant(tok string) string {
	switch tok {
	case "front-end":
		return "frontend"
	case "back-end":
		return "backend"
	case "full-stack":
		return "fullstack"
	case "e-commerce":
		return "ecommerce"
	case "micro-services", "micro-service", "microservices":
		return "microservice"
	}
	noHyphen := strings.ReplaceAll(tok, "-", "")
	if noHyphen == "frontend" || noHyphen == "backend" || noHyphen == "fullstack" || noHyphen == "ecommerce" {
		return noHyphen
	}
	if strings.HasSuffix(tok, "apis") && len(tok) == 4 {
		return "api"
	}
	if strings.HasSuffix(tok, "services") && len(tok) > 9 {
		return strings.TrimSuffix(tok, "s")
	}
	return tok
}

func containsLetter(s string) bool {
	for _, r := range s {
		if unicode.IsLetter(r) {
			return true
		}
	}
	return false
}

func tokenizeWords(text string) []string {
	raw := strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		switch r {
		case ' ', '\t', '\n', '\r', ',', ';', ':', '|', '(', ')', '[', ']', '&', '"', '\'':
			return true
		default:
			return false
		}
	})
	out := make([]string, 0, len(raw))
	for _, tok := range raw {
		clean := strings.Trim(tok, ".,-/")
		if clean == "" {
			continue
		}
		out = append(out, clean)
		if folded := foldTokenVariant(clean); folded != clean {
			out = append(out, folded)
		}
		// Preserve leading-dot terms like ".net" while also matching slash-separated pairs like "rest/graphql".
		if strings.HasPrefix(tok, ".") && len(tok) > 1 {
			trimmed := strings.TrimRight(tok, ".,-/")
			if trimmed != clean {
				out = append(out, trimmed)
			}
		}
		if strings.Contains(clean, "/") {
			for _, part := range strings.Split(clean, "/") {
				if p := strings.Trim(part, ".,-"); p != "" {
					out = append(out, p)
					if fp := foldTokenVariant(p); fp != p {
						out = append(out, fp)
					}
				}
			}
		}
	}
	return out
}

func tokenizeSet(text string) map[string]struct{} {
	toks := tokenizeWords(text)
	set := make(map[string]struct{}, len(toks))
	for _, t := range toks {
		set[t] = struct{}{}
		if group, ok := synonymMap[t]; ok {
			for _, alt := range group {
				set[alt] = struct{}{}
			}
		}
	}
	return set
}

// containsWholePhrase prevents short terms like "go" or "java" from matching inside "google" or "javascript".
func containsWholePhrase(haystack, needle string) bool {
	needle = strings.TrimSpace(strings.ToLower(needle))
	if needle == "" || haystack == "" {
		return false
	}
	offset := 0
	for {
		idx := strings.Index(haystack[offset:], needle)
		if idx < 0 {
			return false
		}
		start := offset + idx
		end := start + len(needle)

		beforeOK := true
		if start > 0 {
			prev, _ := utf8.DecodeLastRuneInString(haystack[:start])
			if isBoundaryBlockingChar(prev, needle) {
				beforeOK = false
			}
		}
		afterOK := true
		if end < len(haystack) {
			next, _ := utf8.DecodeRuneInString(haystack[end:])
			if isBoundaryBlockingChar(next, needle) {
				afterOK = false
			}
		}
		if beforeOK && afterOK {
			return true
		}
		_, size := utf8.DecodeRuneInString(haystack[start:])
		offset = start + size
	}
}

func termVariants(lower string) []string {
	variants := []string{lower}
	if folded := foldTokenVariant(lower); folded != lower {
		variants = append(variants, folded)
	}
	if group, ok := synonymMap[lower]; ok {
		variants = append(variants, group...)
	}
	return variants
}

func matchOrAlternatives(lower, corpus string, corpusTokens map[string]struct{}, c CandidateSnapshot) bool {
	if !strings.Contains(lower, " or ") && !strings.Contains(lower, " atau ") {
		return false
	}
	// Do not turn comma-separated AND lists into OR alternatives.
	if strings.Contains(lower, ",") {
		return false
	}
	normalized := strings.ReplaceAll(lower, " atau ", " or ")
	parts := strings.Split(normalized, " or ")
	valid := 0
	for _, p := range parts {
		alt := strings.TrimSpace(p)
		if alt == "" || !containsLetter(alt) {
			continue
		}
		if _, stop := atsStopWords[alt]; stop {
			continue
		}
		valid++
		for _, v := range termVariants(alt) {
			if containsWholePhrase(corpus, v) {
				return true
			}
			if _, ok := corpusTokens[v]; ok && len(strings.Fields(v)) == 1 {
				return true
			}
		}
	}
	return false
}

func matchesCandidate(term, corpus string, corpusTokens map[string]struct{}, c CandidateSnapshot) bool {
	lower := strings.ToLower(strings.TrimSpace(term))
	if lower == "" {
		return false
	}
	for _, variant := range termVariants(lower) {
		if containsWholePhrase(corpus, variant) {
			return true
		}
	}
	if matchOrAlternatives(lower, corpus, corpusTokens, c) {
		return true
	}

	rawWords := strings.Fields(strings.NewReplacer(",", " ", ";", " ", "(", " ", ")", " ", "&", " ").Replace(lower))

	// Block generic single-word skills from reverse-matching broader requirements like "Design" in "System Design".
	for _, list := range [][]string{c.Skills, c.HardSkills, c.SoftSkills} {
		for _, skill := range list {
			s := strings.ToLower(strings.TrimSpace(skill))
			if s == "" {
				continue
			}
			for _, sv := range termVariants(s) {
				for _, tv := range termVariants(lower) {
					if containsWholePhrase(sv, tv) {
						return true
					}
					if len(rawWords) <= 2 && len(strings.Fields(tv)) >= 2 && len(strings.Fields(sv)) == 1 {
						if _, generic := genericSingleWordSkills[sv]; generic {
							continue
						}
					}
					if len(rawWords) <= 2 && containsWholePhrase(tv, sv) {
						return true
					}
				}
			}
		}
	}

	if len(rawWords) >= 3 {
		significant := make([]string, 0, len(rawWords))
		seen := make(map[string]struct{}, len(rawWords))
		for _, tok := range tokenizeWords(lower) {
			if len([]rune(tok)) < 2 || !containsLetter(tok) {
				continue
			}
			if _, stop := atsStopWords[tok]; stop {
				continue
			}
			canon := foldTokenVariant(tok)
			if _, dup := seen[canon]; dup {
				continue
			}
			seen[canon] = struct{}{}
			significant = append(significant, canon)
		}
		if len(significant) > 0 {
			matched := 0
			for _, tok := range significant {
				if _, ok := corpusTokens[tok]; ok {
					matched++
				}
			}
			// Require >= 60% of significant terms so a single common word cannot match a whole requirement.
			if matched*10 >= len(significant)*6 {
				return true
			}
		}
	}

	return false
}

func computeScore(matchedCount, totalCount int, c CandidateSnapshot) int {
	if totalCount == 0 {
		return ComputeGeneralCVScore(c)
	}

	ratio := float64(matchedCount) / float64(totalCount)
	return min(100, max(0, int(ratio*100+0.5)))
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
