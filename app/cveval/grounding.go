package cveval

import (
	"math"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"app/models"
)

var (
	placeholderRegexp = regexp.MustCompile(`(?i)(?:\[\s*(?:x|n|isi\s+angka|jumlah|metric|angka|number|tbd)\s*\]%?|\btbd\b|\bpending\s+measurement\b|\bsupply\s+verified\s+figure\b|\bbelum\s+terukur\b|\bmasih\s+dalam\s+pengukuran\b|\btambahkan\s+metrik\b|\bakan\s+dilengkapi\b|\bxxx+\b)`)

	// Tech/version tokens whose digits should not trigger unverified numeric claim flags.
	// Compliance and SLA tokens (ISO 27001, WCAG, 24/7, p95, p99) stay checked against the baseline.
	techVersionWhitelistRegexp = regexp.MustCompile(`(?i)\b(?:oauth\s*2(?:\.0)?|http/?[123]|http\s*[1-5]\d{2}|vue\s*\d|go\s*1\.\d+|golang\s*1\.\d+|java\s*\d+|node(?:\.js)?\s*\d+|python\s*3(?:\.\d+)?|postgresql\s*\d+|postgres\s*\d+|mysql\s*\d+|es20\d{2}|web3|b2b|b2c|s1|d3|d4|3m|ipv[46]|tls\s*1\.[23]|k8s|i18n|l10n|a11y|f&b|4g|5g|c\+\+17|c\+\+20)\b`)

	// Quantified signal for optional impact bonus, aligned with app/ats.
	impactSignalRegexp = regexp.MustCompile(`(?i)(?:[$€£]\s*\d|\brp\.?\s*\d|\bidr\s*\d|\busd\s*\d|\d[\d.,]*\s*%|\bp(?:95|99)\b|\b\d[\d.,]*\+?\s*(?:k|m|b|x|jt|juta|rb|ribu|tps|records?|pasien|patients?|pelanggan|customers?|guests?|users?|klien|clients?|outlets?|cabang|cups?|orders?|tiket|tickets?|sku|jam|hours?|requests?|ms|detik|seconds?|menit|minutes?)\b)`)

	numericTokenRegexp = regexp.MustCompile(`(?i)(?:(?P<curr>rp\.?|idr|usd|[$€£])\s*)?(?P<num>\d[\d.,]*)(?P<plus>\+)?(?:\s*(?P<unit>%|x\b|k\b|m\b|b\b|miliar\b|jt\b|juta\b|rb\b|ribu\b|billion\b|million\b|thousand\b|years?\b|tahun\b|months?\b|bulan\b|days?\b|hari\b|weeks?\b|minggu\b|hours?\b|jam\b|minutes?\b|menit\b|sec(?:onds?)?\b|detik\b|ms\b|teams?\b|tim\b|engineers?\b|members?\b|anggota\b|people\b|orang\b|outlets?\b|cabang\b|clients?\b|klien\b|hospitals?\b|clusters?\b|services?\b|microservices?\b|endpoints?\b|pipelines?\b|models?\b|sprints?\b|regions?\b|projects?\b|proyek\b|users?\b|guests?\b|customers?\b|pelanggan\b|pasien\b|records?\b|cups?\b|orders?\b|gb\b|tb\b|mb\b|rps\b|tps\b|qps\b))?`)
)

var techSynonymGroups = [][]string{
	{"go", "golang"},
	{"k8s", "kubernetes"},
	{"postgres", "postgresql"},
	{"js", "javascript"},
	{"ts", "typescript"},
	{"react", "reactjs", "react.js"},
	{"node", "node.js", "nodejs"},
	{"next.js", "nextjs"},
	{"aws", "amazon web services"},
	{"gcp", "google cloud", "google cloud platform"},
	{"llm", "large language model", "large language models"},
	{"ml", "machine learning"},
	{"ai", "artificial intelligence"},
	{"ci/cd", "cicd", "continuous integration"},
	{"microservice", "microservices"},
}

var techSynonymMap = func() map[string][]string {
	m := make(map[string][]string)
	for _, group := range techSynonymGroups {
		for _, term := range group {
			m[term] = group
		}
	}
	return m
}()

var curatedTechLexicon = []string{
	"python", "java", "rust", "c++", "c#", "ruby", "scala", "swift", "kotlin",
	"llm", "rag", "langchain", "pytorch", "tensorflow", "scikit-learn", "openai",
	"hugging face", "machine learning", "deep learning", "ai integration",
	"aws", "gcp", "azure", "kubernetes", "terraform", "helm", "kafka", "rabbitmq",
	"redis", "graphql", "grpc", "ci/cd", "jenkins", "github actions", "gitlab ci",
	"prometheus", "grafana", "datadog", "opentelemetry", "elasticsearch", "mongodb",
	"cassandra", "dynamodb", "snowflake", "spark", "airflow", "dbt", "microservices",
	"event-driven", "cqrs", "saga", "optimistic locking", "distributed tracing",
	"service mesh", "istio", "iso 27001", "hipaa", "soc 2", "pci-dss", "gdpr",
	"zero-trust", "observability",
}

type canonicalClaim struct {
	key        string
	baseNumber float64
	hasPlus    bool
	unitClass  string
	rawDisplay string
}

func HasPlaceholder(text string) bool {
	return placeholderRegexp.MatchString(text)
}

func bulletHasQuantifiedSignal(text string) bool {
	return impactSignalRegexp.MatchString(text)
}

// BuildGroundingCorpus aggregates all factual CV fields across identity, skills, and entries.
func BuildGroundingCorpus(profile *models.CandidateProfile, doc *models.CVDocument) string {
	v := resolveCVView(profile, doc)
	var b strings.Builder
	writeBaseCorpus(&b, v)
	for _, e := range v.experiences {
		writeExperienceCorpus(&b, e)
	}
	for _, p := range v.projects {
		writeProjectCorpus(&b, p)
	}
	writeSupportingCorpus(&b, v)
	return b.String()
}

// BuildEntityCorpus scopes numeric grounding to the target experience/project plus identity/skills
// so aggregate summary metrics or metrics from other entries cannot be transplanted.
func BuildEntityCorpus(profile *models.CandidateProfile, doc *models.CVDocument, targetType, sourceID string) string {
	v := resolveCVView(profile, doc)
	tt := strings.ToLower(strings.TrimSpace(targetType))
	sid := strings.TrimSpace(sourceID)
	if sid == "" || (tt != "experience" && tt != "project") {
		return BuildGroundingCorpus(profile, doc)
	}

	var b strings.Builder
	writeScopedIdentityCorpus(&b, v)
	if tt == "experience" {
		for i, e := range v.experiences {
			if entryID(e.ID, "exp", i) == sid {
				writeExperienceCorpus(&b, e)
				break
			}
		}
	} else {
		for i, p := range v.projects {
			if entryID(p.ID, "proj", i) == sid {
				writeProjectCorpus(&b, p)
				break
			}
		}
	}
	// Fail closed to identity+skills when sourceID does not match an existing entry.
	return b.String()
}

func writeScopedIdentityCorpus(b *strings.Builder, v cvView) {
	parts := []string{v.fullName, v.headline, strings.Join(v.skills, " "), strings.Join(v.hardSkills, " "), strings.Join(v.softSkills, " ")}
	b.WriteString(strings.Join(parts, " "))
	b.WriteByte(' ')
}

func writeBaseCorpus(b *strings.Builder, v cvView) {
	parts := []string{v.fullName, v.headline, v.summary, strings.Join(v.skills, " "), strings.Join(v.hardSkills, " "), strings.Join(v.softSkills, " ")}
	b.WriteString(strings.Join(parts, " "))
	b.WriteByte(' ')
}

func writeExperienceCorpus(b *strings.Builder, e models.WorkExperience) {
	b.WriteString(e.Company + " " + e.Role + " " + e.Period + " ")
	b.WriteString(strings.Join(e.Highlights, " "))
	b.WriteByte(' ')
}

func writeProjectCorpus(b *strings.Builder, p models.ProjectItem) {
	b.WriteString(p.Name + " " + p.Role + " " + p.Period + " " + strings.Join(p.TechStack, " ") + " ")
	if p.Overview != nil {
		b.WriteString(*p.Overview + " ")
	}
	if p.Description != nil {
		b.WriteString(*p.Description + " ")
	}
	b.WriteString(strings.Join(p.Highlights, " "))
	b.WriteByte(' ')
}

func writeSupportingCorpus(b *strings.Builder, v cvView) {
	for _, o := range v.organizations {
		b.WriteString(o.Organization + " " + o.Role + " " + o.Period + " " + o.Description + " " + strings.Join(o.Highlights, " ") + " ")
	}
	for _, edu := range v.education {
		b.WriteString(edu.School + " " + edu.Degree + " " + edu.Year + " ")
		if edu.Field != nil {
			b.WriteString(*edu.Field + " ")
		}
		if edu.GPA != nil {
			b.WriteString(*edu.GPA + " ")
		}
		b.WriteString(strings.Join(edu.Highlights, " ") + " ")
	}
	for _, cert := range v.certifications {
		b.WriteString(cert.Name + " " + cert.Issuer + " " + cert.IssueDate + " ")
	}
}

// FindUnverifiedClaims compares canonical numeric claims between baseline and candidate text.
func FindUnverifiedClaims(baseline, candidate string) []string {
	known := extractCanonicalClaims(baseline)
	found := extractCanonicalClaims(candidate)

	var unverified []string
	seen := make(map[string]struct{})
	for _, claim := range found {
		if claimMatchesKnown(claim, known) {
			continue
		}
		if _, dup := seen[claim.key]; dup {
			continue
		}
		seen[claim.key] = struct{}{}
		unverified = append(unverified, claim.rawDisplay)
	}
	return unverified
}

// FindUnverifiedTechClaims flags unowned skills, tools, or missing keywords introduced into candidateText.
func FindUnverifiedTechClaims(ownedCorpus, candidateText string, forbiddenTerms []string) []string {
	ownedLower := strings.ToLower(ownedCorpus)
	candLower := strings.ToLower(candidateText)
	if strings.TrimSpace(candLower) == "" {
		return nil
	}

	var unverified []string
	seen := make(map[string]struct{})
	checkTerm := func(raw string) {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" || len([]rune(trimmed)) < 2 || len(strings.Fields(trimmed)) > 4 {
			return
		}
		key := strings.ToLower(trimmed)
		if _, dup := seen[key]; dup {
			return
		}
		if !HasWholeWord(candLower, key) {
			return
		}
		if termPresentWithSynonyms(ownedLower, key) {
			return
		}
		seen[key] = struct{}{}
		unverified = append(unverified, trimmed)
	}

	for _, term := range forbiddenTerms {
		checkTerm(term)
	}
	for _, term := range curatedTechLexicon {
		checkTerm(term)
	}
	return unverified
}

func termPresentWithSynonyms(haystackLower, termLower string) bool {
	if HasWholeWord(haystackLower, termLower) {
		return true
	}
	if group, ok := techSynonymMap[termLower]; ok {
		for _, alt := range group {
			if HasWholeWord(haystackLower, alt) {
				return true
			}
		}
	}
	return false
}

func claimMatchesKnown(cand canonicalClaim, known []canonicalClaim) bool {
	for _, k := range known {
		if math.Abs(cand.baseNumber-k.baseNumber) > 1e-6 {
			continue
		}
		// Allow dropping "+" (500+ -> 500) while flagging upward invention (500 -> 500+).
		if cand.hasPlus && !k.hasPlus {
			continue
		}
		if cand.unitClass == k.unitClass || (cand.unitClass == "" && k.unitClass == "scale_count") || (k.unitClass == "" && cand.unitClass == "scale_count") {
			return true
		}
	}
	return false
}

func extractCanonicalClaims(text string) []canonicalClaim {
	cleaned := techVersionWhitelistRegexp.ReplaceAllString(text, " ")
	matchIndices := numericTokenRegexp.FindAllStringSubmatchIndex(cleaned, -1)
	currIdx := numericTokenRegexp.SubexpIndex("curr")
	numIdx := numericTokenRegexp.SubexpIndex("num")
	plusIdx := numericTokenRegexp.SubexpIndex("plus")
	unitIdx := numericTokenRegexp.SubexpIndex("unit")

	group := func(idx []int, sub int) string {
		start, end := idx[2*sub], idx[2*sub+1]
		if start < 0 || end < 0 {
			return ""
		}
		return cleaned[start:end]
	}

	var out []canonicalClaim
	for _, idx := range matchIndices {
		matchStart, matchEnd := idx[0], idx[1]
		curr := strings.ToLower(strings.TrimSpace(group(idx, currIdx)))
		rawNum := strings.TrimRight(strings.TrimSpace(group(idx, numIdx)), ".,")
		hasPlus := group(idx, plusIdx) == "+"
		unit := strings.ToLower(strings.TrimSpace(group(idx, unitIdx)))

		if rawNum == "" {
			continue
		}

		// Skip alphanumeric identifiers like V60/S3/EC2/ES6 while preserving p95/p99 SLA claims.
		if curr == "" && matchStart > 0 {
			prev, prevSize := utf8.DecodeLastRuneInString(cleaned[:matchStart])
			if unicode.IsLetter(prev) {
				lowerPrev := unicode.ToLower(prev)
				wordStart := matchStart - prevSize
				beforePrev := true
				if wordStart > 0 {
					r, _ := utf8.DecodeLastRuneInString(cleaned[:wordStart])
					if unicode.IsLetter(r) || unicode.IsDigit(r) {
						beforePrev = false
					}
				}
				if beforePrev && lowerPrev == 'p' && (rawNum == "95" || rawNum == "99") && unit == "" && !hasPlus {
					val := 95.0
					if rawNum == "99" {
						val = 99.0
					}
					out = append(out, canonicalClaim{
						key:        "tech_metric:" + rawNum,
						baseNumber: val,
						hasPlus:    false,
						unitClass:  "tech_metric",
						rawDisplay: cleaned[wordStart:matchEnd],
					})
				}
				continue
			}
		}

		isIDCurrency := strings.HasPrefix(curr, "rp") || curr == "idr"
		val, ok := parseLocaleNumber(rawNum, isIDCurrency || unit == "rb" || unit == "ribu" || unit == "jt" || unit == "juta" || unit == "miliar")
		if !ok {
			continue
		}

		mult := 1.0
		unitClass := "scale_count"
		switch unit {
		case "%":
			unitClass = "percent"
		case "x":
			unitClass = "mult"
		case "year", "years", "tahun":
			unitClass = "duration_year"
		case "month", "months", "bulan":
			unitClass = "duration_month"
		case "day", "days", "hari", "week", "weeks", "minggu", "hour", "hours", "jam", "minute", "minutes", "menit", "sec", "second", "seconds", "detik", "ms":
			unitClass = "duration_time"
		case "team", "teams", "tim", "engineer", "engineers", "member", "members", "anggota", "people", "orang":
			unitClass = "headcount"
		case "gb", "tb", "mb", "rps", "tps", "qps":
			unitClass = "tech_metric"
		case "k", "rb", "ribu", "thousand":
			mult = 1_000
			unitClass = "scale_count"
		case "jt", "juta", "million":
			mult = 1_000_000
			unitClass = "scale_count"
		case "m":
			// Indonesian currency uses "M" for miliar (1e9), while English "2M" means million (1e6).
			if isIDCurrency {
				mult = 1_000_000_000
			} else {
				mult = 1_000_000
			}
			unitClass = "scale_count"
		case "b", "miliar", "billion":
			mult = 1_000_000_000
			unitClass = "scale_count"
		case "":
			// Ignore lone single-digit numbers with no currency/unit/plus to avoid noise on prose digits like "1".
			if curr == "" && !hasPlus && countDigits(rawNum) < 2 {
				continue
			}
			if curr == "" && !hasPlus && !strings.ContainsAny(rawNum, ".,") && len(rawNum) == 4 && val >= 1950 && val <= 2099 {
				unitClass = "calendar_year"
			} else {
				unitClass = "scale_count"
			}
		default:
			unitClass = "scale_count"
		}

		switch {
		case isIDCurrency:
			unitClass = "money_idr"
		case curr == "usd" || curr == "$":
			unitClass = "money_usd"
		case curr == "€":
			unitClass = "money_eur"
		case curr == "£":
			unitClass = "money_gbp"
		}

		scaled := val * mult
		key := unitClass + ":" + strconv.FormatFloat(scaled, 'f', -1, 64)
		if hasPlus {
			key += "+"
		}
		display := strings.TrimSpace(cleaned[matchStart:matchEnd])
		out = append(out, canonicalClaim{
			key:        key,
			baseNumber: scaled,
			hasPlus:    hasPlus,
			unitClass:  unitClass,
			rawDisplay: display,
		})
	}
	return out
}

func parseLocaleNumber(raw string, preferID bool) (float64, bool) {
	if raw == "" {
		return 0, false
	}
	hasDot := strings.Contains(raw, ".")
	hasComma := strings.Contains(raw, ",")

	norm := raw
	switch {
	case hasDot && hasComma:
		lastDot := strings.LastIndexByte(raw, '.')
		lastComma := strings.LastIndexByte(raw, ',')
		if lastComma > lastDot {
			norm = strings.ReplaceAll(raw, ".", "")
			norm = strings.ReplaceAll(norm, ",", ".")
		} else {
			norm = strings.ReplaceAll(raw, ",", "")
		}
	case hasComma:
		parts := strings.Split(raw, ",")
		if len(parts) > 2 || (len(parts) == 2 && len(parts[1]) == 3 && len(parts[0]) >= 1) {
			norm = strings.ReplaceAll(raw, ",", "")
		} else {
			norm = strings.ReplaceAll(raw, ",", ".")
		}
	case hasDot:
		parts := strings.Split(raw, ".")
		if len(parts) > 2 {
			norm = strings.ReplaceAll(raw, ".", "")
		} else if len(parts) == 2 && len(parts[1]) == 3 && parts[0] != "0" {
			// Treat 1.500 as decimal 1.5 outside Indonesian context while keeping 10.000 as 10000.
			if preferID || (len(parts[0]) >= 2 && len(parts[0]) <= 3) {
				norm = strings.ReplaceAll(raw, ".", "")
			}
		}
	}

	v, err := strconv.ParseFloat(norm, 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

func countDigits(s string) int {
	n := 0
	for _, r := range s {
		if r >= '0' && r <= '9' {
			n++
		}
	}
	return n
}
