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
)

// FetchRemotiveSearch fetches open global remote vacancies from Remotive's public API.
func FetchRemotiveSearch(ctx context.Context, timeout time.Duration, query string) ([]NormalizedVacancy, error) {
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	params := url.Values{}
	params.Set("limit", "40")
	if trimmed := strings.TrimSpace(query); trimmed != "" {
		params.Set("search", trimmed)
	}
	endpoint := "https://remotive.com/api/remote-jobs?" + params.Encode()

	res, err := httpclient.Timeout(timeout).AcceptJSON().Get(ctx, endpoint)
	if err != nil {
		return nil, err
	}
	if res.Status >= http.StatusBadRequest {
		return nil, fmt.Errorf("remotive HTTP %d", res.Status)
	}

	decoded, err := res.JSON[struct {
		Jobs []struct {
			ID                        int64    `json:"id"`
			URL                       string   `json:"url"`
			Title                     string   `json:"title"`
			CompanyName               string   `json:"company_name"`
			Category                  string   `json:"category"`
			Tags                      []string `json:"tags"`
			JobType                   string   `json:"job_type"`
			PublicationDate           string   `json:"publication_date"`
			CandidateRequiredLocation string   `json:"candidate_required_location"`
			Salary                    string   `json:"salary"`
			Description               string   `json:"description"`
		} `json:"jobs"`
	}]()
	if err != nil {
		return nil, fmt.Errorf("decode remotive payload: %w", err)
	}

	out := make([]NormalizedVacancy, 0, len(decoded.Jobs))
	for _, item := range decoded.Jobs {
		rawURL := item.URL
		desc := item.Description
		postedAt := normalizeDatePrefix(item.PublicationDate)
		if norm, ok := NormalizeVacancy(NormalizedVacancy{
			Title:          item.Title,
			Company:        item.CompanyName,
			Location:       cmp.Or(strings.TrimSpace(item.CandidateRequiredLocation), "Worldwide"),
			WorkplaceType:  models.WorkplaceRemote,
			EmploymentType: item.JobType,
			Salary:         item.Salary,
			Category:       item.Category,
			Tags:           item.Tags,
			Description:    &desc,
			PostedAt:       postedAt,
			SourceProvider: models.ScraperProviderRemotive,
			ExternalID:     strconv.FormatInt(item.ID, 10),
			RawURL:         &rawURL,
		}); ok {
			out = append(out, norm)
		}
	}
	return out, nil
}

func fetchHimalayas(ctx context.Context, timeout time.Duration) ([]NormalizedVacancy, error) {
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	endpoint := "https://himalayas.app/jobs/api?limit=40"
	res, err := httpclient.Timeout(timeout).AcceptJSON().Get(ctx, endpoint)
	if err != nil {
		return nil, err
	}
	if res.Status >= http.StatusBadRequest {
		return nil, fmt.Errorf("himalayas HTTP %d", res.Status)
	}

	decoded, err := res.JSON[struct {
		Jobs []struct {
			GUID                 string   `json:"guid"`
			Title                string   `json:"title"`
			Excerpt              string   `json:"excerpt"`
			Description          string   `json:"description"`
			CompanyName          string   `json:"companyName"`
			EmploymentType       string   `json:"employmentType"`
			MinSalary            *float64 `json:"minSalary"`
			MaxSalary            *float64 `json:"maxSalary"`
			SalaryPeriod         string   `json:"salaryPeriod"`
			Currency             string   `json:"currency"`
			LocationRestrictions []string `json:"locationRestrictions"`
			Categories           []string `json:"categories"`
			ParentCategories     []string `json:"parentCategories"`
			PubDate              int64    `json:"pubDate"`
			ApplicationLink      string   `json:"applicationLink"`
		} `json:"jobs"`
	}]()
	if err != nil {
		return nil, fmt.Errorf("decode himalayas payload: %w", err)
	}

	out := make([]NormalizedVacancy, 0, len(decoded.Jobs))
	for _, item := range decoded.Jobs {
		loc := "Worldwide"
		if len(item.LocationRestrictions) == 1 {
			loc = item.LocationRestrictions[0]
		} else if len(item.LocationRestrictions) > 1 {
			loc = strings.Join(item.LocationRestrictions, "; ")
		}

		fallbackCat := ""
		if len(item.ParentCategories) > 0 {
			fallbackCat = item.ParentCategories[0]
		} else if len(item.Categories) > 0 {
			fallbackCat = item.Categories[0]
		}

		var minPtr, maxPtr *int64
		if item.MinSalary != nil && *item.MinSalary > 0 {
			v := int64(*item.MinSalary)
			minPtr = &v
		}
		if item.MaxSalary != nil && *item.MaxSalary > 0 {
			v := int64(*item.MaxSalary)
			maxPtr = &v
		}
		var curPtr, perPtr *string
		if c := normalizeCurrencyCode(item.Currency); c != "" {
			curPtr = &c
		}
		if p := strings.TrimSpace(item.SalaryPeriod); p != "" {
			perPtr = &p
		}

		rawDesc := cmp.Or(item.Description, item.Excerpt)
		rawURL := item.ApplicationLink
		var postedAt *string
		if item.PubDate > 0 {
			formatted := time.Unix(item.PubDate, 0).UTC().Format("2006-01-02")
			postedAt = &formatted
		}

		if norm, ok := NormalizeVacancy(NormalizedVacancy{
			Title:          item.Title,
			Company:        item.CompanyName,
			Location:       loc,
			WorkplaceType:  models.WorkplaceRemote,
			EmploymentType: item.EmploymentType,
			Category:       fallbackCat,
			Tags:           item.Categories,
			Description:    &rawDesc,
			PostedAt:       postedAt,
			SourceProvider: models.ScraperProviderHimalayas,
			ExternalID:     cmp.Or(item.GUID, item.ApplicationLink),
			RawURL:         &rawURL,
			SalaryMin:      minPtr,
			SalaryMax:      maxPtr,
			SalaryCurrency: curPtr,
			SalaryPeriod:   perPtr,
		}); ok {
			out = append(out, norm)
		}
	}
	return out, nil
}
