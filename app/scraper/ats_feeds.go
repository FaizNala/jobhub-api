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

	var payload struct {
		Jobs []struct {
			ID          int64  `json:"id"`
			Title       string `json:"title"`
			AbsoluteURL string `json:"absolute_url"`
			Content     string `json:"content"`
			UpdatedAt   string `json:"updated_at"`
			Location    struct {
				Name string `json:"name"`
			} `json:"location"`
			Departments []struct {
				Name string `json:"name"`
			} `json:"departments"`
		} `json:"jobs"`
	}
	decoded, err := res.JSON[struct {
		Jobs []struct {
			ID          int64  `json:"id"`
			Title       string `json:"title"`
			AbsoluteURL string `json:"absolute_url"`
			Content     string `json:"content"`
			UpdatedAt   string `json:"updated_at"`
			Location    struct {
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
	payload = decoded

	out := make([]NormalizedVacancy, 0, len(payload.Jobs))
	for _, item := range payload.Jobs {
		var tags []string
		for _, dept := range item.Departments {
			if dept.Name != "" {
				tags = append(tags, dept.Name)
			}
		}
		rawURL := item.AbsoluteURL
		desc := item.Content
		postedAt := normalizeDatePrefix(item.UpdatedAt)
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
		DescriptionPlain string `json:"descriptionPlain"`
		CreatedAt        int64  `json:"createdAt"`
		Categories       struct {
			Location   string `json:"location"`
			Team       string `json:"team"`
			Commitment string `json:"commitment"`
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
		rawURL := item.HostedURL
		desc := item.DescriptionPlain
		postedAt := normalizeEpochMillisDate(item.CreatedAt)
		if norm, ok := NormalizeVacancy(NormalizedVacancy{
			Title:          item.Text,
			Company:        cmp.Or(source.CompanyName, source.BoardSlug),
			Location:       item.Categories.Location,
			WorkplaceType:  item.WorkplaceType,
			EmploymentType: item.Categories.Commitment,
			Category:       source.DefaultCategory,
			Tags:           tags,
			Description:    &desc,
			PostedAt:       postedAt,
			SourceProvider: models.ScraperProviderLever,
			ExternalID:     item.ID,
			RawURL:         &rawURL,
		}); ok {
			out = append(out, norm)
		}
	}
	return out, nil
}

func fetchAshby(ctx context.Context, timeout time.Duration, source models.VacancySource, slug string) ([]NormalizedVacancy, error) {
	endpoint := fmt.Sprintf("https://api.ashbyhq.com/posting-api/job-board/%s", slug)
	res, err := httpclient.Timeout(timeout).AcceptJSON().Get(ctx, endpoint)
	if err != nil {
		return nil, err
	}
	if res.Status >= http.StatusBadRequest {
		return nil, fmt.Errorf("ashby HTTP %d", res.Status)
	}

	decoded, err := res.JSON[struct {
		Jobs []struct {
			ID               string `json:"id"`
			Title            string `json:"title"`
			Location         string `json:"location"`
			WorkplaceType    string `json:"workplaceType"`
			EmploymentType   string `json:"employmentType"`
			DescriptionPlain string `json:"descriptionPlain"`
			JobURL           string `json:"jobUrl"`
			Department       string `json:"department"`
			PublishedAt      string `json:"publishedAt"`
		} `json:"jobs"`
	}]()
	if err != nil {
		return nil, fmt.Errorf("decode ashby payload: %w", err)
	}

	out := make([]NormalizedVacancy, 0, len(decoded.Jobs))
	for _, item := range decoded.Jobs {
		var tags []string
		if item.Department != "" {
			tags = append(tags, item.Department)
		}
		rawURL := item.JobURL
		desc := item.DescriptionPlain
		postedAt := normalizeDatePrefix(item.PublishedAt)
		if norm, ok := NormalizeVacancy(NormalizedVacancy{
			Title:          item.Title,
			Company:        cmp.Or(source.CompanyName, source.BoardSlug),
			Location:       item.Location,
			WorkplaceType:  item.WorkplaceType,
			EmploymentType: item.EmploymentType,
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
