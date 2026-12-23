package scraper

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

var (
	relativePostedPattern = regexp.MustCompile(`^(\d+)\+?\s*(m|min|mins|minute|minutes|menit|mnt|h|hr|hrs|hour|hours|jam|d|day|days|hari|w|wk|wks|week|weeks|minggu|mgg|mo|mon|month|months|bulan|bln)\s*(?:yang\s+)?(?:ago|lalu)$`)
	textDatePattern       = regexp.MustCompile(`(?i)^(\d{1,2})\s+([a-z]+)\s+(\d{4})$`)
)

var indonesianMonths = map[string]time.Month{
	"jan": time.January, "januari": time.January, "january": time.January,
	"feb": time.February, "februari": time.February, "february": time.February,
	"mar": time.March, "maret": time.March, "march": time.March,
	"apr": time.April, "april": time.April,
	"mei": time.May, "may": time.May,
	"jun": time.June, "juni": time.June, "june": time.June,
	"jul": time.July, "juli": time.July, "july": time.July,
	"agu": time.August, "ags": time.August, "agustus": time.August, "aug": time.August, "august": time.August,
	"sep": time.September, "sept": time.September, "september": time.September,
	"okt": time.October, "oktober": time.October, "oct": time.October, "october": time.October,
	"nov": time.November, "november": time.November,
	"des": time.December, "desember": time.December, "dec": time.December, "december": time.December,
}

func ParsePostedAtTS(raw *string, ref time.Time) *time.Time {
	if raw == nil {
		return nil
	}
	trimmed := strings.TrimSpace(*raw)
	if trimmed == "" {
		return nil
	}
	ref = ref.UTC()

	for _, layout := range []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02T15:04:05",
		"2006-01-02 15:04:05",
		"2006-01-02",
		"Jan 2, 2006",
		"January 2, 2006",
	} {
		if parsed, err := time.Parse(layout, trimmed); err == nil {
			utc := parsed.UTC()
			return &utc
		}
	}

	lower := strings.ToLower(trimmed)
	for _, prefix := range []string{"posted ", "reposted ", "diposting ", "ditayangkan ", "diperbarui ", "updated "} {
		lower = strings.TrimPrefix(lower, prefix)
	}
	lower = strings.TrimSpace(lower)

	switch lower {
	case "just now", "today", "new", "baru saja", "hari ini", "baru":
		t := ref
		return &t
	case "yesterday", "kemarin":
		t := ref.AddDate(0, 0, -1)
		return &t
	}

	if dMatch := textDatePattern.FindStringSubmatch(lower); len(dMatch) == 4 {
		day, dayErr := strconv.Atoi(dMatch[1])
		year, yearErr := strconv.Atoi(dMatch[3])
		month, monthOK := indonesianMonths[dMatch[2]]
		if dayErr == nil && yearErr == nil && monthOK && day >= 1 && day <= 31 && year >= 2000 && year <= 2100 {
			t := time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
			return &t
		}
	}

	match := relativePostedPattern.FindStringSubmatch(lower)
	if len(match) != 3 {
		return nil
	}
	qty, err := strconv.Atoi(match[1])
	if err != nil || qty < 0 {
		return nil
	}

	var t time.Time
	switch match[2] {
	case "m", "min", "mins", "minute", "minutes", "menit", "mnt":
		t = ref.Add(-time.Duration(qty) * time.Minute)
	case "h", "hr", "hrs", "hour", "hours", "jam":
		t = ref.Add(-time.Duration(qty) * time.Hour)
	case "d", "day", "days", "hari":
		t = ref.AddDate(0, 0, -qty)
	case "w", "wk", "wks", "week", "weeks", "minggu", "mgg":
		t = ref.AddDate(0, 0, -7*qty)
	case "mo", "mon", "month", "months", "bulan", "bln":
		t = ref.AddDate(0, -qty, 0)
	default:
		return nil
	}
	return &t
}
