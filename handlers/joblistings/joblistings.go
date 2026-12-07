package joblistings

import (
	"go.laravel.com/db"
	"go.laravel.com/model"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/handlers/system"
	"app/models"
)

var (
	_ = system.ErrorResponse{}
	_ = system.ValidationErrorResponse{}
)

type ListFilters struct {
	Status string `json:"status"`
	Search string `json:"search"`
	Page   int    `json:"page"`
}

type PaginationLink struct {
	URL    *string `json:"url"`
	Label  string  `json:"label"`
	Page   *int    `json:"page"`
	Active bool    `json:"active"`
}

type PaginatedJobListings struct {
	CurrentPage  int                 `json:"current_page" example:"1"`
	Data         []models.JobListing `json:"data"`
	FirstPageURL string              `json:"first_page_url"`
	From         *int                `json:"from"`
	LastPage     int                 `json:"last_page" example:"1"`
	LastPageURL  string              `json:"last_page_url"`
	Links        []PaginationLink    `json:"links"`
	NextPageURL  *string             `json:"next_page_url"`
	Path         string              `json:"path"`
	PerPage      int                 `json:"per_page" example:"15"`
	PrevPageURL  *string             `json:"prev_page_url"`
	To           *int                `json:"to"`
	Total        int                 `json:"total" example:"1"`
}

type StoreJobListing struct {
	Title          string  `json:"title" example:"Senior Go Backend Engineer"`
	Company        string  `json:"company" example:"JobHub"`
	Location       string  `json:"location" example:"Jakarta, Indonesia"`
	EmploymentType string  `json:"employment_type" example:"full_time" enums:"full_time,part_time,contract,internship"`
	Status         string  `json:"status" example:"open" enums:"open,closed"`
	Description    *string `json:"description" example:"Build and scale JobHub APIs."`
	SalaryMin      *int    `json:"salary_min" example:"15000000"`
	SalaryMax      *int    `json:"salary_max" example:"25000000"`
	IsRemote       bool    `json:"is_remote" example:"true"`
}

func (f *StoreJobListing) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Title, rule.Required, rule.Max(255)),
		rule.Field(&f.Company, rule.Required, rule.Max(255)),
		rule.Field(&f.Location, rule.Required, rule.Max(255)),
		rule.Field(&f.EmploymentType, rule.In("full_time", "part_time", "contract", "internship")),
		rule.Field(&f.Status, rule.In("open", "closed")),
		rule.Field(&f.Description, rule.Max(10000)),
		rule.Field(&f.SalaryMin, rule.Min(0)),
		rule.Field(&f.SalaryMax, rule.Min(0)),
	)
}

type UpdateJobListing struct {
	Title          validation.Sometimes[string]  `json:"title" swaggertype:"string" example:"Staff Go Engineer"`
	Company        validation.Sometimes[string]  `json:"company" swaggertype:"string" example:"JobHub"`
	Location       validation.Sometimes[string]  `json:"location" swaggertype:"string" example:"Remote"`
	EmploymentType validation.Sometimes[string]  `json:"employment_type" swaggertype:"string" enums:"full_time,part_time,contract,internship"`
	Status         validation.Sometimes[string]  `json:"status" swaggertype:"string" enums:"open,closed"`
	Description    validation.Sometimes[*string] `json:"description" swaggertype:"string"`
	SalaryMin      validation.Sometimes[*int]    `json:"salary_min" swaggertype:"integer"`
	SalaryMax      validation.Sometimes[*int]    `json:"salary_max" swaggertype:"integer"`
	IsRemote       validation.Sometimes[bool]    `json:"is_remote" swaggertype:"boolean"`
}

func (f *UpdateJobListing) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Title, rule.Required, rule.Max(255)),
		rule.Field(&f.Company, rule.Required, rule.Max(255)),
		rule.Field(&f.Location, rule.Required, rule.Max(255)),
		rule.Field(&f.EmploymentType, rule.Required, rule.In("full_time", "part_time", "contract", "internship")),
		rule.Field(&f.Status, rule.Required, rule.In("open", "closed")),
		rule.Field(&f.Description, rule.Max(10000)),
		rule.Field(&f.SalaryMin, rule.Min(0)),
		rule.Field(&f.SalaryMax, rule.Min(0)),
	)
}

// Index lists paginated job listings with optional status and search filters.
//
//	@Summary		List job listings
//	@Description	Returns a paginated list of job listings ordered newest first.
//	@Tags			Job Listings
//	@Produce		json
//	@Param			status	query		string	false	"Filter by status"	Enums(open, closed)
//	@Param			search	query		string	false	"Search by title or company"
//	@Param			page	query		int		false	"Page number"	default(1)
//	@Success		200		{object}	PaginatedJobListings
//	@Router			/v1/job-listings [get]
func Index(r *web.Request) *web.Response {
	filters, err := r.Query[ListFilters]()
	if err != nil {
		return web.Fail(err)
	}

	query := model.Query[models.JobListing]()
	if filters.Status != "" {
		query = query.WhereEq("status", filters.Status)
	}
	if filters.Search != "" {
		pattern := "%" + filters.Search + "%"
		query = query.WhereGroup(func(q *model.Builder[models.JobListing]) *model.Builder[models.JobListing] {
			return q.WhereLike("title", pattern, false).OrWhereLike("company", pattern, false)
		})
	}

	listings, err := query.OrderByDesc("id").Paginate(r, r.Page(15))
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(listings)
}

// Store validates and creates a new job listing.
//
// @Summary		Create a job listing
// @Description	Creates a new job listing and returns the persisted record.
// @Tags			Job Listings
// @Security		BearerAuth
// @Accept			json
// @Produce		json
// @Param			payload	body		StoreJobListing	true	"Job listing payload"
// @Success		201		{object}	models.JobListing
// @Failure		401		{object}	system.ErrorResponse
// @Failure		422		{object}	system.ValidationErrorResponse
// @Router			/v1/job-listings [post]
func Store(r *web.Request) *web.Response {
	form, err := r.Validate[StoreJobListing]()
	if err != nil {
		return web.Fail(err)
	}
	if err := validateSalaryRange(form.SalaryMin, form.SalaryMax); err != nil {
		return web.Fail(err)
	}

	employmentType := form.EmploymentType
	if employmentType == "" {
		employmentType = "full_time"
	}
	status := form.Status
	if status == "" {
		status = "open"
	}

	listing := models.JobListing{
		Title:          form.Title,
		Company:        form.Company,
		Location:       form.Location,
		EmploymentType: employmentType,
		Status:         status,
		Description:    form.Description,
		SalaryMin:      form.SalaryMin,
		SalaryMax:      form.SalaryMax,
		IsRemote:       form.IsRemote,
	}
	if err := model.Create(r, &listing); err != nil {
		return web.Fail(err)
	}

	return web.Created(listing)
}

// Show retrieves a single job listing by ID.
//
//	@Summary		Show a job listing
//	@Description	Returns a single job listing by its ID.
//	@Tags			Job Listings
//	@Produce		json
//	@Param			job_listing	path		int	true	"Job listing ID"
//	@Success		200			{object}	models.JobListing
//	@Failure		404			{object}	system.ErrorResponse
//	@Router			/v1/job-listings/{job_listing} [get]
func Show(r *web.Request) *web.Response {
	listing, err := model.FromRoute[models.JobListing](r, "job_listing")
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(listing)
}

// Update partially updates an existing job listing.
//
// @Summary		Update a job listing
// @Description	Updates only the fields supplied in the JSON body.
// @Tags			Job Listings
// @Security		BearerAuth
// @Accept			json
// @Produce		json
// @Param			job_listing	path		int					true	"Job listing ID"
// @Param			payload		body		UpdateJobListing	true	"Fields to update"
// @Success		200			{object}	models.JobListing
// @Failure		401			{object}	system.ErrorResponse
// @Failure		404			{object}	system.ErrorResponse
// @Failure		422			{object}	system.ValidationErrorResponse
// @Router			/v1/job-listings/{job_listing} [patch]
func Update(r *web.Request) *web.Response {
	listing, err := model.FromRoute[models.JobListing](r, "job_listing")
	if err != nil {
		return web.Fail(err)
	}

	form, err := r.Validate[UpdateJobListing]()
	if err != nil {
		return web.Fail(err)
	}

	effectiveMin := listing.SalaryMin
	if v, ok := form.SalaryMin.Get(); ok {
		effectiveMin = v
	}
	effectiveMax := listing.SalaryMax
	if v, ok := form.SalaryMax.Get(); ok {
		effectiveMax = v
	}
	if err := validateSalaryRange(effectiveMin, effectiveMax); err != nil {
		return web.Fail(err)
	}

	if err := model.Update(r, &listing, db.Values{
		"title":           form.Title,
		"company":         form.Company,
		"location":        form.Location,
		"employment_type": form.EmploymentType,
		"status":          form.Status,
		"description":     form.Description,
		"salary_min":      form.SalaryMin,
		"salary_max":      form.SalaryMax,
		"is_remote":       form.IsRemote,
	}); err != nil {
		return web.Fail(err)
	}

	return web.JSON(listing)
}

// Destroy deletes a job listing by ID.
//
// @Summary		Delete a job listing
// @Description	Deletes an existing job listing by its ID.
// @Tags			Job Listings
// @Security		BearerAuth
// @Param			job_listing	path	int	true	"Job listing ID"
// @Success		204
// @Failure		401	{object}	system.ErrorResponse
// @Failure		404	{object}	system.ErrorResponse
// @Router			/v1/job-listings/{job_listing} [delete]
func Destroy(r *web.Request) *web.Response {
	listing, err := model.FromRoute[models.JobListing](r, "job_listing")
	if err != nil {
		return web.Fail(err)
	}

	if err := model.Delete(r, &listing); err != nil {
		return web.Fail(err)
	}

	return web.NoContent()
}

func validateSalaryRange(minSalary, maxSalary *int) error {
	if minSalary != nil && maxSalary != nil && *maxSalary < *minSalary {
		var invalid validation.Errors
		invalid.Add("salary_max", "The salary_max field must be greater than or equal to salary_min.")
		return &web.InputError{Fields: invalid}
	}

	return nil
}
