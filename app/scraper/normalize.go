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
	reqHeadingRe       = regexp.MustCompile(`(?i)(requirement|qualification|what you'?ll need|what we'?re looking for|you bring|who you are|you have|must have|skills|keahlian|kompetensi|kualifikasi|persyaratan|syarat|kriteria|pendidikan\s*(&|dan)\s*pengalaman)`)
	otherSectionRe     = regexp.MustCompile(`(?i)^(benefit|perks|fasilitas|tunjangan|about us|about the company|tentang kami|tentang perusahaan|tanggung jawab|responsibilities|what you'?ll do|deskripsi pekerjaan|job description|ringkasan|overview|our team|how to apply|cara melamar|lokasi|gaji|catatan|notes)`)
	numberedBulletRe   = regexp.MustCompile(`^\d{1,2}[.)]\s+`)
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
	{"java", "Java"},
	{"php", "PHP"},
	{"laravel", "Laravel"},
	{"vue", "Vue.js"},
	{"tailwind", "Tailwind CSS"},
	{"rest api", "REST API"},
	{"graphql", "GraphQL"},
	{"redis", "Redis"},
	{"mongodb", "MongoDB"},
	{"power bi", "Power BI"},
	{"tableau", "Tableau"},
	{"photoshop", "Photoshop"},
	{"illustrator", "Illustrator"},
	{"canva", "Canva"},
	{"capcut", "CapCut"},
	{"tiktok", "TikTok"},
	{"google analytics", "Analytics"},
	{"hubspot", "HubSpot"},
	{"salesforce", "Salesforce"},
	{"myob", "MYOB"},
	{"odoo", "Odoo"},
	{"erp", "ERP"},
	{"inventory", "Inventory"},
	{"procurement", "Procurement"},
	{"purchasing", "Purchasing"},
	{"kasir", "POS"},
	{"barista", "Barista"},
	{"espresso", "Espresso"},
	{"haccp", "HACCP"},
	{"microsoft office", "MS Office"},
	{"english", "English"},
	{"mandarin", "Mandarin"},
}

type locationRule struct {
	needle  string
	country string
}

var countryInferenceRules = []locationRule{
	// Explicit countries first so strings like "Batu Caves, Malaysia" resolve to MY instead of ID.
	{"indonesia", "ID"},
	{"singapore", "SG"},
	{"singapura", "SG"},
	{"malaysia", "MY"},
	{"united states", "US"},
	{"usa", "US"},
	{"united kingdom", "GB"},
	{"germany", "DE"},
	{"australia", "AU"},
	{"netherlands", "NL"},
	{"japan", "JP"},
	{"india", "IN"},
	{"philippines", "PH"},
	{"vietnam", "VN"},
	// Indonesian provinces, metros, and common aliases.
	{"jabodetabek", "ID"},
	{"dki jakarta", "ID"},
	{"jakarta selatan", "ID"},
	{"jaksel", "ID"},
	{"jakarta pusat", "ID"},
	{"jakpus", "ID"},
	{"jakarta barat", "ID"},
	{"jakbar", "ID"},
	{"jakarta timur", "ID"},
	{"jaktim", "ID"},
	{"jakarta utara", "ID"},
	{"jakut", "ID"},
	{"tangerang selatan", "ID"},
	{"tangsel", "ID"},
	{"jawa barat", "ID"},
	{"west java", "ID"},
	{"jawa timur", "ID"},
	{"east java", "ID"},
	{"jawa tengah", "ID"},
	{"central java", "ID"},
	{"banten", "ID"},
	{"daerah istimewa yogyakarta", "ID"},
	{"yogyakarta", "ID"},
	{"jogjakarta", "ID"},
	{"jogja", "ID"},
	{"sumatera", "ID"},
	{"sumatra", "ID"},
	{"kalimantan", "ID"},
	{"sulawesi", "ID"},
	{"riau", "ID"},
	{"papua", "ID"},
	{"nusa tenggara", "ID"},
	{"maluku", "ID"},
	// Indonesian cities.
	{"jakarta", "ID"},
	{"bandung", "ID"},
	{"surabaya", "ID"},
	{"bali", "ID"},
	{"denpasar", "ID"},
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
	{"solo", "ID"},
	{"surakarta", "ID"},
	{"padang", "ID"},
	{"balikpapan", "ID"},
	{"pekanbaru", "ID"},
	{"bandar lampung", "ID"},
	{"lampung", "ID"},
	{"manado", "ID"},
	{"pontianak", "ID"},
	{"samarinda", "ID"},
	{"banjarmasin", "ID"},
	{"cirebon", "ID"},
	{"lombok", "ID"},
	{"mataram", "ID"},
	{"jambi", "ID"},
	{"bengkulu", "ID"},
	{"aceh", "ID"},
	{"jayapura", "ID"},
	{"kupang", "ID"},
	{"cikarang", "ID"},
	{"karawang", "ID"},
	{"serang", "ID"},
	{"cilegon", "ID"},
	{"mojokerto", "ID"},
	{"sidoarjo", "ID"},
	{"gresik", "ID"},
	{"purwokerto", "ID"},
	{"tegal", "ID"},
	{"pekalongan", "ID"},
	{"kediri", "ID"},
	{"jember", "ID"},
	{"banyuwangi", "ID"},
	{"sukabumi", "ID"},
	{"tasikmalaya", "ID"},
	{"garut", "ID"},
	{"magelang", "ID"},
	{"klaten", "ID"},
	{"salatiga", "ID"},
	{"batu", "ID"},
	{"binjai", "ID"},
	{"pematangsiantar", "ID"},
	{"palu", "ID"},
	{"kendari", "ID"},
	{"ambon", "ID"},
	{"ternate", "ID"},
	{"sorong", "ID"},
	{"jkt", "ID"},
	{"bdg", "ID"},
	{"sby", "ID"},
	{"sleman", "ID"},
	{"bantul", "ID"},
	{"badung", "ID"},
	{"gianyar", "ID"},
	{"cimahi", "ID"},
	{"purwakarta", "ID"},
	{"madiun", "ID"},
	{"kudus", "ID"},
	{"gorontalo", "ID"},
	{"palangka raya", "ID"},
	{"palangkaraya", "ID"},
	{"bontang", "ID"},
	{"tarakan", "ID"},
	{"pangkalpinang", "ID"},
	{"pasuruan", "ID"},
	{"probolinggo", "ID"},
	{"cilacap", "ID"},
	{"subang", "ID"},
	{"cianjur", "ID"},
	{"banjarbaru", "ID"},
	{"singkawang", "ID"},
	{"bukittinggi", "ID"},
	{"tanjungpinang", "ID"},
	// Non-Indonesian cities.
	{"kuala lumpur", "MY"},
	{"san francisco", "US"},
	{"new york", "US"},
	{"seattle", "US"},
	{"austin", "US"},
	{"california", "US"},
	{"london", "GB"},
	{"berlin", "DE"},
	{"munich", "DE"},
	{"sydney", "AU"},
	{"melbourne", "AU"},
	{"amsterdam", "NL"},
	{"tokyo", "JP"},
	{"bengaluru", "IN"},
	{"bangalore", "IN"},
	{"manila", "PH"},
	{"ho chi minh", "VN"},
}

const maxDescriptionRunes = 20000

// StripHTML converts HTML job descriptions into clean readable plain text while preserving paragraph breaks.
func StripHTML(raw string) string {
	return stripHTMLWithLimit(raw, maxDescriptionRunes)
}

func stripHTMLWithLimit(raw string, maxRunes int) string {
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
	if maxRunes <= 0 {
		return result
	}
	runes := []rune(result)
	if len(runes) > maxRunes {
		return strings.TrimSpace(string(runes[:maxRunes])) + "..."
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
	titleLower := strings.ToLower(strings.TrimSpace(title))
	// Classify unambiguous non-tech titles before consulting tags so noisy tags (e.g. "IT" on Satpam) cannot misroute them.
	if cat := inferNonTechTitleCategory(titleLower); cat != "" {
		return cat
	}
	if cat := inferCategoryFromText(titleLower); cat != "" {
		return cat
	}
	teamLower := strings.ToLower(strings.TrimSpace(team))
	if cat := inferCategoryFromText(teamLower); cat != "" {
		return cat
	}
	if strings.TrimSpace(fallbackCategory) != "" {
		return normalizeKnownCategory(fallbackCategory)
	}
	return "general"
}

func inferNonTechTitleCategory(title string) string {
	switch {
	case containsWordOrPhrase(title, "satpam"),
		containsWordOrPhrase(title, "security guard"),
		containsWordOrPhrase(title, "kasir"),
		containsWordOrPhrase(title, "cashier"),
		containsWordOrPhrase(title, "cook"),
		containsWordOrPhrase(title, "chef"),
		containsWordOrPhrase(title, "koki"),
		containsWordOrPhrase(title, "barista"),
		containsWordOrPhrase(title, "waiter"),
		containsWordOrPhrase(title, "pelayan"),
		containsWordOrPhrase(title, "crew outlet"),
		containsWordOrPhrase(title, "therapist"),
		containsWordOrPhrase(title, "terapis"),
		containsWordOrPhrase(title, "guru"),
		containsWordOrPhrase(title, "teacher"),
		containsWordOrPhrase(title, "tutor"),
		containsWordOrPhrase(title, "receptionist"),
		containsWordOrPhrase(title, "front office"),
		containsWordOrPhrase(title, "cleaning service"),
		containsWordOrPhrase(title, "housekeeping"),
		containsWordOrPhrase(title, "driver"),
		containsWordOrPhrase(title, "kurir"),
		containsWordOrPhrase(title, "supir"),
		containsWordOrPhrase(title, "daily worker"),
		containsWordOrPhrase(title, "maintenance bangunan"):
		return "general"
	case containsWordOrPhrase(title, "collector"),
		containsWordOrPhrase(title, "penagihan"),
		containsWordOrPhrase(title, "field collector"):
		return "finance"
	case containsWordOrPhrase(title, "hse"),
		containsWordOrPhrase(title, "ehs"),
		containsWordOrPhrase(title, "safety and environment"),
		containsWordOrPhrase(title, "health, safety"),
		containsWordOrPhrase(title, "k3"),
		containsWordOrPhrase(title, "regulatory affairs"),
		containsWordOrPhrase(title, "warehouse"),
		containsWordOrPhrase(title, "gudang"),
		containsWordOrPhrase(title, "logistik"),
		containsWordOrPhrase(title, "logistics"),
		containsWordOrPhrase(title, "supply chain"):
		return "operations"
	case containsWordOrPhrase(title, "e-commerce"),
		containsWordOrPhrase(title, "ecommerce"):
		return "marketing"
	case containsWordOrPhrase(title, "teknisi hp"),
		containsWordOrPhrase(title, "teknisi ac"),
		containsWordOrPhrase(title, "teknisi listrik"):
		return "operations"
	default:
		return ""
	}
}

func inferCategoryFromText(text string) string {
	if text == "" {
		return ""
	}
	switch {
	case containsAny(text, "product manager", "product owner", "product director", "head of product", "vp of product", "product lead", "chief product", "scrum", "project manager", "project lead", "project management"):
		return "product"
	case containsAny(text, "design", "ui/ux", "illustrator", "graphic", "desain", "dkv") ||
		containsWordOrPhrase(text, "ux") || containsWordOrPhrase(text, "ui"):
		return "design"
	case containsAny(text, "marketing", "growth", "brand", "social media", "copywriter", "content", "pemasaran", "digital marketing") ||
		containsWordOrPhrase(text, "seo") || containsWordOrPhrase(text, "sem"):
		return "marketing"
	case containsAny(text, "sales", "business development", "account executive", "account manager", "penjualan", "telemarketing"):
		return "sales"
	case containsAny(text, "finance", "account", "akuntansi", "akuntan", "pajak", "audit", "legal", "hukum", "treasury") ||
		containsWordOrPhrase(text, "tax"):
		return "finance"
	case containsAny(text, "operations", "operasional", "human resource", "people", "recruit", "rekrutmen", "administrasi", "supply chain", "logistics", "logistik", "warehouse", "gudang", "customer service") ||
		containsWordOrPhrase(text, "hr") || containsWordOrPhrase(text, "hrd") || containsWordOrPhrase(text, "admin"):
		return "operations"
	case containsAny(text, "software", "backend", "frontend", "fullstack", "full stack", "devops", "mobile", "developer", "programmer", "cyber", "cloud", "network engineer", "data engineer", "data scientist", "data analyst", "business analyst", "qa engineer", "quality assurance", "sistem informasi", "information technology") ||
		containsWordOrPhrase(text, "engineer") || containsWordOrPhrase(text, "qa") || containsWordOrPhrase(text, "data") || containsWordOrPhrase(text, "it"):
		return "tech"
	default:
		return ""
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

func isASCIIAlnum(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
}

func containsWordToken(haystack, needle string) bool {
	if needle == "" {
		return false
	}
	start := 0
	for {
		idx := strings.Index(haystack[start:], needle)
		if idx < 0 {
			return false
		}
		abs := start + idx
		end := abs + len(needle)
		leftOK := abs == 0 || !isASCIIAlnum(haystack[abs-1])
		rightOK := end == len(haystack) || !isASCIIAlnum(haystack[end])
		if leftOK && rightOK {
			return true
		}
		start = abs + 1
	}
}

// InferCountryCode extracts an ISO-2 country code from location text or returns nil for Worldwide/Global roles.
func InferCountryCode(location string) *string {
	lower := strings.ToLower(strings.TrimSpace(location))
	if lower == "" || containsAny(lower, "worldwide", "anywhere", "global", "unrestricted", "remote / flexible", "apac", "emea") {
		return nil
	}

	for _, rule := range countryInferenceRules {
		if containsWordToken(lower, rule.needle) {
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

// ExtractRequirements scans cleaned job description lines for concise requirement bullets without premature truncation.
func ExtractRequirements(rawOrPlain string) []string {
	plain := stripHTMLWithLimit(rawOrPlain, 0)
	return extractRequirementsFromPlain(plain)
}

func extractRequirementsFromPlain(plain string) []string {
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

		isBullet := strings.HasPrefix(trimmed, "- ") || strings.HasPrefix(trimmed, "* ") || strings.HasPrefix(trimmed, "• ") || numberedBulletRe.MatchString(trimmed)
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

		candidate := strings.TrimSpace(numberedBulletRe.ReplaceAllString(strings.TrimLeft(trimmed, "-*• "), ""))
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
			strings.HasSuffix(lower, "@sentry.io") ||
			strings.HasSuffix(lower, "@wixpress.com") ||
			strings.HasSuffix(lower, ".png") ||
			strings.HasSuffix(lower, ".jpg") ||
			strings.HasSuffix(lower, ".jpeg") ||
			strings.HasSuffix(lower, ".svg") ||
			strings.HasSuffix(lower, ".webp") {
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
	// Extract downstream signals from untruncated text so appended requirements, salary, and emails are never cut off.
	fullPlainDesc := stripHTMLWithLimit(rawDescText, 0)
	plainDesc := fullPlainDesc
	if runed := []rune(fullPlainDesc); len(runed) > maxDescriptionRunes {
		plainDesc = strings.TrimSpace(string(runed[:maxDescriptionRunes])) + "..."
	}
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
		parsedSalary = ParseSalary(in.Salary, fullPlainDesc)
	}

	category := InferCategory(in.Category, title, strings.Join(in.Tags, " "))
	tags := ExtractSkillTags(in.Tags, title, fullPlainDesc)

	reqs := cleanStringSlice(in.Requirements, 10)
	if len(reqs) == 0 && fullPlainDesc != "" {
		reqs = extractRequirementsFromPlain(fullPlainDesc)
	}

	applyEmail := in.ApplyEmail
	if applyEmail == nil && fullPlainDesc != "" {
		applyEmail = ExtractApplyEmail(fullPlainDesc)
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

// DedupeStrings trims, deduplicates case-insensitively, and caps a slice of labels or requirement bullets.
func DedupeStrings(items []string, limit int) []string {
	return cleanStringSlice(items, limit)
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
