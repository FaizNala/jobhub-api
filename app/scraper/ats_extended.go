package scraper

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"go.laravel.com/httpclient"

	"app/models"
)

type workableV3Location struct {
	City        string `json:"city"`
	Country     string `json:"country"`
	CountryCode string `json:"countryCode"`
	Region      string `json:"region"`
}

type workableV3Response struct {
	NextPage string `json:"nextPage"`
	Results  []struct {
		Shortcode  string               `json:"shortcode"`
		Title      string               `json:"title"`
		Remote     bool                 `json:"remote"`
		Workplace  string               `json:"workplace"`
		Type       string               `json:"type"`
		State      string               `json:"state"`
		Published  string               `json:"published"`
		Department []string             `json:"department"`
		Location   workableV3Location   `json:"location"`
		Locations  []workableV3Location `json:"locations"`
	} `json:"results"`
}

func fetchWorkable(ctx context.Context, timeout time.Duration, source models.VacancySource, slug string) ([]NormalizedVacancy, error) {
	const maxPages = 15
	endpoint := fmt.Sprintf("https://apply.workable.com/api/v3/accounts/%s/jobs", slug)
	cutoff := time.Now().UTC().AddDate(0, 0, -30)

	out := make([]NormalizedVacancy, 0)
	seenShortcodes := make(map[string]struct{})
	nextPage := ""

	for range maxPages {
		reqBody := map[string]any{
			"query":      "",
			"location":   []string{},
			"department": []string{},
			"worktype":   []string{},
			"remote":     []string{},
		}
		if nextPage != "" {
			reqBody["token"] = nextPage
		}

		res, err := httpclient.Timeout(timeout).AcceptJSON().JSON(reqBody).Post(ctx, endpoint)
		if err != nil {
			return nil, err
		}
		if res.Status >= http.StatusBadRequest {
			return nil, fmt.Errorf("workable HTTP %d", res.Status)
		}

		decoded, err := res.JSON[workableV3Response]()
		if err != nil {
			return nil, fmt.Errorf("decode workable payload: %w", err)
		}
		if len(decoded.Results) == 0 {
			break
		}

		allStale := true
		for _, item := range decoded.Results {
			shortcode := strings.TrimSpace(item.Shortcode)
			if shortcode == "" {
				continue
			}
			if _, dup := seenShortcodes[shortcode]; dup {
				continue
			}
			seenShortcodes[shortcode] = struct{}{}

			if item.State != "" && !strings.EqualFold(item.State, "published") {
				continue
			}

			postedAt := normalizeDatePrefix(item.Published)
			if postedAt != nil {
				if parsed, parseErr := time.Parse("2006-01-02", *postedAt); parseErr == nil && !parsed.Before(cutoff) {
					allStale = false
				}
			} else {
				allStale = false
			}

			var tags []string
			for _, dept := range item.Department {
				if trimmed := strings.TrimSpace(dept); trimmed != "" {
					tags = append(tags, trimmed)
				}
			}

			loc := item.Location
			if loc.City == "" && loc.Country == "" && len(item.Locations) > 0 {
				loc = item.Locations[0]
			}
			city := strings.TrimSpace(loc.City)
			country := strings.TrimSpace(loc.Country)
			var ccPtr *string
			if code := strings.ToUpper(strings.TrimSpace(loc.CountryCode)); len(code) == 2 {
				ccPtr = &code
			}

			location := joinLocationParts(city, country)
			workplace := ""
			switch strings.ToLower(strings.TrimSpace(item.Workplace)) {
			case "remote":
				workplace = models.WorkplaceRemote
			case "hybrid":
				workplace = models.WorkplaceHybrid
			case "on_site":
				workplace = models.WorkplaceOnSite
			}
			if item.Remote && workplace == "" {
				workplace = models.WorkplaceRemote
			}

			employment := item.Type
			switch strings.ToLower(strings.TrimSpace(item.Type)) {
			case "full":
				employment = models.EmploymentFullTime
			case "part":
				employment = models.EmploymentPartTime
			case "contract":
				employment = models.EmploymentContract
			case "internship":
				employment = models.EmploymentInternship
			}

			rawURL := fmt.Sprintf("https://apply.workable.com/%s/j/%s/", slug, shortcode)
			if norm, ok := NormalizeVacancy(NormalizedVacancy{
				Title:          item.Title,
				Company:        cmp.Or(source.CompanyName, source.BoardSlug),
				Location:       location,
				WorkplaceType:  workplace,
				EmploymentType: employment,
				Category:       source.DefaultCategory,
				Tags:           tags,
				PostedAt:       postedAt,
				SourceProvider: models.ScraperProviderWorkable,
				ExternalID:     shortcode,
				RawURL:         &rawURL,
				CountryCode:    ccPtr,
			}); ok {
				out = append(out, norm)
			}
		}

		if allStale || strings.TrimSpace(decoded.NextPage) == "" {
			break
		}
		nextPage = decoded.NextPage
	}

	return out, nil
}

func fetchSmartRecruiters(ctx context.Context, timeout time.Duration, source models.VacancySource, boardSlug string) ([]NormalizedVacancy, error) {
	companySlug, countryFilter, hasCountry := strings.Cut(strings.TrimSpace(boardSlug), ":")
	escapedCompany := url.PathEscape(strings.TrimSpace(companySlug))
	endpoint := fmt.Sprintf("https://api.smartrecruiters.com/v1/companies/%s/postings?limit=100", escapedCompany)
	countryFilter = strings.ToLower(strings.TrimSpace(countryFilter))
	if hasCountry && countryFilter != "" {
		endpoint += "&country=" + url.QueryEscape(countryFilter)
	}

	res, err := httpclient.Timeout(timeout).AcceptJSON().Get(ctx, endpoint)
	if err != nil {
		return nil, err
	}
	if res.Status >= http.StatusBadRequest {
		return nil, fmt.Errorf("smartrecruiters HTTP %d", res.Status)
	}

	decoded, err := res.JSON[struct {
		Content []struct {
			ID           string `json:"id"`
			Name         string `json:"name"`
			ReleasedDate string `json:"releasedDate"`
			Company      struct {
				Identifier string `json:"identifier"`
				Name       string `json:"name"`
			} `json:"company"`
			Location struct {
				City         string `json:"city"`
				Country      string `json:"country"`
				Remote       bool   `json:"remote"`
				Hybrid       bool   `json:"hybrid"`
				FullLocation string `json:"fullLocation"`
			} `json:"location"`
			Function struct {
				Label string `json:"label"`
			} `json:"function"`
			TypeOfEmployment struct {
				Label string `json:"label"`
			} `json:"typeOfEmployment"`
		} `json:"content"`
	}]()
	if err != nil {
		return nil, fmt.Errorf("decode smartrecruiters payload: %w", err)
	}

	out := make([]NormalizedVacancy, 0, len(decoded.Content))
	for _, item := range decoded.Content {
		var tags []string
		if item.Function.Label != "" {
			tags = append(tags, item.Function.Label)
		}

		cc := strings.ToUpper(strings.TrimSpace(item.Location.Country))
		if len(cc) != 2 && len(countryFilter) == 2 {
			cc = strings.ToUpper(countryFilter)
		}
		var ccPtr *string
		if len(cc) == 2 {
			ccPtr = &cc
		}

		countryLabel := cc
		if cc == "ID" {
			countryLabel = "Indonesia"
		}
		location := joinLocationParts(item.Location.City, countryLabel)
		if location == "" {
			location = item.Location.FullLocation
		}

		workplace := ""
		switch {
		case item.Location.Remote:
			workplace = models.WorkplaceRemote
		case item.Location.Hybrid:
			workplace = models.WorkplaceHybrid
		}

		compID := cmp.Or(strings.TrimSpace(item.Company.Identifier), strings.TrimSpace(companySlug))
		rawURL := fmt.Sprintf("https://jobs.smartrecruiters.com/%s/%s", url.PathEscape(compID), url.PathEscape(strings.TrimSpace(item.ID)))
		postedAt := normalizeDatePrefix(item.ReleasedDate)
		if norm, ok := NormalizeVacancy(NormalizedVacancy{
			Title:          item.Name,
			Company:        cmp.Or(strings.TrimSpace(item.Company.Name), source.CompanyName, companySlug),
			Location:       location,
			WorkplaceType:  workplace,
			EmploymentType: item.TypeOfEmployment.Label,
			Category:       source.DefaultCategory,
			Tags:           tags,
			PostedAt:       postedAt,
			SourceProvider: models.ScraperProviderSmartRecruiters,
			ExternalID:     item.ID,
			RawURL:         &rawURL,
			CountryCode:    ccPtr,
		}); ok {
			out = append(out, norm)
		}
	}
	return out, nil
}

// FetchWorkableDetail retrieves full job description, structured requirements, and benefits from Workable's v2 posting endpoint.
func FetchWorkableDetail(ctx context.Context, timeout time.Duration, slug, shortcode string) (string, []string, error) {
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	endpoint := fmt.Sprintf(
		"https://apply.workable.com/api/v2/accounts/%s/jobs/%s",
		url.PathEscape(strings.TrimSpace(slug)),
		url.PathEscape(strings.TrimSpace(shortcode)),
	)
	res, err := httpclient.Timeout(timeout).AcceptJSON().Get(ctx, endpoint)
	if err != nil {
		return "", nil, err
	}
	if res.Status >= http.StatusBadRequest {
		return "", nil, fmt.Errorf("workable detail HTTP %d", res.Status)
	}

	decoded, err := res.JSON[struct {
		Description  string `json:"description"`
		Requirements string `json:"requirements"`
		Benefits     string `json:"benefits"`
	}]()
	if err != nil {
		return "", nil, fmt.Errorf("decode workable detail: %w", err)
	}

	var parts []string
	var reqs []string
	if d := strings.TrimSpace(decoded.Description); d != "" {
		parts = append(parts, d)
	}
	if req := strings.TrimSpace(decoded.Requirements); req != "" {
		parts = append(parts, "<h3>Requirements</h3>\n"+req)
		reqs = ExtractRequirements("<h3>Requirements</h3>\n" + req)
	}
	if ben := strings.TrimSpace(decoded.Benefits); ben != "" {
		parts = append(parts, "<h3>Benefits</h3>\n"+ben)
	}
	return strings.Join(parts, "\n\n"), reqs, nil
}

// FetchSmartRecruitersDetail retrieves full job ad sections and structured qualifications from SmartRecruiters' public posting detail endpoint.
func FetchSmartRecruitersDetail(ctx context.Context, timeout time.Duration, boardSlug, postingID string) (string, []string, error) {
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	companySlug, _, _ := strings.Cut(strings.TrimSpace(boardSlug), ":")
	endpoint := fmt.Sprintf(
		"https://api.smartrecruiters.com/v1/companies/%s/postings/%s",
		url.PathEscape(strings.TrimSpace(companySlug)),
		url.PathEscape(strings.TrimSpace(postingID)),
	)
	res, err := httpclient.Timeout(timeout).AcceptJSON().Get(ctx, endpoint)
	if err != nil {
		return "", nil, err
	}
	if res.Status >= http.StatusBadRequest {
		return "", nil, fmt.Errorf("smartrecruiters detail HTTP %d", res.Status)
	}

	decoded, err := res.JSON[struct {
		JobAd struct {
			Sections struct {
				JobDescription struct {
					Text string `json:"text"`
				} `json:"jobDescription"`
				Qualifications struct {
					Text string `json:"text"`
				} `json:"qualifications"`
				AdditionalInformation struct {
					Text string `json:"text"`
				} `json:"additionalInformation"`
			} `json:"sections"`
		} `json:"jobAd"`
	}]()
	if err != nil {
		return "", nil, fmt.Errorf("decode smartrecruiters detail: %w", err)
	}

	var parts []string
	var reqs []string
	sec := decoded.JobAd.Sections
	if d := strings.TrimSpace(sec.JobDescription.Text); d != "" {
		parts = append(parts, d)
	}
	if q := strings.TrimSpace(sec.Qualifications.Text); q != "" {
		parts = append(parts, "<h3>Qualifications</h3>\n"+q)
		reqs = ExtractRequirements("<h3>Qualifications</h3>\n" + q)
	}
	if extra := strings.TrimSpace(sec.AdditionalInformation.Text); extra != "" {
		parts = append(parts, extra)
	}
	return strings.Join(parts, "\n\n"), reqs, nil
}
