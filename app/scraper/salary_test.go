package scraper

import "testing"

func TestMultiCurrencySalaryParsingAndConversion(t *testing.T) {
	idr := ParseSalary("Rp 8.000.000 - Rp 12.000.000/bulan", "")
	if idr.Currency == nil || *idr.Currency != "IDR" || idr.Period == nil || *idr.Period != "monthly" {
		t.Fatalf("expected IDR monthly salary, got %+v", idr)
	}
	if idr.Min == nil || *idr.Min != 8_000_000 || idr.Max == nil || *idr.Max != 12_000_000 {
		t.Fatalf("unexpected IDR numeric bounds: min=%v max=%v", idr.Min, idr.Max)
	}
	if idr.Display != "Rp 8jt - 12jt/mo" {
		t.Fatalf("unexpected IDR display format: %q", idr.Display)
	}

	idrShort := ParseSalary("", "Kompensasi: Rp 10.5jt - 15jt per bulan + BPJS")
	if idrShort.Min == nil || *idrShort.Min != 10_500_000 || idrShort.Max == nil || *idrShort.Max != 15_000_000 {
		t.Fatalf("expected IDR scaled jt parsing from description, got min=%v max=%v", idrShort.Min, idrShort.Max)
	}

	usd := ParseSalary("$120k - $150k/yr", "")
	if usd.Currency == nil || *usd.Currency != "USD" || usd.Period == nil || *usd.Period != "yearly" {
		t.Fatalf("expected USD yearly salary, got %+v", usd)
	}
	if usd.Display != "$120k - 150k/yr" {
		t.Fatalf("unexpected USD formatted salary: %q", usd.Display)
	}

	unroundedUSD := ParseSalary("$115,689.60 - $150,633.60/yr", "")
	if unroundedUSD.Display != "$116k - 151k/yr" {
		t.Fatalf("expected compact rounded USD salary display, got %q", unroundedUSD.Display)
	}

	eur := ParseSalary("€60,000 - €80,000 per year", "")
	if eur.Currency == nil || *eur.Currency != "EUR" || eur.Min == nil || *eur.Min != 60_000 {
		t.Fatalf("expected EUR parsed salary, got %+v", eur)
	}

	fallback := ParseSalary("", "Fast-growing team without listed figures.")
	if fallback.Display != "Competitive" || fallback.Min != nil || fallback.Currency != nil {
		t.Fatalf("expected Competitive nil salary fallback, got %+v", fallback)
	}

	perksBlurb := ParseSalary("Corporate perks, wellness & growth opportunities.", "")
	if perksBlurb.Display != "Competitive" || perksBlurb.Min != nil || perksBlurb.Currency != nil {
		t.Fatalf("expected perks blurb to fall back to Competitive, got %+v", perksBlurb)
	}

	explicitNumeric := ParseSalary("Rp 10jt + Bonus", "")
	if explicitNumeric.Display != "Rp 10jt + Bonus" && explicitNumeric.Min == nil {
		t.Fatalf("expected explicit numeric salary to be preserved, got %+v", explicitNumeric)
	}

	// Cross-currency comparison: $60k/yr ($5000/mo) > Rp 16jt/mo (~$1000/mo)
	usdMonthly := EstimateMonthlyUSD(60_000, "USD", "yearly")
	idrMonthly := EstimateMonthlyUSD(16_000_000, "IDR", "monthly")
	if usdMonthly <= idrMonthly || idrMonthly != 1000 {
		t.Fatalf("unexpected cross-currency comparison: usd=%d idr=%d", usdMonthly, idrMonthly)
	}

	shorthandIDR := ParseSalary("Rp 8 - 12 juta/bulan", "")
	if shorthandIDR.Min == nil || *shorthandIDR.Min != 8_000_000 || shorthandIDR.Max == nil || *shorthandIDR.Max != 12_000_000 {
		t.Fatalf("expected shorthand IDR range 8-12jt, got %+v", shorthandIDR)
	}

	shorthandUSD := ParseSalary("$120 - 150k/yr", "")
	if shorthandUSD.Min == nil || *shorthandUSD.Min != 120_000 || shorthandUSD.Max == nil || *shorthandUSD.Max != 150_000 {
		t.Fatalf("expected shorthand USD range 120-150k, got %+v", shorthandUSD)
	}

	allowanceSkip := ParseSalary("", "Uang makan Rp 50.000/hari\nTHP Rp 6.500.000 - Rp 8.000.000/bulan")
	if allowanceSkip.Min == nil || *allowanceSkip.Min != 6_500_000 || allowanceSkip.Max == nil || *allowanceSkip.Max != 8_000_000 {
		t.Fatalf("expected THP salary skipping tiny meal allowance, got %+v", allowanceSkip)
	}

	umr := ParseSalary("UMR", "")
	if umr.Display != "Competitive" || umr.Min != nil {
		t.Fatalf("expected UMR to fall back to Competitive, got %+v", umr)
	}
}
