package cv

import (
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/actions"
	"app/handlers/system"
	"app/models"
)

var (
	_ = system.ErrorResponse{}
	_ = system.ValidationErrorResponse{}
)

type UpdateProfileInput struct {
	FullName       validation.Sometimes[string]                     `json:"full_name"`
	Headline       validation.Sometimes[string]                     `json:"headline"`
	Summary        validation.Sometimes[string]                     `json:"summary"`
	Location       validation.Sometimes[string]                     `json:"location"`
	Contact        validation.Sometimes[models.ContactInfo]         `json:"contact"`
	Preferences    validation.Sometimes[models.JobPreferences]      `json:"preferences"`
	Skills         validation.Sometimes[[]string]                   `json:"skills"`
	HardSkills     validation.Sometimes[[]string]                   `json:"hard_skills"`
	SoftSkills     validation.Sometimes[[]string]                   `json:"soft_skills"`
	Experiences    validation.Sometimes[[]models.WorkExperience]    `json:"experiences"`
	Projects       validation.Sometimes[[]models.ProjectItem]       `json:"projects"`
	Organizations  validation.Sometimes[[]models.OrganizationItem]  `json:"organizations"`
	Education      validation.Sometimes[[]models.EducationItem]     `json:"education"`
	Certifications validation.Sometimes[[]models.CertificationItem] `json:"certifications"`
}

func (f *UpdateProfileInput) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.FullName, rule.Max(255)),
		rule.Field(&f.Headline, rule.Max(255)),
		rule.Field(&f.Summary, rule.Max(5000)),
		rule.Field(&f.Location, rule.Max(255)),
	)
}

type ProfileResponse struct {
	Data models.CandidateProfile `json:"data"`
}

// ShowProfile retrieves the authenticated user's candidate CV profile.
//
//	@Summary	Get candidate CV profile
//	@Tags		CV Studio
//	@Security	BearerAuth
//	@Produce	json
//	@Success	200	{object}	ProfileResponse
//	@Failure	401	{object}	system.ErrorResponse
//	@Router		/v1/cv/profile [get]
func ShowProfile(r *web.Request) *web.Response {
	user := models.CurrentUser(r)
	profile, err := actions.GetOrBuildCandidateProfile(r, user)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"data": profile})
}

// UpdateProfile saves partial or complete updates to the authenticated user's candidate CV profile.
//
//	@Summary	Update candidate CV profile
//	@Tags		CV Studio
//	@Security	BearerAuth
//	@Accept		json
//	@Produce	json
//	@Param		payload	body		UpdateProfileInput	true	"Candidate profile fields"
//	@Success	200		{object}	ProfileResponse
//	@Failure	401		{object}	system.ErrorResponse
//	@Failure	422		{object}	system.ValidationErrorResponse
//	@Router		/v1/cv/profile [put]
func UpdateProfile(r *web.Request) *web.Response {
	user := models.CurrentUser(r)
	form, err := r.Validate[UpdateProfileInput]()
	if err != nil {
		return web.Fail(err)
	}

	profile, err := actions.SaveCandidateProfile(r, user, func(p *models.CandidateProfile) {
		setTrimmedString(&p.FullName, form.FullName)
		setTrimmedString(&p.Headline, form.Headline)
		setTrimmedString(&p.Summary, form.Summary)
		setTrimmedString(&p.Location, form.Location)
		setJSONPtr(&p.Contact, form.Contact)
		setJSONPtr(&p.Preferences, form.Preferences)
		setJSONSlice(&p.Skills, form.Skills)
		setJSONSlice(&p.HardSkills, form.HardSkills)
		setJSONSlice(&p.SoftSkills, form.SoftSkills)
		setJSONSlice(&p.Experiences, form.Experiences)
		setJSONSlice(&p.Projects, form.Projects)
		setJSONSlice(&p.Organizations, form.Organizations)
		setJSONSlice(&p.Education, form.Education)
		setJSONSlice(&p.Certifications, form.Certifications)
	})
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"data": profile})
}

func setTrimmedString(dst *string, field validation.Sometimes[string]) {
	if v, ok := field.Get(); ok {
		*dst = strings.TrimSpace(v)
	}
}

func setJSONPtr[T any](dst **db.JSON[T], field validation.Sometimes[T]) {
	if v, ok := field.Get(); ok {
		wrapped := db.NewJSON(v)
		*dst = &wrapped
	}
}

func setJSONSlice[T any](dst *db.JSON[[]T], field validation.Sometimes[[]T]) {
	if v, ok := field.Get(); ok {
		if v == nil {
			v = []T{}
		}
		*dst = db.NewJSON(v)
	}
}
