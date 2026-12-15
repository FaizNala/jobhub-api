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
	"app/services"
)

// FetchGoogleJobsTarget queries SerpApi's Google Jobs engine for a demand target across Indonesian and global job portals.
func FetchGoogleJobsTarget(ctx context.Context, cfg services.ScraperConfig, target models.ScrapeTarget) ([]NormalizedVacancy, error) {
	apiKey := strings.TrimSpace(cfg.SerpAPIKey)
	if apiKey == "" {
		return nil, nil
	}

	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = 15 * time.Second
	}

	params := url.Values{}
	params.Set("engine", "google_jobs")
	params.Set("q", cmp.Or(strings.TrimSpace(target.Query), "jobs"))
	if loc := strings.TrimSpace(target.Location); loc != "" && !strings.EqualFold(loc, "Worldwide") {
		params.Set("location", loc)
	}
	gl := "us"
	hl := "en"
	if target.CountryCode != nil && strings.EqualFold(*target.CountryCode, "ID") {
		gl = "id"
		hl = "id"
	}
	params.Set("gl", gl)
	params.Set("hl", hl)
	params.Set("api_key", apiKey)

	endpoint := "https://serpapi.com/search.json?" + params.Encode()
	res, err := httpclient.Timeout(timeout).AcceptJSON().Get(ctx, endpoint)
	if err != nil {
		return nil, err
	}
	if res.Status >= http.StatusBadRequest {
		return nil, fmt.Errorf("google_jobs HTTP %d", res.Status)
	}

	decoded, err := res.JSON[struct {
		JobsResults []struct {
			JobID              string `json:"job_id"`
			Title              string `json:"title"`
			CompanyName        string `json:"company_name"`
			Location           string `json:"location"`
			Description        string `json:"description"`
			DetectedExtensions struct {
				Salary       string `json:"salary"`
				ScheduleType string `json:"schedule_type"`
				WorkFromHome bool   `json:"work_from_home"`
				PostedAt     string `json:"posted_at"`
			} `json:"detected_extensions"`
			JobHighlights []struct {
				Title string   `json:"title"`
				Items []string `json:"items"`
			} `json:"job_highlights"`
			ApplyOptions []struct {
				Title string `json:"title"`
				Link  string `json:"link"`
			} `json:"apply_options"`
		} `json:"jobs_results"`
	}]()
	if err != nil {
		return nil, fmt.Errorf("decode google_jobs payload: %w", err)
	}

	out := make([]NormalizedVacancy, 0, len(decoded.JobsResults))
	for _, item := range decoded.JobsResults {
		var applyURL *string
		if len(item.ApplyOptions) > 0 && strings.TrimSpace(item.ApplyOptions[0].Link) != "" {
			u := item.ApplyOptions[0].Link
			applyURL = &u
		}

		var reqs []string
		for _, hlBlock := range item.JobHighlights {
			if strings.Contains(strings.ToLower(hlBlock.Title), "qualif") ||
				strings.Contains(strings.ToLower(hlBlock.Title), "require") ||
				strings.Contains(strings.ToLower(hlBlock.Title), "kualifikasi") {
				reqs = append(reqs, hlBlock.Items...)
			}
		}

		workplaceHint := ""
		if item.DetectedExtensions.WorkFromHome {
			workplaceHint = models.WorkplaceRemote
		} else if target.WorkplaceType != nil {
			workplaceHint = *target.WorkplaceType
		}

		desc := item.Description
		var posted *string
		if p := strings.TrimSpace(item.DetectedExtensions.PostedAt); p != "" {
			posted = &p
		}

		fallbackCat := ""
		if target.Category != nil {
			fallbackCat = *target.Category
		}

		if norm, ok := NormalizeVacancy(NormalizedVacancy{
			Title:          item.Title,
			Company:        item.CompanyName,
			Location:       cmp.Or(strings.TrimSpace(item.Location), target.Location),
			WorkplaceType:  workplaceHint,
			EmploymentType: item.DetectedExtensions.ScheduleType,
			Salary:         item.DetectedExtensions.Salary,
			Category:       fallbackCat,
			Description:    &desc,
			Requirements:   reqs,
			PostedAt:       posted,
			SourceProvider: models.ScraperProviderGoogleJobs,
			ExternalID:     cmp.Or(item.JobID, item.Title+"|"+item.CompanyName),
			RawURL:         applyURL,
			CountryCode:    target.CountryCode,
		}); ok {
			out = append(out, norm)
		}
	}
	return out, nil
}
