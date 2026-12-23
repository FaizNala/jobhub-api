package scraper

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/httpclient"

	"app/models"
	"app/services"
)

func FetchSourceVacancies(ctx context.Context, cfg services.ScraperConfig, source models.VacancySource) ([]NormalizedVacancy, error) {
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = 15 * time.Second
	}

	slug := url.PathEscape(strings.TrimSpace(source.BoardSlug))
	switch strings.ToLower(strings.TrimSpace(source.Provider)) {
	case models.ScraperProviderGreenhouse:
		return fetchGreenhouse(ctx, timeout, source, slug)
	case models.ScraperProviderLever:
		return fetchLever(ctx, timeout, source, slug)
	case models.ScraperProviderAshby:
		return fetchAshby(ctx, timeout, source, slug)
	case models.ScraperProviderWorkable:
		return fetchWorkable(ctx, timeout, source, slug)
	case models.ScraperProviderSmartRecruiters:
		return fetchSmartRecruiters(ctx, timeout, source, source.BoardSlug)
	case models.ScraperProviderRemotive:
		query := ""
		if !strings.EqualFold(strings.TrimSpace(source.BoardSlug), "all") {
			query = source.BoardSlug
		}
		return FetchRemotiveSearch(ctx, timeout, query)
	case models.ScraperProviderHimalayas:
		return fetchHimalayas(ctx, timeout)
	default:
		return nil, fmt.Errorf("unsupported vacancy source provider %q", source.Provider)
	}
}

func fetchGreenhouse(ctx context.Context, timeout time.Duration, source models.VacancySource, slug string) ([]NormalizedVacancy, error) {
	endpoint := fmt.Sprintf("https://boards-api.greenhouse.io/v1/boards/%s/jobs?content=true", slug)
	res, err := httpclient.Timeout(timeout).AcceptJSON().Get(ctx, endpoint)
	if err != nil {
		return nil, err
	}
	if res.Status >= http.StatusBadRequest {
		return nil, fmt.Errorf("greenhouse HTTP %d", res.Status)
	}

	decoded, err := res.JSON[struct {
		Jobs []struct {
			ID             int64  `json:"id"`
			Title          string `json:"title"`
			AbsoluteURL    string `json:"absolute_url"`
			Content        string `json:"content"`
			FirstPublished string `json:"first_published"`
			UpdatedAt      string `json:"updated_at"`
			Location       struct {
				Name string `json:"name"`
			} `json:"location"`
			Departments []struct {
				Name string `json:"name"`
			} `json:"departments"`
		} `json:"jobs"`
	}]()
	if err != nil {
		return nil, fmt.Errorf("decode greenhouse payload: %w", err)
	}

	out := make([]NormalizedVacancy, 0, len(decoded.Jobs))
	for _, item := range decoded.Jobs {
		var tags []string
		for _, dept := range item.Departments {
			if dept.Name != "" {
				tags = append(tags, dept.Name)
			}
		}
		rawURL := item.AbsoluteURL
		desc := item.Content
		// Prefer first_published so edits to stale postings do not bypass the freshness window.
		postedAt := normalizeDatePrefix(cmp.Or(item.FirstPublished, item.UpdatedAt))
		if norm, ok := NormalizeVacancy(NormalizedVacancy{
			Title:          item.Title,
			Company:        cmp.Or(source.CompanyName, source.BoardSlug),
			Location:       item.Location.Name,
			Category:       source.DefaultCategory,
			Tags:           tags,
			Description:    &desc,
			PostedAt:       postedAt,
			SourceProvider: models.ScraperProviderGreenhouse,
			ExternalID:     strconv.FormatInt(item.ID, 10),
			RawURL:         &rawURL,
		}); ok {
			out = append(out, norm)
		}
	}
	return out, nil
}

func fetchLever(ctx context.Context, timeout time.Duration, source models.VacancySource, slug string) ([]NormalizedVacancy, error) {
	endpoint := fmt.Sprintf("https://api.lever.co/v0/postings/%s?mode=json", slug)
	res, err := httpclient.Timeout(timeout).AcceptJSON().Get(ctx, endpoint)
	if err != nil {
		return nil, err
	}
	if res.Status >= http.StatusBadRequest {
		return nil, fmt.Errorf("lever HTTP %d", res.Status)
	}

	items, err := res.JSON[[]struct {
		ID               string `json:"id"`
		Text             string `json:"text"`
		HostedURL        string `json:"hostedUrl"`
		WorkplaceType    string `json:"workplaceType"`
		Description      string `json:"description"`
		DescriptionPlain string `json:"descriptionPlain"`
		AdditionalPlain  string `json:"additionalPlain"`
		Lists            []struct {
			Text    string `json:"text"`
			Content string `json:"content"`
		} `json:"lists"`
		SalaryRange *struct {
			Min      float64 `json:"min"`
			Max      float64 `json:"max"`
			Currency string  `json:"currency"`
			Interval string  `json:"interval"`
		} `json:"salaryRange"`
		CreatedAt  int64 `json:"createdAt"`
		Categories struct {
			Location     string   `json:"location"`
			AllLocations []string `json:"allLocations"`
			Team         string   `json:"team"`
			Commitment   string   `json:"commitment"`
		} `json:"categories"`
	}]()
	if err != nil {
		return nil, fmt.Errorf("decode lever payload: %w", err)
	}

	out := make([]NormalizedVacancy, 0, len(items))
	for _, item := range items {
		var tags []string
		if item.Categories.Team != "" {
			tags = append(tags, item.Categories.Team)
		}

		loc := strings.TrimSpace(item.Categories.Location)
		if loc == "" && len(item.Categories.AllLocations) > 0 {
			loc = strings.Join(item.Categories.AllLocations, "; ")
		}

		var descParts []string
		if d := strings.TrimSpace(cmp.Or(item.Description, item.DescriptionPlain)); d != "" {
			descParts = append(descParts, d)
		}
		var reqs []string
		for _, list := range item.Lists {
			heading := strings.TrimSpace(list.Text)
			content := strings.TrimSpace(list.Content)
			if content == "" {
				continue
			}
			section := content
			if heading != "" {
				section = "<h3>" + heading + "</h3>\n" + content
			}
			descParts = append(descParts, section)
			if heading != "" && reqHeadingRe.MatchString(heading) {
				reqs = append(reqs, ExtractRequirements(section)...)
			}
		}
		if extra := strings.TrimSpace(item.AdditionalPlain); extra != "" {
			descParts = append(descParts, extra)
		}
		desc := strings.Join(descParts, "\n\n")

		var salMin, salMax *int64
		var salCur, salPer *string
		if item.SalaryRange != nil && (item.SalaryRange.Min > 0 || item.SalaryRange.Max > 0) {
			if item.SalaryRange.Min > 0 {
				v := int64(item.SalaryRange.Min + 0.5)
				salMin = &v
			}
			if item.SalaryRange.Max > 0 {
				v := int64(item.SalaryRange.Max + 0.5)
				salMax = &v
			}
			if cur := strings.ToUpper(strings.TrimSpace(item.SalaryRange.Currency)); cur != "" {
				salCur = &cur
			}
			if iv := strings.TrimSpace(item.SalaryRange.Interval); iv != "" {
				salPer = &iv
			}
		}

		rawURL := item.HostedURL
		postedAt := normalizeEpochMillisDate(item.CreatedAt)
		if norm, ok := NormalizeVacancy(NormalizedVacancy{
			Title:          item.Text,
			Company:        cmp.Or(source.CompanyName, source.BoardSlug),
			Location:       loc,
			WorkplaceType:  item.WorkplaceType,
			EmploymentType: item.Categories.Commitment,
			Category:       source.DefaultCategory,
			Tags:           tags,
			Description:    &desc,
			Requirements:   DedupeStrings(reqs, 10),
			PostedAt:       postedAt,
			SourceProvider: models.ScraperProviderLever,
			ExternalID:     item.ID,
			RawURL:         &rawURL,
			SalaryMin:      salMin,
			SalaryMax:      salMax,
			SalaryCurrency: salCur,
			SalaryPeriod:   salPer,
		}); ok {
			out = append(out, norm)
		}
	}
	return out, nil
}

func fetchAshby(ctx context.Context, timeout time.Duration, source models.VacancySource, slug string) ([]NormalizedVacancy, error) {
	endpoint := fmt.Sprintf("https://api.ashbyhq.com/posting-api/job-board/%s?includeCompensation=true", slug)
	res, err := httpclient.Timeout(timeout).AcceptJSON().Get(ctx, endpoint)
	if err != nil {
		return nil, err
	}
	if res.Status >= http.StatusBadRequest {
		return nil, fmt.Errorf("ashby HTTP %d", res.Status)
	}

	decoded, err := res.JSON[struct {
		Jobs []struct {
			ID                 string `json:"id"`
			Title              string `json:"title"`
			Location           string `json:"location"`
			SecondaryLocations []struct {
				Location string `json:"location"`
			} `json:"secondaryLocations"`
			WorkplaceType    string `json:"workplaceType"`
			EmploymentType   string `json:"employmentType"`
			DescriptionHTML  string `json:"descriptionHtml"`
			DescriptionPlain string `json:"descriptionPlain"`
			JobURL           string `json:"jobUrl"`
			Department       string `json:"department"`
			Team             string `json:"team"`
			PublishedAt      string `json:"publishedAt"`
			Compensation     *struct {
				CompensationTierSummary             string `json:"compensationTierSummary"`
				ScrapeableCompensationSalarySummary string `json:"scrapeableCompensationSalarySummary"`
			} `json:"compensation"`
		} `json:"jobs"`
	}]()
	if err != nil {
		return nil, fmt.Errorf("decode ashby payload: %w", err)
	}

	out := make([]NormalizedVacancy, 0, len(decoded.Jobs))
	for _, item := range decoded.Jobs {
		var tags []string
		if dept := cmp.Or(strings.TrimSpace(item.Department), strings.TrimSpace(item.Team)); dept != "" {
			tags = append(tags, dept)
		}
		loc := strings.TrimSpace(item.Location)
		if loc == "" && len(item.SecondaryLocations) > 0 {
			loc = strings.TrimSpace(item.SecondaryLocations[0].Location)
		}
		salary := ""
		if item.Compensation != nil {
			salary = cmp.Or(
				strings.TrimSpace(item.Compensation.ScrapeableCompensationSalarySummary),
				strings.TrimSpace(item.Compensation.CompensationTierSummary),
			)
		}
		// Prefer HTML when present so heading and bullet boundaries survive into requirement extraction.
		desc := cmp.Or(strings.TrimSpace(item.DescriptionHTML), strings.TrimSpace(item.DescriptionPlain))
		rawURL := item.JobURL
		postedAt := normalizeDatePrefix(item.PublishedAt)
		if norm, ok := NormalizeVacancy(NormalizedVacancy{
			Title:          item.Title,
			Company:        cmp.Or(source.CompanyName, source.BoardSlug),
			Location:       loc,
			WorkplaceType:  item.WorkplaceType,
			EmploymentType: item.EmploymentType,
			Salary:         salary,
			Category:       source.DefaultCategory,
			Tags:           tags,
			Description:    &desc,
			PostedAt:       postedAt,
			SourceProvider: models.ScraperProviderAshby,
			ExternalID:     item.ID,
			RawURL:         &rawURL,
		}); ok {
			out = append(out, norm)
		}
	}
	return out, nil
}

func joinLocationParts(city, country string) string {
	c := strings.TrimSpace(city)
	co := strings.TrimSpace(country)
	if c != "" && co != "" {
		return c + ", " + co
	}
	if c != "" {
		return c
	}
	return co
}

func normalizeDatePrefix(raw string) *string {
	trimmed := strings.TrimSpace(raw)
	if len(trimmed) < 10 {
		return nil
	}
	prefix := trimmed[:10]
	if _, err := time.Parse("2006-01-02", prefix); err != nil {
		return nil
	}
	return &prefix
}

func normalizeEpochMillisDate(ms int64) *string {
	if ms <= 0 {
		return nil
	}
	formatted := time.UnixMilli(ms).UTC().Format("2006-01-02")
	return &formatted
}
