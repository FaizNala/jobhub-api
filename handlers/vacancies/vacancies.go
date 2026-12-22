package vacancies

import (
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"

	"app/actions"
	"app/handlers/system"
	"app/models"
)

var _ = system.ErrorResponse{}

type ListFilters struct {
	Category      string `json:"category"`
	Search        string `json:"search"`
	Country       string `json:"country"`
	WorkplaceType string `json:"workplace_type"`
	IncludeRemote *bool  `json:"include_remote"`
	CVDocumentID  int64  `json:"cv_document_id"`
	Limit         int    `json:"limit"`
	Offset        int    `json:"offset"`
}

type DailyDeckFilters struct {
	Limit          int   `json:"limit"`
	CVDocumentID   int64 `json:"cv_document_id"`
	IncludeTracked bool  `json:"include_tracked"`
}

type InterviewStageInput struct {
	StageNumber  int     `json:"stage_number"`
	Title        string  `json:"title"`
	Description  string  `json:"description"`
	Duration     *string `json:"duration"`
	ColorVariant string  `json:"color_variant"`
}

type VacancyInput struct {
	Title           string                `json:"title"`
	Company         string                `json:"company"`
	CompanyInitial  string                `json:"company_initial"`
	Location        string                `json:"location"`
	WorkplaceType   string                `json:"workplace_type"`
	EmploymentType  string                `json:"employment_type"`
	Salary          string                `json:"salary"`
	Category        string                `json:"category"`
	Tags            []string              `json:"tags"`
	CardVariant     string                `json:"card_variant"`
	BrandColor      *string               `json:"brand_color"`
	IsFeatured      bool                  `json:"is_featured"`
	InterviewStages []InterviewStageInput `json:"interview_stages"`
	Description     *string               `json:"description"`
	Requirements    []string              `json:"requirements"`
	PostedAt        *string               `json:"posted_at"`
}

func (f *VacancyInput) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Title, rule.Required, rule.Max(255)),
		rule.Field(&f.Company, rule.Required, rule.Max(255)),
		rule.Field(&f.Location, rule.Required, rule.Max(255)),
		rule.Field(&f.WorkplaceType, rule.Required, rule.In(models.WorkplaceRemote, models.WorkplaceHybrid, models.WorkplaceOnSite)),
		rule.Field(&f.EmploymentType, rule.Required, rule.In(models.EmploymentFullTime, models.EmploymentContract, models.EmploymentPartTime, models.EmploymentInternship)),
		rule.Field(&f.Salary, rule.Required, rule.Max(120)),
		rule.Field(&f.Category, rule.Required, rule.Max(60)),
		rule.Field(&f.CardVariant, rule.Max(60)),
		rule.Field(&f.Description, rule.Max(10000)),
	)
}

type UpdateVacancyInput struct {
	Title           validation.Sometimes[string]                `json:"title"`
	Company         validation.Sometimes[string]                `json:"company"`
	CompanyInitial  validation.Sometimes[string]                `json:"company_initial"`
	Location        validation.Sometimes[string]                `json:"location"`
	WorkplaceType   validation.Sometimes[string]                `json:"workplace_type"`
	EmploymentType  validation.Sometimes[string]                `json:"employment_type"`
	Salary          validation.Sometimes[string]                `json:"salary"`
	Category        validation.Sometimes[string]                `json:"category"`
	Tags            validation.Sometimes[[]string]              `json:"tags"`
	CardVariant     validation.Sometimes[string]                `json:"card_variant"`
	BrandColor      validation.Sometimes[*string]               `json:"brand_color"`
	IsFeatured      validation.Sometimes[bool]                  `json:"is_featured"`
	InterviewStages validation.Sometimes[[]InterviewStageInput] `json:"interview_stages"`
	Description     validation.Sometimes[*string]               `json:"description"`
	Requirements    validation.Sometimes[[]string]              `json:"requirements"`
	PostedAt        validation.Sometimes[*string]               `json:"posted_at"`
}

func (f *UpdateVacancyInput) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Title, rule.Required, rule.Max(255)),
		rule.Field(&f.Company, rule.Required, rule.Max(255)),
		rule.Field(&f.Location, rule.Required, rule.Max(255)),
		rule.Field(&f.WorkplaceType, rule.In(models.WorkplaceRemote, models.WorkplaceHybrid, models.WorkplaceOnSite)),
		rule.Field(&f.EmploymentType, rule.In(models.EmploymentFullTime, models.EmploymentContract, models.EmploymentPartTime, models.EmploymentInternship)),
		rule.Field(&f.Salary, rule.Max(120)),
		rule.Field(&f.Category, rule.Max(60)),
		rule.Field(&f.Description, rule.Max(10000)),
	)
}

type VacanciesResponse struct {
	Data []models.Vacancy `json:"data"`
}

type VacancyResponse struct {
	Data models.Vacancy `json:"data"`
}

type DailyDeckResponse struct {
	Data actions.DailyDeckResult `json:"data"`
}
