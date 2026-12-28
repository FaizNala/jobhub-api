package scraper

import (
	"testing"
	"time"

	"app/models"
)

func TestStripHTMLAndNormalizeVacancy(t *testing.T) {
	rawHTML := `<p>Lead <strong>Backend &amp; Platform</strong> APIs.</p>
<p>Kualifikasi:</p>
<ul>
<li>Minimal 3 tahun pengalaman Go dan PostgreSQL di skala produksi</li>
<li>Terbiasa dengan REST API dan arsitektur microservices</li>
</ul>
<script>alert(1)</script>
<p>Kirim lamaran ke careers@corepay.id atau no-reply@corepay.id</p>`
	badURL := "javascript:alert(1)"

	norm, ok := NormalizeVacancy(NormalizedVacancy{
		Title:          "  Senior Go Engineer ",
		Company:        "acme corp",
		Location:       "Jakarta Selatan, Indonesia",
		WorkplaceType:  "WFH / Remote",
		EmploymentType: "Magang",
		Description:    &rawHTML,
		Tags:           []string{"Go", "go", "Backend"},
		SourceProvider: "Greenhouse",
		ExternalID:     "gh-101",
		RawURL:         &badURL,
	})
	if !ok {
		t.Fatal("expected valid normalized vacancy")
	}

	if norm.CompanyInitial != "A" {
		t.Fatalf("expected CompanyInitial A, got %q", norm.CompanyInitial)
	}
	if norm.WorkplaceType != models.WorkplaceRemote {
		t.Fatalf("expected inferred Remote workplace, got %q", norm.WorkplaceType)
	}
	if norm.EmploymentType != models.EmploymentInternship {
		t.Fatalf("expected bilingual Magang -> Internship, got %q", norm.EmploymentType)
	}
	if norm.CountryCode == nil || *norm.CountryCode != "ID" {
		t.Fatalf("expected inferred CountryCode ID, got %v", norm.CountryCode)
	}
	if norm.ApplyEmail == nil || *norm.ApplyEmail != "careers@corepay.id" {
		t.Fatalf("expected recruitment email extracted ignoring no-reply, got %v", norm.ApplyEmail)
	}
	if norm.Salary != "Competitive" {
		t.Fatalf("expected default salary Competitive, got %q", norm.Salary)
	}
	if norm.RawURL != nil {
		t.Fatalf("expected unsafe javascript: URL stripped, got %v", *norm.RawURL)
	}
	if len(norm.Requirements) < 2 {
		t.Fatalf("expected extracted requirements bullets, got %+v", norm.Requirements)
	}
	if norm.Description == nil || *norm.Description == "" {
		t.Fatalf("expected non-empty sanitized description")
	}
	if len(norm.Tags) < 2 {
		t.Fatalf("expected enriched tags >= 2, got %+v", norm.Tags)
	}
}

func TestBilingualCategoriesAndLocationDisplay(t *testing.T) {
	if got := InferCategory("", "Digital Marketing Specialist", ""); got != "marketing" {
		t.Fatalf("expected marketing, got %q", got)
	}
	if got := InferCategory("", "Product Director", ""); got != "product" {
		t.Fatalf("expected product for Product Director, got %q", got)
	}
	if got := InferCategory("", "Staff Akuntansi & Pajak", ""); got != "finance" {
		t.Fatalf("expected finance, got %q", got)
	}
	if got := InferCategory("", "Sales Account Executive B2B", ""); got != "sales" {
		t.Fatalf("expected sales, got %q", got)
	}
	if got := InferCategory("", "HRGA & Operasional Supervisor", ""); got != "operations" {
		t.Fatalf("expected operations, got %q", got)
	}
	if got := InferCategory("", "Receptionist Front Office", ""); got != "general" {
		t.Fatalf("expected safe general fallback, got %q", got)
	}
	if got := InferCategory("tech", "Satpam", "IT Security Management"); got != "general" {
		t.Fatalf("expected Satpam to stay general despite IT tag, got %q", got)
	}
	if got := InferCategory("tech", "Maintenance Bangunan (Daily Worker - BALI)", "Maintenance Engineer"); got != "general" {
		t.Fatalf("expected Maintenance Bangunan to stay general despite tag, got %q", got)
	}
	if got := InferCategory("tech", "COLLECTOR (Domisili Bali)", "Data Collection"); got != "finance" {
		t.Fatalf("expected Collector to map to finance despite Data Collection tag, got %q", got)
	}
	if got := InferCategory("tech", "Health, Safety, and Environment (HSE) Engineer", "Risk Management"); got != "operations" {
		t.Fatalf("expected HSE Engineer to map to operations, got %q", got)
	}
	if got := InferCategory("tech", "Senior Go Backend Engineer", "Platform"); got != "tech" {
		t.Fatalf("expected Go Backend Engineer to remain tech, got %q", got)
	}
	if got := InferCategory("", "Spesialis E-commerce", "IT & Telecommunication"); got != "marketing" {
		t.Fatalf("expected E-commerce specialist to map to marketing, got %q", got)
	}
	if got := InferWorkplaceType("WFO", "Surabaya", "Admin"); got != models.WorkplaceOnSite {
		t.Fatalf("expected WFO -> On-Site, got %q", got)
	}
	if got := InferCountryCode("Worldwide"); got != nil {
		t.Fatalf("expected nil country_code for Worldwide, got %v", *got)
	}
	if got := InferCountryCode("Batu Caves, Malaysia"); got == nil || *got != "MY" {
		t.Fatalf("expected MY for Batu Caves, Malaysia, got %v", got)
	}
	if got := InferCountryCode("Batumi, Georgia"); got != nil {
		t.Fatalf("expected nil for Batumi, Georgia, got %v", *got)
	}
	if got := InferCountryCode("Solothurn, Switzerland"); got != nil {
		t.Fatalf("expected nil for Solothurn, Switzerland, got %v", *got)
	}
	for _, idLoc := range []string{"Jawa Barat", "Tangsel", "Jabodetabek", "Jaksel", "Jogja", "Sumatera Utara", "JKT", "SBY", "BDG", "Sleman", "Cimahi", "Badung"} {
		if got := InferCountryCode(idLoc); got == nil || *got != "ID" {
			t.Fatalf("expected ID for %q, got %v", idLoc, got)
		}
	}
	if got := NormalizeLocationDisplay("Jakarta; Bandung; Surabaya; Bali"); got != "Jakarta (+3)" {
		t.Fatalf("expected compact multi-city display, got %q", got)
	}
}

func TestVerifyScraperWebhookSignatureAndReplayWindow(t *testing.T) {
	secret := "test-scraper-secret"
	body := []byte(`{"vacancies":[{"title":"Role"}]}`)
	now := time.Unix(1_700_000_000, 0).UTC()
	ts := "1700000000"

	sig := SignWebhook(secret, ts, body)
	if !VerifyWebhook(secret, ts, sig, body, now) {
		t.Fatal("expected valid signature within clock window")
	}
	if VerifyWebhook(secret, ts, "sha256=deadbeef", body, now) {
		t.Fatal("expected mismatching signature rejected")
	}
	if VerifyWebhook(secret, "1699990000", SignWebhook(secret, "1699990000", body), body, now) {
		t.Fatal("expected expired timestamp (>5m) rejected")
	}
}

func TestStripHTMLPreservesLongDescriptionsAndExtractsTailSignals(t *testing.T) {
	padding := ""
	for range 120 {
		padding += "We build reliable distributed payment platforms serving millions of users. "
	}
	rawHTML := "<p>" + padding + "</p>" +
		"<h3>Requirements</h3><ul><li>Minimal 4 tahun pengalaman Go dan PostgreSQL di skala produksi</li></ul>" +
		"<p>Apply directly at talent@longtail.id</p>"

	norm, ok := NormalizeVacancy(NormalizedVacancy{
		Title:          "Senior Backend Engineer",
		Company:        "LongTail Pay",
		Location:       "Jakarta, Indonesia",
		Description:    &rawHTML,
		SourceProvider: "workable",
		ExternalID:     "lt-4000",
	})
	if !ok {
		t.Fatal("expected valid normalized vacancy")
	}
	if norm.Description == nil || len([]rune(*norm.Description)) <= 3500 {
		t.Fatalf("expected description preserved past 3500 runes, got len=%d", len([]rune(derefStr(norm.Description))))
	}
	if len(norm.Requirements) == 0 {
		t.Fatalf("expected tail requirements extracted past 3500 runes, got empty")
	}
	if norm.ApplyEmail == nil || *norm.ApplyEmail != "talent@longtail.id" {
		t.Fatalf("expected tail apply_email extracted, got %v", norm.ApplyEmail)
	}
}

func TestIndonesianPostedDatesAndExpandedExtraction(t *testing.T) {
	ref := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	str := func(s string) *string { return &s }

	if got := ParsePostedAtTS(str("Baru saja"), ref); got == nil || !got.Equal(ref) {
		t.Fatalf("expected baru saja -> ref, got %v", got)
	}
	if got := ParsePostedAtTS(str("Kemarin"), ref); got == nil || got.Format("2006-01-02") != "2026-12-22" {
		t.Fatalf("expected kemarin -> 2026-12-22, got %v", got)
	}
	if got := ParsePostedAtTS(str("Diposting 3 hari yang lalu"), ref); got == nil || got.Format("2006-01-02") != "2026-12-20" {
		t.Fatalf("expected 3 hari yang lalu -> 2026-12-20, got %v", got)
	}
	if got := ParsePostedAtTS(str("15 Desember 2026"), ref); got == nil || got.Format("2006-01-02") != "2026-12-15" {
		t.Fatalf("expected 15 Desember 2026 parsed, got %v", got)
	}
	if got := ParsePostedAtTS(str("Dec 10, 2026"), ref); got == nil || got.Format("2006-01-02") != "2026-12-10" {
		t.Fatalf("expected Dec 10, 2026 parsed, got %v", got)
	}

	raw := "Syarat & Kualifikasi\n1. Minimal pengalaman Laravel dan Vue selama 2 tahun\n2. Memahami REST API dan Redis untuk caching\nFasilitas\n- Makan siang gratis setiap hari\nLogo: banner@2x.png\nKontak: hire@indo.co.id"
	reqs := ExtractRequirements(raw)
	if len(reqs) != 2 {
		t.Fatalf("expected 2 numbered requirements before Fasilitas section, got %+v", reqs)
	}
	email := ExtractApplyEmail(raw)
	if email == nil || *email != "hire@indo.co.id" {
		t.Fatalf("expected hire@indo.co.id ignoring .png pseudo-email, got %v", email)
	}
	tags := ExtractSkillTags(nil, "Frontend Engineer", "Strong JavaScript and TypeScript skills")
	for _, tag := range tags {
		if tag == "Java" {
			t.Fatalf("did not expect Java tag matched from JavaScript: %+v", tags)
		}
	}
}
