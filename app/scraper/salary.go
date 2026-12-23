package scraper

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
)

type ParsedSalary struct {
	Display  string
	Min      *int64
	Max      *int64
	Currency *string
	Period   *string
}

var (
	salaryCurrencyRangeRe = regexp.MustCompile(`(?i)(Rp\.?|IDR|S\$|SGD|A\$|AUD|RM|MYR|USD|EUR|GBP|\$|€|£)\s*([0-9][0-9.,]*(?:\s*(?:k|rb|ribu|jt|juta|m))?)(?:\s*(?:-|to|s\/d|sd|sampai|hingga|–|—)\s*(?:Rp\.?|IDR|S\$|SGD|A\$|AUD|RM|MYR|USD|EUR|GBP|\$|€|£)?\s*([0-9][0-9.,]*(?:\s*(?:k|rb|ribu|jt|juta|m))?))?(?:\s*\+)?(?:\s*(?:\/|per)\s*(month|mo|bulan|bln|year|yr|tahun|thn|annum|hour|hr|jam))?`)
	salaryKeywordLineRe   = regexp.MustCompile(`(?i)(gaji|salary|kompensasi|upah|penghasilan|thp|take\s*home\s*pay|compensation|pay|remuneration|benefit|rp\.?|idr|sgd|usd|eur|gbp|\$|€|£)`)
)

// ParseSalary extracts structured compensation data from explicit salary strings or description text.
func ParseSalary(explicit, description string) ParsedSalary {
	if trimmed := strings.TrimSpace(explicit); trimmed != "" {
		if parsed, ok := parseSalaryFragment(trimmed); ok {
			return parsed
		}
		// Non-numeric perks blurbs ("Corporate perks...") should not masquerade as salary.
		if !isGenericSalaryLabel(trimmed) && containsDigit(trimmed) {
			return ParsedSalary{Display: limitRunes(trimmed, 80)}
		}
	}

	if cleanDesc := strings.TrimSpace(description); cleanDesc != "" {
		for _, line := range strings.Split(cleanDesc, "\n") {
			if !salaryKeywordLineRe.MatchString(line) {
				continue
			}
			if parsed, ok := parseSalaryFragment(line); ok {
				return parsed
			}
		}
	}

	return ParsedSalary{Display: "Competitive"}
}

// NewStructuredSalary normalizes numeric salary attributes provided directly by structured feeds.
func NewStructuredSalary(minVal, maxVal *int64, currency, period string) ParsedSalary {
	cur := normalizeCurrencyCode(currency)
	if cur == "" || (minVal == nil && maxVal == nil) {
		return ParsedSalary{Display: "Competitive"}
	}

	var lo, hi *int64
	if minVal != nil && *minVal > 0 {
		v := *minVal
		lo = &v
	}
	if maxVal != nil && *maxVal > 0 {
		v := *maxVal
		hi = &v
	}
	if lo == nil && hi == nil {
		return ParsedSalary{Display: "Competitive"}
	}
	if lo != nil && hi != nil && *hi < *lo {
		lo, hi = hi, lo
	}

	per := normalizePeriod(period, lo, hi, cur)
	display := FormatSalary(lo, hi, cur, per)
	return ParsedSalary{
		Display:  display,
		Min:      lo,
		Max:      hi,
		Currency: &cur,
		Period:   &per,
	}
}

func parseSalaryFragment(raw string) (ParsedSalary, bool) {
	allMatches := salaryCurrencyRangeRe.FindAllStringSubmatch(raw, 5)
	for _, matches := range allMatches {
		if parsed, ok := parseSalaryMatch(raw, matches); ok {
			return parsed, true
		}
	}
	return ParsedSalary{}, false
}

func parseSalaryMatch(raw string, matches []string) (ParsedSalary, bool) {
	if len(matches) == 0 {
		return ParsedSalary{}, false
	}

	cur := normalizeCurrencyCode(matches[1])
	if cur == "" {
		return ParsedSalary{}, false
	}

	minToken := matches[2]
	maxToken := matches[3]
	// Inherit trailing unit multiplier on shorthand ranges like "Rp 8 - 12 juta" or "$120 - 150k".
	if strings.TrimSpace(maxToken) != "" && extractScaleSuffix(minToken) == "" {
		if sharedSuffix := extractScaleSuffix(maxToken); sharedSuffix != "" && !strings.ContainsAny(minToken, ".,") {
			minToken = strings.TrimSpace(minToken) + sharedSuffix
		}
	}

	minParsed, ok := parseScaledNumber(minToken, cur)
	if !ok || minParsed <= 0 {
		return ParsedSalary{}, false
	}

	var maxPtr *int64
	if strings.TrimSpace(maxToken) != "" {
		if maxParsed, okMax := parseScaledNumber(maxToken, cur); okMax && maxParsed > 0 {
			if maxParsed < minParsed {
				minParsed, maxParsed = maxParsed, minParsed
			}
			maxPtr = &maxParsed
		}
	}

	per := inferSalaryPeriod(raw, matches[4], cur, minParsed, maxPtr)
	display := FormatSalary(&minParsed, maxPtr, cur, per)
	return ParsedSalary{
		Display:  display,
		Min:      &minParsed,
		Max:      maxPtr,
		Currency: &cur,
		Period:   &per,
	}, true
}

func extractScaleSuffix(token string) string {
	clean := strings.ToLower(strings.TrimSpace(token))
	for _, suffix := range []string{"juta", "jt", "ribu", "rb", "k", "m"} {
		if strings.HasSuffix(clean, suffix) {
			return suffix
		}
	}
	return ""
}

func parseScaledNumber(token string, currency string) (int64, bool) {
	clean := strings.ToLower(strings.TrimSpace(token))
	if clean == "" {
		return 0, false
	}

	multiplier := float64(1)
	switch {
	case strings.HasSuffix(clean, "juta"):
		multiplier = 1_000_000
		clean = strings.TrimSpace(strings.TrimSuffix(clean, "juta"))
	case strings.HasSuffix(clean, "jt"):
		multiplier = 1_000_000
		clean = strings.TrimSpace(strings.TrimSuffix(clean, "jt"))
	case strings.HasSuffix(clean, "ribu"):
		multiplier = 1_000
		clean = strings.TrimSpace(strings.TrimSuffix(clean, "ribu"))
	case strings.HasSuffix(clean, "rb"):
		multiplier = 1_000
		clean = strings.TrimSpace(strings.TrimSuffix(clean, "rb"))
	case strings.HasSuffix(clean, "k"):
		multiplier = 1_000
		clean = strings.TrimSpace(strings.TrimSuffix(clean, "k"))
	case strings.HasSuffix(clean, "m"):
		multiplier = 1_000_000
		clean = strings.TrimSpace(strings.TrimSuffix(clean, "m"))
	}

	normalized := clean
	if multiplier > 1 {
		// Scaled expressions like "8.5jt", "8,5jt", or "$8.5k" use dot/comma as decimal separator.
		normalized = strings.ReplaceAll(normalized, ",", ".")
	} else {
		// Unscaled amounts like "8.000.000", "12,000,000", or "120,000" strip thousands grouping separators.
		normalized = stripGroupingSeparators(normalized)
	}

	val, err := strconv.ParseFloat(normalized, 64)
	if err != nil || math.IsNaN(val) || math.IsInf(val, 0) || val <= 0 {
		return 0, false
	}

	scaled := int64(math.Round(val * multiplier))
	// Guard against tiny nonsense tokens like "$5" unless hourly rate.
	if currency == "IDR" && scaled < 100_000 {
		return 0, false
	}
	return scaled, true
}

func stripGroupingSeparators(raw string) string {
	lastDot := strings.LastIndex(raw, ".")
	lastComma := strings.LastIndex(raw, ",")
	// Mixed separators distinguish decimal point from thousands grouping (e.g. 115,689.60 vs 8.000.000,50).
	if lastDot >= 0 && lastComma >= 0 {
		if lastDot > lastComma {
			return strings.ReplaceAll(raw, ",", "")
		}
		return strings.ReplaceAll(strings.ReplaceAll(raw, ".", ""), ",", ".")
	}
	// Multiple dots or commas clearly represent grouping separators (e.g. 8.000.000).
	if strings.Count(raw, ".") > 1 || strings.Count(raw, ",") > 1 {
		s := strings.ReplaceAll(raw, ".", "")
		return strings.ReplaceAll(s, ",", "")
	}
	// Single separator followed by exactly 3 digits (e.g. 120,000 or 8.500 -> thousands).
	if idx := strings.IndexAny(raw, ".,"); idx >= 0 && len(raw)-idx-1 == 3 {
		s := strings.ReplaceAll(raw, ".", "")
		return strings.ReplaceAll(s, ",", "")
	}
	return strings.ReplaceAll(raw, ",", ".")
}

func inferSalaryPeriod(fullText, explicitUnit, currency string, minVal int64, maxVal *int64) string {
	combined := strings.ToLower(strings.TrimSpace(explicitUnit + " " + fullText))
	switch {
	case strings.Contains(combined, "/hr"), strings.Contains(combined, "hour"), strings.Contains(combined, "/jam"):
		return "hourly"
	case strings.Contains(combined, "/mo"), strings.Contains(combined, "month"), strings.Contains(combined, "/bln"), strings.Contains(combined, "bulan"):
		return "monthly"
	case strings.Contains(combined, "/yr"), strings.Contains(combined, "year"), strings.Contains(combined, "annual"), strings.Contains(combined, "/thn"), strings.Contains(combined, "tahun"), strings.Contains(combined, "annum"):
		return "yearly"
	}

	ref := minVal
	if maxVal != nil && *maxVal > ref {
		ref = *maxVal
	}

	switch currency {
	case "IDR":
		if ref >= 120_000_000 {
			return "yearly"
		}
		return "monthly"
	case "SGD", "MYR":
		if ref >= 30_000 {
			return "yearly"
		}
		return "monthly"
	default:
		if ref < 500 {
			return "hourly"
		}
		if ref < 20_000 {
			return "monthly"
		}
		return "yearly"
	}
}

func normalizePeriod(raw string, minVal, maxVal *int64, currency string) string {
	lower := strings.ToLower(strings.TrimSpace(raw))
	switch {
	case strings.Contains(lower, "hour"), strings.Contains(lower, "hr"):
		return "hourly"
	case strings.Contains(lower, "month"), strings.Contains(lower, "mo"):
		return "monthly"
	case strings.Contains(lower, "year"), strings.Contains(lower, "yr"), strings.Contains(lower, "annual"):
		return "yearly"
	default:
		var ref int64
		if minVal != nil {
			ref = *minVal
		}
		return inferSalaryPeriod("", "", currency, ref, maxVal)
	}
}

func normalizeCurrencyCode(raw string) string {
	switch strings.ToUpper(strings.TrimSpace(strings.TrimSuffix(raw, "."))) {
	case "RP", "IDR":
		return "IDR"
	case "$", "USD":
		return "USD"
	case "S$", "SGD":
		return "SGD"
	case "€", "EUR":
		return "EUR"
	case "£", "GBP":
		return "GBP"
	case "RM", "MYR":
		return "MYR"
	case "A$", "AUD":
		return "AUD"
	default:
		return ""
	}
}

// FormatSalary formats numeric salary values concisely for JobHub UI cards.
func FormatSalary(minVal, maxVal *int64, currency, period string) string {
	cur := normalizeCurrencyCode(currency)
	if cur == "" {
		cur = "USD"
	}
	perSuffix := "/yr"
	switch period {
	case "monthly":
		perSuffix = "/mo"
	case "hourly":
		perSuffix = "/hr"
	}

	prefix := currencySymbol(cur)
	if minVal != nil && maxVal != nil && *maxVal > *minVal {
		return fmt.Sprintf("%s%s - %s%s", prefix, formatCompactNumber(*minVal, cur), formatCompactNumber(*maxVal, cur), perSuffix)
	}
	if minVal != nil {
		return fmt.Sprintf("%s%s%s", prefix, formatCompactNumber(*minVal, cur), perSuffix)
	}
	if maxVal != nil {
		return fmt.Sprintf("Up to %s%s%s", prefix, formatCompactNumber(*maxVal, cur), perSuffix)
	}
	return "Competitive"
}

func currencySymbol(currency string) string {
	switch currency {
	case "IDR":
		return "Rp "
	case "SGD":
		return "S$"
	case "EUR":
		return "€"
	case "GBP":
		return "£"
	case "MYR":
		return "RM "
	case "AUD":
		return "A$"
	default:
		return "$"
	}
}

func formatCompactNumber(val int64, currency string) string {
	if currency == "IDR" {
		if val >= 1_000_000 {
			millions := float64(val) / 1_000_000
			if val%1_000_000 == 0 {
				return fmt.Sprintf("%.0fjt", millions)
			}
			return fmt.Sprintf("%.1fjt", millions)
		}
		if val >= 1_000 {
			return fmt.Sprintf("%drb", val/1_000)
		}
		return strconv.FormatInt(val, 10)
	}

	if val >= 1_000 {
		if val%1_000 == 0 {
			return fmt.Sprintf("%dk", val/1_000)
		}
		if val%100 == 0 {
			return fmt.Sprintf("%.1fk", float64(val)/1_000)
		}
		if val >= 10_000 {
			return fmt.Sprintf("%dk", int64(math.Round(float64(val)/1_000)))
		}
	}
	return strconv.FormatInt(val, 10)
}

// EstimateMonthlyUSD normalizes a structured salary into approximate monthly USD strictly for ranking comparisons.
func EstimateMonthlyUSD(amount int64, currency, period string) int64 {
	if amount <= 0 {
		return 0
	}

	monthlyNative := amount
	switch strings.ToLower(strings.TrimSpace(period)) {
	case "yearly":
		monthlyNative = amount / 12
	case "hourly":
		monthlyNative = amount * 160
	}

	switch normalizeCurrencyCode(currency) {
	case "IDR":
		return monthlyNative / 16_000
	case "SGD":
		return (monthlyNative * 74) / 100
	case "EUR":
		return (monthlyNative * 108) / 100
	case "GBP":
		return (monthlyNative * 126) / 100
	case "AUD":
		return (monthlyNative * 65) / 100
	case "MYR":
		return (monthlyNative * 22) / 100
	default:
		return monthlyNative
	}
}

func isGenericSalaryLabel(raw string) bool {
	lower := strings.ToLower(strings.TrimSpace(raw))
	switch lower {
	case "", "competitive", "negotiable", "dirahasiakan", "undisclosed", "umr", "umk", "n/a", "-":
		return true
	default:
		return false
	}
}

func containsDigit(s string) bool {
	for _, r := range s {
		if r >= '0' && r <= '9' {
			return true
		}
	}
	return false
}

func limitRunes(raw string, maxRunes int) string {
	runes := []rune(strings.TrimSpace(raw))
	if len(runes) <= maxRunes {
		return string(runes)
	}
	return strings.TrimSpace(string(runes[:maxRunes]))
}
