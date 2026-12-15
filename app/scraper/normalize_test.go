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
	if got := InferWorkplaceType("WFO", "Surabaya", "Admin"); got != models.WorkplaceOnSite {
		t.Fatalf("expected WFO -> On-Site, got %q", got)
	}
	if got := InferCountryCode("Worldwide"); got != nil {
		t.Fatalf("expected nil country_code for Worldwide, got %v", *got)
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
