package models

import "time"

const (
	ScraperProviderGreenhouse      = "greenhouse"
	ScraperProviderLever           = "lever"
	ScraperProviderAshby           = "ashby"
	ScraperProviderWorkable        = "workable"
	ScraperProviderSmartRecruiters = "smartrecruiters"
	ScraperProviderRemotive        = "remotive"
	ScraperProviderHimalayas       = "himalayas"
	ScraperProviderGoogleJobs      = "google_jobs"
)

type VacancySource struct {
	ID              int64      `json:"id"`
	Provider        string     `json:"provider"`
	BoardSlug       string     `json:"board_slug"`
	CompanyName     string     `json:"company_name"`
	DefaultCategory string     `json:"default_category" db:",default"`
	IsActive        bool       `json:"is_active" db:",default"`
	LastSyncedAt    *time.Time `json:"last_synced_at"`
	LastError       *string    `json:"last_error"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
}

func (VacancySource) TableName() string {
	return "vacancy_sources"
}
