package cv

import (
	"errors"
	"net/http"

	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/actions"
	"app/models"
)

type StoreDocumentInput struct {
	Title                  string                     `json:"title"`
	TargetRole             string                     `json:"target_role"`
	Seniority              *string                    `json:"seniority"`
	SalaryMinOverride      *int64                     `json:"salary_min_override"`
	WorkplaceTypesOverride []string                   `json:"workplace_types_override"`
	IncludeInMatching      *bool                      `json:"include_in_matching"`
	TemplateID             string                     `json:"template_id"`
	ContactOverride        *models.CVContactOverride  `json:"contact_override"`
	Headline               string                     `json:"headline"`
	Summary                string                     `json:"summary"`
	Skills                 []string                   `json:"skills"`
	HardSkills             []string                   `json:"hard_skills"`
	SoftSkills             []string                   `json:"soft_skills"`
	Experiences            []models.WorkExperience    `json:"experiences"`
	Projects               []models.ProjectItem       `json:"projects"`
	Organizations          []models.OrganizationItem  `json:"organizations"`
	Education              []models.EducationItem     `json:"education"`
	Certifications         []models.CertificationItem `json:"certifications"`
}

func (f *StoreDocumentInput) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Title, rule.Max(255)),
		rule.Field(&f.TargetRole, rule.Max(255)),
		rule.Field(&f.Headline, rule.Max(255)),
		rule.Field(&f.Summary, rule.Max(5000)),
		rule.Field(&f.TemplateID, rule.In(
			"",
			models.TemplateClassicATS,
			models.TemplateModernExecutive,
			models.TemplateCompactTechnical,
			models.TemplateEditorialClean,
		)),
	)
}

type UpdateDocumentInput struct {
	ExpectedVersion        validation.Sometimes[int]                        `json:"version"`
	Title                  validation.Sometimes[string]                     `json:"title"`
	TargetRole             validation.Sometimes[string]                     `json:"target_role"`
	Seniority              validation.Sometimes[*string]                    `json:"seniority"`
	SalaryMinOverride      validation.Sometimes[*int64]                     `json:"salary_min_override"`
	WorkplaceTypesOverride validation.Sometimes[[]string]                   `json:"workplace_types_override"`
	IncludeInMatching      validation.Sometimes[bool]                       `json:"include_in_matching"`
	TemplateID             validation.Sometimes[string]                     `json:"template_id"`
	ContactOverride        validation.Sometimes[*models.CVContactOverride]  `json:"contact_override"`
	Headline               validation.Sometimes[string]                     `json:"headline"`
	Summary                validation.Sometimes[string]                     `json:"summary"`
	Skills                 validation.Sometimes[[]string]                   `json:"skills"`
	HardSkills             validation.Sometimes[[]string]                   `json:"hard_skills"`
	SoftSkills             validation.Sometimes[[]string]                   `json:"soft_skills"`
	Experiences            validation.Sometimes[[]models.WorkExperience]    `json:"experiences"`
	Projects               validation.Sometimes[[]models.ProjectItem]       `json:"projects"`
	Organizations          validation.Sometimes[[]models.OrganizationItem]  `json:"organizations"`
	Education              validation.Sometimes[[]models.EducationItem]     `json:"education"`
	Certifications         validation.Sometimes[[]models.CertificationItem] `json:"certifications"`
}

func (f *UpdateDocumentInput) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Title, rule.Max(255)),
		rule.Field(&f.TargetRole, rule.Max(255)),
		rule.Field(&f.Headline, rule.Max(255)),
		rule.Field(&f.Summary, rule.Max(5000)),
		rule.Field(&f.TemplateID, rule.In(
			models.TemplateClassicATS,
			models.TemplateModernExecutive,
			models.TemplateCompactTechnical,
			models.TemplateEditorialClean,
		)),
	)
}

type CVDocumentListResponse struct {
	Data actions.CVDocumentListResult `json:"data"`
}

type CVDocumentResponse struct {
	Data models.CVDocument `json:"data"`
}

// IndexDocuments lists the authenticated user's active CV documents with entitlements and role coverage.
//
//	@Summary	List CV documents
//	@Tags		CV Studio
//	@Security	BearerAuth
//	@Produce	json
//	@Success	200	{object}	CVDocumentListResponse
//	@Failure	401	{object}	system.ErrorResponse
//	@Router		/v1/cv/documents [get]
func IndexDocuments(r *web.Request) *web.Response {
	user := models.CurrentUser(r)
	result, err := actions.ListCVDocuments(r, user)
	if err != nil {
		return web.Fail(err)
	}
	return web.JSON(map[string]any{"data": result})
}

// StoreDocument creates a new base Role CV within the user's plan quota.
//
//	@Summary	Create a base CV document
//	@Tags		CV Studio
//	@Security	BearerAuth
//	@Accept		json
//	@Produce	json
//	@Param		payload	body		StoreDocumentInput	true	"Base CV payload"
//	@Success	201		{object}	CVDocumentResponse
//	@Failure	401		{object}	system.ErrorResponse
//	@Failure	403		{object}	system.ErrorResponse
//	@Failure	422		{object}	system.ValidationErrorResponse
//	@Router		/v1/cv/documents [post]
func StoreDocument(r *web.Request) *web.Response {
	user := models.CurrentUser(r)
	form, err := r.Validate[StoreDocumentInput]()
	if err != nil {
		return web.Fail(err)
	}

	doc, err := actions.CreateBaseCVDocument(r, user, actions.CreateBaseCVInput{
		Title:                  form.Title,
		TargetRole:             form.TargetRole,
		Seniority:              form.Seniority,
		SalaryMinOverride:      form.SalaryMinOverride,
		WorkplaceTypesOverride: form.WorkplaceTypesOverride,
		IncludeInMatching:      form.IncludeInMatching,
		TemplateID:             form.TemplateID,
		ContactOverride:        form.ContactOverride,
		Headline:               form.Headline,
		Summary:                form.Summary,
		Skills:                 form.Skills,
		HardSkills:             form.HardSkills,
		SoftSkills:             form.SoftSkills,
		Experiences:            form.Experiences,
		Projects:               form.Projects,
		Organizations:          form.Organizations,
		Education:              form.Education,
		Certifications:         form.Certifications,
	})
	if err != nil {
		return mapCVDocumentError(err)
	}

	return web.JSON(map[string]any{"data": doc}).WithStatus(http.StatusCreated)
}

// ShowDocument retrieves a single active CV document owned by the authenticated user.
//
//	@Summary	Show a CV document
//	@Tags		CV Studio
//	@Security	BearerAuth
//	@Produce	json
//	@Param		document	path		int	true	"CV document ID"
//	@Success	200			{object}	CVDocumentResponse
//	@Failure	401			{object}	system.ErrorResponse
//	@Failure	404			{object}	system.ErrorResponse
//	@Router		/v1/cv/documents/{document} [get]
func ShowDocument(r *web.Request) *web.Response {
	docID, ok := parseRouteID(r, "document")
	if !ok {
		return web.Abort(http.StatusNotFound)
	}
	doc, err := actions.FindOwnedCVDocument(r, models.CurrentUser(r), docID)
	if err != nil {
		return web.Fail(err)
	}
	return web.JSON(map[string]any{"data": doc})
}

// UpdateDocument updates an owned CV document with optimistic locking and tailored entity-inheritance rules.
//
//	@Summary	Update a CV document
//	@Tags		CV Studio
//	@Security	BearerAuth
//	@Accept		json
//	@Produce	json
//	@Param		document	path		int					true	"CV document ID"
//	@Param		payload		body		UpdateDocumentInput	true	"Fields to update"
//	@Success	200			{object}	CVDocumentResponse
//	@Failure	401			{object}	system.ErrorResponse
//	@Failure	403			{object}	system.ErrorResponse
//	@Failure	404			{object}	system.ErrorResponse
//	@Failure	409			{object}	system.ErrorResponse
//	@Failure	422			{object}	system.ValidationErrorResponse
//	@Router		/v1/cv/documents/{document} [put]
func UpdateDocument(r *web.Request) *web.Response {
	docID, ok := parseRouteID(r, "document")
	if !ok {
		return web.Abort(http.StatusNotFound)
	}
	form, err := r.Validate[UpdateDocumentInput]()
	if err != nil {
		return web.Fail(err)
	}

	in := actions.UpdateCVDocumentInput{}
	if v, ok := form.ExpectedVersion.Get(); ok {
		in.ExpectedVersion = &v
	}
	if v, ok := form.Title.Get(); ok {
		in.Title = &v
	}
	if v, ok := form.TargetRole.Get(); ok {
		in.TargetRole = &v
	}
	if v, ok := form.Seniority.Get(); ok {
		if v == nil {
			in.ClearSeniority = true
		} else {
			in.Seniority = v
		}
	}
	if v, ok := form.SalaryMinOverride.Get(); ok {
		if v == nil {
			in.ClearSalaryMinOverride = true
		} else {
			in.SalaryMinOverride = v
		}
	}
	if v, ok := form.WorkplaceTypesOverride.Get(); ok {
		in.WorkplaceTypesOverride = &v
	}
	if v, ok := form.IncludeInMatching.Get(); ok {
		in.IncludeInMatching = &v
	}
	if v, ok := form.TemplateID.Get(); ok {
		in.TemplateID = &v
	}
	if v, ok := form.ContactOverride.Get(); ok {
		if v == nil {
			in.ClearContactOverride = true
		} else {
			in.ContactOverride = v
		}
	}
	if v, ok := form.Headline.Get(); ok {
		in.Headline = &v
	}
	if v, ok := form.Summary.Get(); ok {
		in.Summary = &v
	}
	if v, ok := form.Skills.Get(); ok {
		in.Skills = &v
	}
	if v, ok := form.HardSkills.Get(); ok {
		in.HardSkills = &v
	}
	if v, ok := form.SoftSkills.Get(); ok {
		in.SoftSkills = &v
	}
	if v, ok := form.Experiences.Get(); ok {
		in.Experiences = &v
	}
	if v, ok := form.Projects.Get(); ok {
		in.Projects = &v
	}
	if v, ok := form.Organizations.Get(); ok {
		in.Organizations = &v
	}
	if v, ok := form.Education.Get(); ok {
		in.Education = &v
	}
	if v, ok := form.Certifications.Get(); ok {
		in.Certifications = &v
	}

	doc, err := actions.UpdateCVDocument(r, models.CurrentUser(r), docID, in)
	if err != nil {
		return mapCVDocumentError(err)
	}
	return web.JSON(map[string]any{"data": doc})
}

// DestroyDocument archives a non-primary CV document owned by the authenticated user.
//
//	@Summary	Archive a CV document
//	@Tags		CV Studio
//	@Security	BearerAuth
//	@Param		document	path	int	true	"CV document ID"
//	@Success	204
//	@Failure	401	{object}	system.ErrorResponse
//	@Failure	404	{object}	system.ErrorResponse
//	@Failure	422	{object}	system.ErrorResponse
//	@Router		/v1/cv/documents/{document} [delete]
func DestroyDocument(r *web.Request) *web.Response {
	docID, ok := parseRouteID(r, "document")
	if !ok {
		return web.Abort(http.StatusNotFound)
	}
	if err := actions.DeleteCVDocument(r, models.CurrentUser(r), docID); err != nil {
		return mapCVDocumentError(err)
	}
	return web.NoContent()
}

// SetPrimaryDocument promotes an active base CV to become the user's primary CV.
//
//	@Summary	Set primary CV document
//	@Tags		CV Studio
//	@Security	BearerAuth
//	@Produce	json
//	@Param		document	path		int	true	"CV document ID"
//	@Success	200			{object}	CVDocumentResponse
//	@Failure	401			{object}	system.ErrorResponse
//	@Failure	404			{object}	system.ErrorResponse
//	@Failure	422			{object}	system.ErrorResponse
//	@Router		/v1/cv/documents/{document}/set-primary [post]
func SetPrimaryDocument(r *web.Request) *web.Response {
	docID, ok := parseRouteID(r, "document")
	if !ok {
		return web.Abort(http.StatusNotFound)
	}
	doc, err := actions.SetPrimaryCVDocument(r, models.CurrentUser(r), docID)
	if err != nil {
		return mapCVDocumentError(err)
	}
	return web.JSON(map[string]any{"data": doc})
}

func parseRouteID(r *web.Request, name string) (int64, bool) {
	id, err := r.PathInt(name)
	if err != nil || id <= 0 {
		return 0, false
	}
	return id, true
}

func mapCVDocumentError(err error) *web.Response {
	switch {
	case errors.Is(err, actions.ErrBaseCVQuotaExceeded):
		return web.JSON(map[string]any{
			"message": "Base CV limit reached for your current plan. Upgrade to Pro to create more Role CVs.",
		}).WithStatus(http.StatusForbidden)
	case errors.Is(err, actions.ErrTemplateNotAllowed):
		return web.JSON(map[string]any{
			"message": "This CV template requires a Pro plan.",
		}).WithStatus(http.StatusForbidden)
	case errors.Is(err, actions.ErrCVDocumentReadOnly):
		return web.JSON(map[string]any{
			"message": "This CV is read-only under your current plan. Upgrade to Pro or archive extra base CVs to edit.",
		}).WithStatus(http.StatusForbidden)
	case errors.Is(err, actions.ErrCVVersionConflict):
		return web.JSON(map[string]any{
			"message": "This CV was updated elsewhere. Reload and try again.",
		}).WithStatus(http.StatusConflict)
	case errors.Is(err, actions.ErrCannotDeletePrimaryCV):
		return web.JSON(map[string]any{
			"message": "Cannot delete your primary CV. Set another base CV as primary first.",
		}).WithStatus(http.StatusUnprocessableEntity)
	case errors.Is(err, actions.ErrTailoredCVEntityLock):
		return web.JSON(map[string]any{
			"message": "Tailored CVs cannot invent new experience, project, organization, education, or certification entries absent from the source CV.",
		}).WithStatus(http.StatusUnprocessableEntity)
	case errors.Is(err, actions.ErrInvalidPrimaryTarget):
		return web.JSON(map[string]any{
			"message": "Only an active base CV can be set as primary.",
		}).WithStatus(http.StatusUnprocessableEntity)
	default:
		return web.Fail(err)
	}
}
