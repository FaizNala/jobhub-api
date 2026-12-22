package scraper

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

var relativePostedPattern = regexp.MustCompile(`^(\d+)\+?\s*(m|min|mins|minute|minutes|h|hr|hrs|hour|hours|d|day|days|w|wk|wks|week|weeks|mo|mon|month|months)\s*ago$`)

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
	} {
		if parsed, err := time.Parse(layout, trimmed); err == nil {
			utc := parsed.UTC()
			return &utc
		}
	}

	lower := strings.ToLower(trimmed)
	lower = strings.TrimPrefix(lower, "posted ")
	lower = strings.TrimPrefix(lower, "reposted ")
	lower = strings.TrimSpace(lower)

	switch lower {
	case "just now", "today", "new":
		t := ref
		return &t
	case "yesterday":
		t := ref.AddDate(0, 0, -1)
		return &t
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
	case "m", "min", "mins", "minute", "minutes":
		t = ref.Add(-time.Duration(qty) * time.Minute)
	case "h", "hr", "hrs", "hour", "hours":
		t = ref.Add(-time.Duration(qty) * time.Hour)
	case "d", "day", "days":
		t = ref.AddDate(0, 0, -qty)
	case "w", "wk", "wks", "week", "weeks":
		t = ref.AddDate(0, 0, -7*qty)
	case "mo", "mon", "month", "months":
		t = ref.AddDate(0, -qty, 0)
	default:
		return nil
	}
	return &t
}
