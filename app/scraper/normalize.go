package scraper

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"html"
	"regexp"
	"strings"
	"unicode"

	"app/models"
)

type NormalizedVacancy struct {
	Title          string   `json:"title"`
	Company        string   `json:"company"`
	CompanyInitial string   `json:"company_initial"`
	Location       string   `json:"location"`
	WorkplaceType  string   `json:"workplace_type"`
	EmploymentType string   `json:"employment_type"`
	Salary         string   `json:"salary"`
	Category       string   `json:"category"`
	Tags           []string `json:"tags"`
	Description    *string  `json:"description"`
	Requirements   []string `json:"requirements"`
	PostedAt       *string  `json:"posted_at"`
	SourceProvider string   `json:"source_provider"`
	ExternalID     string   `json:"external_id"`
	RawURL         *string  `json:"raw_url"`
	CountryCode    *string  `json:"country_code,omitempty"`
	SalaryMin      *int64   `json:"salary_min,omitempty"`
	SalaryMax      *int64   `json:"salary_max,omitempty"`
	SalaryCurrency *string  `json:"salary_currency,omitempty"`
	SalaryPeriod   *string  `json:"salary_period,omitempty"`
	ApplyEmail     *string  `json:"apply_email,omitempty"`
	DedupeHash     string   `json:"-"`
}

var (
	scriptStyleBlockRe = regexp.MustCompile(`(?is)<(script|style)[^>]*>.*?</(script|style)>`)
	paragraphBreakRe   = regexp.MustCompile(`(?i)</(p|div|section|article|blockquote|h[1-6]|tr)>`)
	lineBreakTagRe     = regexp.MustCompile(`(?i)<br\s*/?>`)
	listItemOpenRe     = regexp.MustCompile(`(?i)<li[^>]*>`)
	listItemCloseRe    = regexp.MustCompile(`(?i)</li>`)
	anyHTMLTagRe       = regexp.MustCompile(`<[^>]+>`)
	emailFinderRe      = regexp.MustCompile(`[a-zA-Z0-9._%+\-]+@[a-zA-Z0-9.\-]+\.[a-zA-Z]{2,}`)
	reqHeadingRe       = regexp.MustCompile(`(?i)(requirement|qualification|what you'?ll need|who you are|you have|skills|kualifikasi|persyaratan|syarat|kriteria)`)
	otherSectionRe     = regexp.MustCompile(`(?i)^(benefit|perks|about us|tentang kami|tanggung jawab|responsibilities|what you'?ll do|our team|how to apply|cara melamar)`)
)

type skillPattern struct {
	keyword string
	label   string
}

var catalogSkillPatterns = []skillPattern{
	{"typescript", "TypeScript"},
	{"react native", "React Native"},
	{"react", "React"},
	{"next.js", "Next.js"},
	{"golang", "Go"},
	{"python", "Python"},
	{"node.js", "Node.js"},
	{"kubernetes", "Kubernetes"},
	{"docker", "Docker"},
	{"postgresql", "PostgreSQL"},
	{"sql", "SQL"},
	{"aws", "AWS"},
	{"flutter", "Flutter"},
	{"figma", "Figma"},
	{"ui/ux", "UI/UX"},
	{"design system", "Design Systems"},
	{"product management", "Product Strategy"},
	{"agile", "Agile"},
	{"scrum", "Scrum"},
	{"seo", "SEO"},
	{"digital marketing", "Digital Marketing"},
	{"google ads", "Performance Ads"},
	{"meta ads", "Performance Ads"},
	{"social media", "Social Media"},
	{"copywriting", "Copywriting"},
	{"content", "Content"},
	{"crm", "CRM"},
	{"b2b", "B2B Sales"},
	{"sales", "Sales"},
	{"business development", "Business Dev"},
	{"accounting", "Accounting"},
	{"akuntansi", "Accounting"},
	{"financial modeling", "Financial Modeling"},
	{"pajak", "Tax"},
	{"tax", "Tax"},
	{"audit", "Audit"},
	{"sap", "SAP"},
	{"excel", "Excel"},
	{"hris", "HRIS"},
	{"recruitment", "Recruitment"},
	{"rekrutmen", "Recruitment"},
	{"supply chain", "Supply Chain"},
	{"logistics", "Logistics"},
	{"logistik", "Logistics"},
	{"legal", "Legal"},
	{"hukum", "Legal"},
	{"administrasi", "Administration"},
}

type locationRule struct {
	needle  string
	country string
}

var countryInferenceRules = []locationRule{
	{"indonesia", "ID"},
	{"jakarta", "ID"},
	{"bandung", "ID"},
	{"surabaya", "ID"},
	{"bali", "ID"},
	{"denpasar", "ID"},
	{"yogyakarta", "ID"},
	{"jogja", "ID"},
	{"medan", "ID"},
	{"semarang", "ID"},
	{"tangerang", "ID"},
	{"bekasi", "ID"},
	{"depok", "ID"},
	{"bogor", "ID"},
	{"makassar", "ID"},
	{"batam", "ID"},
	{"malang", "ID"},
	{"palembang", "ID"},
	{"singapore", "SG"},
	{"singapura", "SG"},
	{"malaysia", "MY"},
	{"kuala lumpur", "MY"},
	{"united states", "US"},
	{"san francisco", "US"},
	{"new york", "US"},
	{"seattle", "US"},
	{"austin", "US"},
	{"california", "US"},
	{"usa", "US"},
	{"united kingdom", "GB"},
	{"london", "GB"},
	{"germany", "DE"},
	{"berlin", "DE"},
	{"munich", "DE"},
	{"australia", "AU"},
	{"sydney", "AU"},
	{"melbourne", "AU"},
	{"netherlands", "NL"},
	{"amsterdam", "NL"},
	{"japan", "JP"},
	{"tokyo", "JP"},
	{"india", "IN"},
	{"bengaluru", "IN"},
	{"bangalore", "IN"},
	{"philippines", "PH"},
	{"manila", "PH"},
	{"vietnam", "VN"},
	{"ho chi minh", "VN"},
}

// StripHTML converts HTML job descriptions into clean readable plain text while preserving paragraph breaks.
func StripHTML(raw string) string {
	unescaped := html.UnescapeString(raw)
	if strings.TrimSpace(unescaped) == "" {
		return ""
	}

	// Remove script and style blocks before tag stripping so inline JS/CSS never leaks.
	cleaned := scriptStyleBlockRe.ReplaceAllString(unescaped, " ")
	cleaned = listItemOpenRe.ReplaceAllString(cleaned, "\n- ")
	cleaned = listItemCloseRe.ReplaceAllString(cleaned, "\n")
	cleaned = lineBreakTagRe.ReplaceAllString(cleaned, "\n")
	cleaned = paragraphBreakRe.ReplaceAllString(cleaned, "\n\n")
	cleaned = anyHTMLTagRe.ReplaceAllString(cleaned, " ")
	cleaned = html.UnescapeString(cleaned)

	rawLines := strings.Split(cleaned, "\n")
	lines := make([]string, 0, len(rawLines))
	blankCount := 0
	for _, line := range rawLines {
		normalizedLine := strings.Join(strings.Fields(line), " ")
		if normalizedLine == "" {
			if len(lines) > 0 && blankCount == 0 {
				lines = append(lines, "")
				blankCount++
			}
			continue
		}
		blankCount = 0
		lines = append(lines, normalizedLine)
	}

	result := strings.TrimSpace(strings.Join(lines, "\n"))
	runes := []rune(result)
	if len(runes) > 3500 {
		return strings.TrimSpace(string(runes[:3500])) + "..."
	}
	return result
}

func SanitizeHTTPURL(raw string) *string {
	trimmed := strings.TrimSpace(raw)
	lower := strings.ToLower(trimmed)
	if strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "http://") {
		return &trimmed
	}
	return nil
}

// InferWorkplaceType classifies Remote, Hybrid, or On-Site across English and Indonesian terms.
func InferWorkplaceType(explicit, location, title string) string {
	combined := strings.ToLower(strings.TrimSpace(explicit + " " + location + " " + title))
	switch {
	case strings.Contains(combined, "remote"),
		strings.Contains(combined, "wfh"),
		strings.Contains(combined, "work from home"),
		strings.Contains(combined, "kerja dari rumah"),
		strings.Contains(combined, "anywhere"),
		strings.Contains(combined, "worldwide"):
		return models.WorkplaceRemote
	case strings.Contains(combined, "hybrid"), strings.Contains(combined, "hibrid"):
		return models.WorkplaceHybrid
	default:
		return models.WorkplaceOnSite
	}
}

// InferEmploymentType maps English and Indonesian job commitments into supported UI employment types.
func InferEmploymentType(raw string) string {
	lower := strings.ToLower(strings.TrimSpace(raw))
	switch {
	case strings.Contains(lower, "intern"), strings.Contains(lower, "magang"):
		return models.EmploymentInternship
	case strings.Contains(lower, "contract"), strings.Contains(lower, "kontrak"), strings.Contains(lower, "freelance"), strings.Contains(lower, "pkwt"):
		return models.EmploymentContract
	case strings.Contains(lower, "part"), strings.Contains(lower, "paruh waktu"):
		return models.EmploymentPartTime
	default:
		return models.EmploymentFullTime
	}
}

// InferCategory maps bilingual role titles and team tags across 8 broad categories with safe "general" fallback.
func InferCategory(fallbackCategory, title, team string) string {
	combined := strings.ToLower(title + " " + team)
	switch {
	case containsAny(combined, "product manager", "product owner", "product director", "head of product", "vp of product", "product lead", "chief product", "scrum", "project manager"):
		return "product"
	case containsAny(combined, "design", "ui/ux", "ux", "ui ", "illustrator", "graphic", "desain", "dkv"):
		return "design"
	case containsAny(combined, "marketing", "seo", "sem", "growth", "brand", "social media", "copywriter", "content", "pemasaran", "digital marketing"):
		return "marketing"
	case containsAny(combined, "sales", "business development", "account executive", "account manager", "penjualan", "telemarketing"):
		return "sales"
	case containsAny(combined, "finance", "account", "akuntansi", "akuntan", "tax", "pajak", "audit", "legal", "hukum", "treasury"):
		return "finance"
	case containsAny(combined, "operations", "operasional", "human resource", "hr ", "hrd", "people", "recruit", "rekrutmen", "admin", "administrasi", "supply chain", "logistics", "logistik", "warehouse", "gudang", "customer service", "support"):
		return "operations"
	case containsAny(combined, "engineer", "developer", "software", "backend", "frontend", "fullstack", "devops", "mobile", "data", "analyst", "qa ", "quality assurance", "cyber", "it ", "cloud", "programmer", "sistem"):
		return "tech"
	case strings.TrimSpace(fallbackCategory) != "":
		return normalizeKnownCategory(fallbackCategory)
	default:
		return "general"
	}
}

func normalizeKnownCategory(raw string) string {
	lower := strings.ToLower(strings.TrimSpace(raw))
	switch lower {
	case "tech", "product", "design", "marketing", "sales", "finance", "operations", "general":
		return lower
	case "software-dev", "engineering", "data", "devops", "qa":
		return "tech"
	case "business":
		return "finance"
	case "hr", "customer-support", "writing":
		return "operations"
	default:
		return "general"
	}
}

// InferCountryCode extracts an ISO-2 country code from location text or returns nil for Worldwide/Global roles.
func InferCountryCode(location string) *string {
	lower := strings.ToLower(strings.TrimSpace(location))
	if lower == "" || containsAny(lower, "worldwide", "anywhere", "global", "unrestricted", "remote / flexible", "apac", "emea") {
		return nil
	}

	for _, rule := range countryInferenceRules {
		if strings.Contains(lower, rule.needle) {
			cc := rule.country
			return &cc
		}
	}
	if strings.EqualFold(lower, "id") {
		cc := "ID"
		return &cc
	}
	return nil
}

// NormalizeLocationDisplay trims verbose or multi-city location strings so mobile cards remain compact.
func NormalizeLocationDisplay(raw string) string {
	trimmed := strings.Join(strings.Fields(raw), " ")
	if trimmed == "" {
		return "Worldwide"
	}
	parts := strings.Split(trimmed, ";")
	if len(parts) > 2 {
		return limitRunes(strings.TrimSpace(parts[0]), 28) + " (+" + itoa(len(parts)-1) + ")"
	}
	if len([]rune(trimmed)) > 44 {
		commaParts := strings.Split(trimmed, ",")
		if len(commaParts) > 3 {
			return "Multiple Locations"
		}
		return limitRunes(trimmed, 41) + "..."
	}
	return trimmed
}

// ExtractRequirements scans cleaned job description lines for concise requirement bullets.
func ExtractRequirements(rawOrPlain string) []string {
	plain := StripHTML(rawOrPlain)
	if plain == "" {
		return []string{}
	}

	lines := strings.Split(plain, "\n")
	inReqSection := false
	reqBullets := make([]string, 0, 8)
	fallbackBullets := make([]string, 0, 8)

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}

		isBullet := strings.HasPrefix(trimmed, "- ") || strings.HasPrefix(trimmed, "* ") || strings.HasPrefix(trimmed, "• ")
		if !isBullet && len([]rune(trimmed)) <= 70 {
			if reqHeadingRe.MatchString(trimmed) {
				inReqSection = true
				continue
			}
			if otherSectionRe.MatchString(trimmed) {
				inReqSection = false
				continue
			}
		}

		candidate := strings.TrimSpace(strings.TrimLeft(trimmed, "-*• "))
		runeLen := len([]rune(candidate))
		if runeLen < 12 || runeLen > 180 {
			continue
		}

		if inReqSection && (isBullet || len(reqBullets) < 8) {
			reqBullets = append(reqBullets, candidate)
			if len(reqBullets) >= 8 {
				break
			}
			continue
		}

		if isBullet && len(fallbackBullets) < 6 {
			fallbackBullets = append(fallbackBullets, candidate)
		}
	}

	if len(reqBullets) > 0 {
		return cleanStringSlice(reqBullets, 8)
	}
	return cleanStringSlice(fallbackBullets, 6)
}

// ExtractSkillTags merges explicit tags with domain skill tags detected in the title and description.
func ExtractSkillTags(existing []string, title, description string) []string {
	tags := make([]string, 0, 6)
	for _, t := range existing {
		clean := strings.TrimSpace(t)
		if clean != "" && len([]rune(clean)) <= 24 {
			tags = append(tags, clean)
		}
	}

	combined := strings.ToLower(title + "\n" + description)
	for _, pat := range catalogSkillPatterns {
		if containsWordOrPhrase(combined, pat.keyword) {
			tags = append(tags, pat.label)
		}
	}

	return cleanStringSlice(tags, 5)
}

// ExtractApplyEmail locates a plausible recruitment contact address while filtering system/noreply mailboxes.
func ExtractApplyEmail(text string) *string {
	matches := emailFinderRe.FindAllString(text, 5)
	for _, candidate := range matches {
		lower := strings.ToLower(strings.TrimSpace(candidate))
		if strings.HasPrefix(lower, "noreply@") ||
			strings.HasPrefix(lower, "no-reply@") ||
			strings.HasPrefix(lower, "donotreply@") ||
			strings.HasSuffix(lower, "@example.com") ||
			strings.HasSuffix(lower, "@sentry.io") {
			continue
		}
		return &lower
	}
	return nil
}

// BuildDedupeHash creates a deterministic cross-source hash from normalized company, title, and country code.
func BuildDedupeHash(company, title string, countryCode *string) string {
	cc := ""
	if countryCode != nil {
		cc = strings.ToUpper(strings.TrimSpace(*countryCode))
	}
	key := normalizeAlphaNum(company) + "|" + normalizeAlphaNum(title) + "|" + cc
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

func NormalizeVacancy(in NormalizedVacancy) (NormalizedVacancy, bool) {
	title := strings.Join(strings.Fields(in.Title), " ")
	company := strings.Join(strings.Fields(in.Company), " ")
	provider := strings.ToLower(strings.TrimSpace(in.SourceProvider))
	extID := strings.TrimSpace(in.ExternalID)

	if title == "" || company == "" || provider == "" || extID == "" {
		return NormalizedVacancy{}, false
	}

	var rawURLPtr *string
	if in.RawURL != nil {
		rawURLPtr = SanitizeHTTPURL(*in.RawURL)
	}

	rawDescText := ""
	if in.Description != nil {
		rawDescText = *in.Description
	}

	var descPtr *string
	plainDesc := StripHTML(rawDescText)
	if plainDesc != "" {
		descPtr = &plainDesc
	}

	workplace := InferWorkplaceType(in.WorkplaceType, in.Location, title)
	employment := InferEmploymentType(in.EmploymentType)
	locationDisplay := NormalizeLocationDisplay(in.Location)
	if workplace == models.WorkplaceRemote && (in.Location == "" || strings.EqualFold(strings.TrimSpace(in.Location), "remote")) {
		locationDisplay = "Worldwide"
	}

	countryCode := in.CountryCode
	if countryCode == nil {
		countryCode = InferCountryCode(in.Location)
	} else if trimmed := strings.ToUpper(strings.TrimSpace(*countryCode)); trimmed != "" {
		countryCode = &trimmed
	} else {
		countryCode = nil
	}

	parsedSalary := ParsedSalary{}
	if in.SalaryCurrency != nil && strings.TrimSpace(*in.SalaryCurrency) != "" && (in.SalaryMin != nil || in.SalaryMax != nil) {
		parsedSalary = NewStructuredSalary(in.SalaryMin, in.SalaryMax, *in.SalaryCurrency, derefStr(in.SalaryPeriod))
		if strings.TrimSpace(in.Salary) != "" && !isGenericSalaryLabel(in.Salary) && containsDigit(in.Salary) {
			parsedSalary.Display = limitRunes(in.Salary, 80)
		}
	} else {
		parsedSalary = ParseSalary(in.Salary, plainDesc)
	}

	category := InferCategory(in.Category, title, strings.Join(in.Tags, " "))
	tags := ExtractSkillTags(in.Tags, title, plainDesc)

	reqs := cleanStringSlice(in.Requirements, 10)
	if len(reqs) == 0 && rawDescText != "" {
		reqs = ExtractRequirements(rawDescText)
	}

	applyEmail := in.ApplyEmail
	if applyEmail == nil && plainDesc != "" {
		applyEmail = ExtractApplyEmail(plainDesc)
	}

	dedupeHash := in.DedupeHash
	if dedupeHash == "" {
		dedupeHash = BuildDedupeHash(company, title, countryCode)
	}

	return NormalizedVacancy{
		Title:          title,
		Company:        company,
		CompanyInitial: buildInitial(company),
		Location:       locationDisplay,
		WorkplaceType:  workplace,
		EmploymentType: employment,
		Salary:         cmp.Or(parsedSalary.Display, "Competitive"),
		Category:       category,
		Tags:           tags,
		Description:    descPtr,
		Requirements:   reqs,
		PostedAt:       in.PostedAt,
		SourceProvider: provider,
		ExternalID:     extID,
		RawURL:         rawURLPtr,
		CountryCode:    countryCode,
		SalaryMin:      parsedSalary.Min,
		SalaryMax:      parsedSalary.Max,
		SalaryCurrency: parsedSalary.Currency,
		SalaryPeriod:   parsedSalary.Period,
		ApplyEmail:     applyEmail,
		DedupeHash:     dedupeHash,
	}, true
}

func buildInitial(company string) string {
	for _, r := range company {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return strings.ToUpper(string(r))
		}
	}
	return "J"
}

func cleanStringSlice(items []string, limit int) []string {
	out := make([]string, 0, min(len(items), limit))
	seen := make(map[string]struct{}, limit)
	for _, item := range items {
		t := strings.TrimSpace(item)
		if t == "" {
			continue
		}
		key := strings.ToLower(t)
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, t)
		if len(out) >= limit {
			break
		}
	}
	return out
}

func containsAny(haystack string, needles ...string) bool {
	for _, n := range needles {
		if strings.Contains(haystack, n) {
			return true
		}
	}
	return false
}

func containsWordOrPhrase(haystack, needle string) bool {
	idx := strings.Index(haystack, needle)
	if idx < 0 {
		return false
	}
	if len([]rune(needle)) >= 5 {
		return true
	}
	beforeOK := idx == 0 || !unicode.IsLetter(rune(haystack[idx-1]))
	afterIdx := idx + len(needle)
	afterOK := afterIdx >= len(haystack) || !unicode.IsLetter(rune(haystack[afterIdx]))
	return beforeOK && afterOK
}

func normalizeAlphaNum(raw string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(raw) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func derefStr(ptr *string) string {
	if ptr == nil {
		return ""
	}
	return *ptr
}

func itoa(n int) string {
	if n <= 0 {
		return "0"
	}
	var digits [12]byte
	i := len(digits)
	for n > 0 {
		i--
		digits[i] = byte('0' + n%10)
		n /= 10
	}
	return string(digits[i:])
}
