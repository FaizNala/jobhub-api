package models

import (
	"time"

	"go.laravel.com/db"
)

const (
	WorkplaceRemote = "Remote"
	WorkplaceHybrid = "Hybrid"
	WorkplaceOnSite = "On-Site"

	EmploymentFullTime   = "Full-time"
	EmploymentContract   = "Contract"
	EmploymentPartTime   = "Part-time"
	EmploymentInternship = "Internship"
)

type InterviewStage struct {
	StageNumber  int     `json:"stage_number"`
	Title        string  `json:"title"`
	Description  string  `json:"description"`
	Duration     *string `json:"duration,omitempty"`
	ColorVariant string  `json:"color_variant"`
}

type Vacancy struct {
	ID                int64                     `json:"id"`
	Title             string                    `json:"title"`
	Company           string                    `json:"company"`
	CompanyInitial    string                    `json:"company_initial" db:",default"`
	Location          string                    `json:"location"`
	WorkplaceType     string                    `json:"workplace_type"`
	EmploymentType    string                    `json:"employment_type"`
	Salary            string                    `json:"salary"`
	Category          string                    `json:"category"`
	Tags              db.JSON[[]string]         `json:"tags"`
	CardVariant       string                    `json:"card_variant" db:",default"`
	BrandColor        *string                   `json:"brand_color"`
	IsFeatured        bool                      `json:"is_featured" db:",default"`
	InterviewStages   db.JSON[[]InterviewStage] `json:"interview_stages"`
	Description       *string                   `json:"description"`
	Requirements      db.JSON[[]string]         `json:"requirements"`
	PostedAt          *string                   `json:"posted_at"`
	SourceProvider    string                    `json:"source_provider" db:",default"`
	ExternalID        *string                   `json:"external_id"`
	RawURL            *string                   `json:"raw_url"`
	CountryCode       *string                   `json:"country_code,omitempty"`
	SalaryMin         *int64                    `json:"salary_min,omitempty"`
	SalaryMax         *int64                    `json:"salary_max,omitempty"`
	SalaryCurrency    *string                   `json:"salary_currency,omitempty"`
	SalaryPeriod      *string                   `json:"salary_period,omitempty"`
	ApplyEmail        *string                   `json:"apply_email,omitempty"`
	DedupeHash        *string                   `json:"-"`
	LastSeenAt        *time.Time                `json:"last_seen_at,omitempty"`
	HydrationAttempts int                       `json:"-" db:",default"`
	HydrationNextAt   *time.Time                `json:"-"`
	IsActive          bool                      `json:"is_active" db:",default"`
	CreatedAt         time.Time                 `json:"created_at"`
	UpdatedAt         time.Time                 `json:"updated_at"`
}

func (Vacancy) TableName() string {
	return "vacancies"
}
