package actions

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/models"
)

var (
	ErrBaseCVQuotaExceeded   = errors.New("base CV quota exceeded for current plan")
	ErrTemplateNotAllowed    = errors.New("selected CV template requires a higher plan")
	ErrCVDocumentReadOnly    = errors.New("CV document is read-only under current plan")
	ErrCVVersionConflict     = errors.New("CV document was modified elsewhere")
	ErrCannotDeletePrimaryCV = errors.New("primary CV cannot be deleted")
	ErrTailoredCVEntityLock  = errors.New("tailored CV cannot add new experiences, projects, organizations, education, or certifications not in source CV")
	ErrInvalidPrimaryTarget  = errors.New("only an active base CV can be set as primary")
)

type RoleCoverageEntry struct {
	Role           string `json:"role"`
	Source         string `json:"source"`
	CoveredByCVID  *int64 `json:"covered_by_cv_id,omitempty"`
	CoveredByTitle string `json:"covered_by_title,omitempty"`
	IsFallback     bool   `json:"is_fallback"`
}

type CVDocumentListResult struct {
	Documents               []models.CVDocument  `json:"documents"`
	Entitlements            ResolvedEntitlements `json:"entitlements"`
	ActiveBaseCount         int                  `json:"active_base_count"`
	ActiveTailoredCount     int                  `json:"active_tailored_count"`
	RoleCoverage            []RoleCoverageEntry  `json:"role_coverage"`
	EffectiveDiscoveryRoles []string             `json:"effective_discovery_roles"`
}

type CreateBaseCVInput struct {
	Title                  string
	TargetRole             string
	Seniority              *string
	SalaryMinOverride      *int64
	WorkplaceTypesOverride []string
	IncludeInMatching      *bool
	TemplateID             string
	ContactOverride        *models.CVContactOverride
	Headline               string
	Summary                string
	Skills                 []string
	HardSkills             []string
	SoftSkills             []string
	Experiences            []models.WorkExperience
	Projects               []models.ProjectItem
	Organizations          []models.OrganizationItem
	Education              []models.EducationItem
	Certifications         []models.CertificationItem
}

type UpdateCVDocumentInput struct {
	ExpectedVersion        *int
	Title                  *string
	TargetRole             *string
	Seniority              *string
	ClearSeniority         bool
	SalaryMinOverride      *int64
	ClearSalaryMinOverride bool
	WorkplaceTypesOverride *[]string
	IncludeInMatching      *bool
	TemplateID             *string
	ContactOverride        *models.CVContactOverride
	ClearContactOverride   bool
	Headline               *string
	Summary                *string
	Skills                 *[]string
	HardSkills             *[]string
	SoftSkills             *[]string
	Experiences            *[]models.WorkExperience
	Projects               *[]models.ProjectItem
	Organizations          *[]models.OrganizationItem
	Education              *[]models.EducationItem
	Certifications         *[]models.CertificationItem
}

func ListCVDocuments(ctx context.Context, user *models.User) (*CVDocumentListResult, error) {
	ent, err := ResolveEntitlements(ctx, user.ID)
	if err != nil {
		return nil, err
	}

	docs, err := model.Query[models.CVDocument]().
		WhereEq("user_id", user.ID).
		WhereNull("archived_at").
		OrderByDesc("is_primary").
		OrderBy("kind").
		OrderBy("id").
		Get(ctx)
	if err != nil {
		return nil, fmt.Errorf("list cv documents: %w", err)
	}

	readOnlyIDs := computeReadOnlyBaseCVIDs(docs, ent.MaxBaseCVs)
	activeBaseCount := 0
	activeTailoredCount := 0
	for i := range docs {
		if docs[i].Kind == models.CVKindBase {
			activeBaseCount++
			if _, ro := readOnlyIDs[docs[i].ID]; ro {
				docs[i].IsReadOnly = true
			}
		} else {
			activeTailoredCount++
		}
	}

	populateVacancyActiveStatus(ctx, docs)

	profile, _ := model.Query[models.CandidateProfile]().
		WhereEq("user_id", user.ID).
		First(ctx)
	coverage, effectiveRoles := buildRoleCoverage(docs, profile.Preferences)

	return &CVDocumentListResult{
		Documents:               docs,
		Entitlements:            ent,
		ActiveBaseCount:         activeBaseCount,
		ActiveTailoredCount:     activeTailoredCount,
		RoleCoverage:            coverage,
		EffectiveDiscoveryRoles: effectiveRoles,
	}, nil
}

func populateVacancyActiveStatus(ctx context.Context, docs []models.CVDocument) {
	vacIDs := make([]int64, 0)
	seen := make(map[int64]struct{})
	for i := range docs {
		if docs[i].TargetVacancyID == nil || *docs[i].TargetVacancyID <= 0 {
			continue
		}
		id := *docs[i].TargetVacancyID
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		vacIDs = append(vacIDs, id)
	}
	if len(vacIDs) == 0 {
		return
	}
	activeByID := make(map[int64]bool, len(vacIDs))
	if vacancies, err := model.Query[models.Vacancy]().WhereIn("id", vacIDs).Get(ctx); err == nil {
		for _, v := range vacancies {
			activeByID[v.ID] = v.IsActive
		}
	}
	for i := range docs {
		if docs[i].TargetVacancyID == nil || *docs[i].TargetVacancyID <= 0 {
			continue
		}
		active := activeByID[*docs[i].TargetVacancyID]
		docs[i].IsVacancyActive = &active
	}
}

func FindOwnedCVDocument(ctx context.Context, user *models.User, docID int64) (models.CVDocument, error) {
	doc, err := model.Query[models.CVDocument]().
		WhereEq("id", docID).
		WhereNull("archived_at").
		First(ctx)
	if err != nil {
		return models.CVDocument{}, err
	}
	if authErr := models.ViewCVDocument(&doc)(user); authErr != nil {
		return models.CVDocument{}, authErr
	}
	ent, entErr := ResolveEntitlements(ctx, user.ID)
	if entErr != nil {
		return models.CVDocument{}, entErr
	}
	if isDocReadOnly(ctx, user.ID, &doc, ent.MaxBaseCVs) {
		doc.IsReadOnly = true
	}
	if doc.TargetVacancyID != nil && *doc.TargetVacancyID > 0 {
		single := []models.CVDocument{doc}
		populateVacancyActiveStatus(ctx, single)
		doc.IsVacancyActive = single[0].IsVacancyActive
	}
	return doc, nil
}

func findPrimaryCVDocument(ctx context.Context, userID int64) (*models.CVDocument, error) {
	doc, err := model.Query[models.CVDocument]().
		WhereEq("user_id", userID).
		WhereEq("is_primary", true).
		WhereNull("archived_at").
		First(ctx)
	if db.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load primary cv document: %w", err)
	}
	return &doc, nil
}

func findPrimaryCVDocumentForUpdate(tx context.Context, userID int64) (*models.CVDocument, error) {
	doc, err := model.Query[models.CVDocument]().
		WhereEq("user_id", userID).
		WhereEq("is_primary", true).
		WhereNull("archived_at").
		LockForUpdate().
		First(tx)
	if db.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("lock primary cv document: %w", err)
	}
	return &doc, nil
}

func CreateBaseCVDocument(ctx context.Context, user *models.User, input CreateBaseCVInput) (*models.CVDocument, error) {
	templateID := cmp.Or(strings.TrimSpace(input.TemplateID), models.TemplateClassicATS)
	if !models.IsValidTemplateID(templateID) {
		templateID = models.TemplateClassicATS
	}

	var created models.CVDocument
	err := db.TransactionWithAttempts(ctx, 3, func(tx context.Context) error {
		// Serialize base CV creation per user so concurrent requests cannot exceed max_base_cvs.
		if _, lockErr := model.Query[models.User]().
			WhereEq("id", user.ID).
			LockForUpdate().
			First(tx); lockErr != nil {
			return fmt.Errorf("lock user for cv quota: %w", lockErr)
		}

		ent, entErr := ResolveEntitlements(tx, user.ID)
		if entErr != nil {
			return entErr
		}
		if !slices.Contains(ent.AllowedTemplates, templateID) {
			return ErrTemplateNotAllowed
		}

		existingBase, listErr := model.Query[models.CVDocument]().
			WhereEq("user_id", user.ID).
			WhereEq("kind", models.CVKindBase).
			WhereNull("archived_at").
			Get(tx)
		if listErr != nil {
			return fmt.Errorf("count active base cvs: %w", listErr)
		}
		if len(existingBase) >= ent.MaxBaseCVs {
			return ErrBaseCVQuotaExceeded
		}

		isPrimary := len(existingBase) == 0
		includeInMatching := isPrimary
		if input.IncludeInMatching != nil {
			includeInMatching = *input.IncludeInMatching
		}
		if isPrimary {
			includeInMatching = true
		} else if !ent.MultiCVMatching {
			includeInMatching = false
		}

		targetRole := strings.TrimSpace(input.TargetRole)
		title := cmp.Or(strings.TrimSpace(input.Title), targetRole, "Primary CV")

		created = models.CVDocument{
			UserID:            user.ID,
			Kind:              models.CVKindBase,
			Title:             title,
			TargetRole:        targetRole,
			Seniority:         trimOptStr(input.Seniority),
			SalaryMinOverride: input.SalaryMinOverride,
			IsPrimary:         isPrimary,
			IncludeInMatching: includeInMatching,
			TemplateID:        templateID,
			Version:           1,
			Headline:          strings.TrimSpace(input.Headline),
			Summary:           strings.TrimSpace(input.Summary),
			Skills:            db.NewJSON(nonNilSlice(input.Skills)),
			HardSkills:        db.NewJSON(nonNilSlice(input.HardSkills)),
			SoftSkills:        db.NewJSON(nonNilSlice(input.SoftSkills)),
			Experiences:       db.NewJSON(nonNilSlice(input.Experiences)),
			Projects:          db.NewJSON(nonNilSlice(input.Projects)),
			Organizations:     db.NewJSON(nonNilSlice(input.Organizations)),
			Education:         db.NewJSON(nonNilSlice(input.Education)),
			Certifications:    db.NewJSON(nonNilSlice(input.Certifications)),
		}
		if len(input.WorkplaceTypesOverride) > 0 {
			wt := db.NewJSON(dedupeStrings(nil, input.WorkplaceTypesOverride))
			created.WorkplaceTypesOverride = &wt
		}
		if input.ContactOverride != nil {
			co := db.NewJSON(*input.ContactOverride)
			created.ContactOverride = &co
		}
		return model.Create(tx, &created)
	})
	if err != nil {
		return nil, err
	}

	if created.IncludeInMatching && strings.TrimSpace(created.TargetRole) != "" {
		enqueueCVScrapeDemand(ctx, user.ID, &created)
	}
	return &created, nil
}

func UpdateCVDocument(ctx context.Context, user *models.User, docID int64, input UpdateCVDocumentInput) (*models.CVDocument, error) {
	var updated models.CVDocument
	err := db.TransactionWithAttempts(ctx, 3, func(tx context.Context) error {
		doc, updErr := updateCVDocumentTx(tx, user, docID, input)
		if updErr != nil {
			return updErr
		}
		updated = *doc
		return nil
	})
	if err != nil {
		return nil, err
	}

	if updated.Kind == models.CVKindBase && updated.IncludeInMatching && strings.TrimSpace(updated.TargetRole) != "" {
		enqueueCVScrapeDemand(ctx, user.ID, &updated)
	}
	return &updated, nil
}

func updateCVDocumentTx(tx context.Context, user *models.User, docID int64, input UpdateCVDocumentInput) (*models.CVDocument, error) {
	doc, findErr := model.Query[models.CVDocument]().
		WhereEq("id", docID).
		WhereNull("archived_at").
		LockForUpdate().
		First(tx)
	if findErr != nil {
		return nil, findErr
	}
	if authErr := models.UpdateCVDocument(&doc)(user); authErr != nil {
		return nil, authErr
	}

	ent, entErr := ResolveEntitlements(tx, user.ID)
	if entErr != nil {
		return nil, entErr
	}
	if isDocReadOnly(tx, user.ID, &doc, ent.MaxBaseCVs) {
		return nil, ErrCVDocumentReadOnly
	}
	if input.ExpectedVersion != nil && doc.Version != *input.ExpectedVersion {
		return nil, ErrCVVersionConflict
	}

	values := db.Values{}
	if input.TemplateID != nil {
		tpl := strings.TrimSpace(*input.TemplateID)
		if !models.IsValidTemplateID(tpl) {
			return nil, fmt.Errorf("invalid template_id %q", tpl)
		}
		if tpl != doc.TemplateID && !slices.Contains(ent.AllowedTemplates, tpl) {
			return nil, ErrTemplateNotAllowed
		}
		values["template_id"] = tpl
	}
	if input.Title != nil {
		values["title"] = strings.TrimSpace(*input.Title)
	}
	if input.TargetRole != nil {
		values["target_role"] = strings.TrimSpace(*input.TargetRole)
	}
	if input.ClearSeniority {
		values["seniority"] = nil
	} else if input.Seniority != nil {
		values["seniority"] = trimOptStr(input.Seniority)
	}
	if input.ClearSalaryMinOverride {
		values["salary_min_override"] = nil
	} else if input.SalaryMinOverride != nil {
		values["salary_min_override"] = *input.SalaryMinOverride
	}
	if input.WorkplaceTypesOverride != nil {
		clean := dedupeStrings(nil, *input.WorkplaceTypesOverride)
		if len(clean) == 0 {
			values["workplace_types_override"] = nil
		} else {
			values["workplace_types_override"] = db.NewJSON(clean)
		}
	}
	if input.IncludeInMatching != nil && doc.Kind == models.CVKindBase {
		nextMatch := *input.IncludeInMatching
		if doc.IsPrimary {
			nextMatch = true
		} else if !ent.MultiCVMatching {
			nextMatch = false
		}
		values["include_in_matching"] = nextMatch
	}
	if input.ClearContactOverride {
		values["contact_override"] = nil
	} else if input.ContactOverride != nil {
		values["contact_override"] = db.NewJSON(*input.ContactOverride)
	}
	if input.Headline != nil {
		values["headline"] = strings.TrimSpace(*input.Headline)
	}
	if input.Summary != nil {
		values["summary"] = strings.TrimSpace(*input.Summary)
	}
	if input.Skills != nil {
		values["skills"] = db.NewJSON(nonNilSlice(*input.Skills))
	}
	if input.HardSkills != nil {
		values["hard_skills"] = db.NewJSON(nonNilSlice(*input.HardSkills))
	}
	if input.SoftSkills != nil {
		values["soft_skills"] = db.NewJSON(nonNilSlice(*input.SoftSkills))
	}

	// Entity-Inheritance Lock: fail closed when source CV is missing so tailored CVs never invent entities.
	if doc.Kind == models.CVKindTailored && hasEntityListPatch(input) {
		if doc.SourceCVID == nil {
			return nil, ErrTailoredCVEntityLock
		}
		sourceDoc, srcErr := model.Find[models.CVDocument](tx, *doc.SourceCVID)
		if srcErr != nil {
			return nil, ErrTailoredCVEntityLock
		}
		if lockErr := enforceTailoredEntityLock(&sourceDoc, input); lockErr != nil {
			return nil, lockErr
		}
	}

	if input.Experiences != nil {
		values["experiences"] = db.NewJSON(nonNilSlice(*input.Experiences))
	}
	if input.Projects != nil {
		values["projects"] = db.NewJSON(nonNilSlice(*input.Projects))
	}
	if input.Organizations != nil {
		values["organizations"] = db.NewJSON(nonNilSlice(*input.Organizations))
	}
	if input.Education != nil {
		values["education"] = db.NewJSON(nonNilSlice(*input.Education))
	}
	if input.Certifications != nil {
		values["certifications"] = db.NewJSON(nonNilSlice(*input.Certifications))
	}

	if len(values) > 0 {
		values["version"] = doc.Version + 1
		if updErr := model.Update(tx, &doc, values); updErr != nil {
			return nil, fmt.Errorf("update cv document: %w", updErr)
		}
	}
	return &doc, nil
}

func DeleteCVDocument(ctx context.Context, user *models.User, docID int64) error {
	return db.TransactionWithAttempts(ctx, 3, func(tx context.Context) error {
		doc, err := model.Query[models.CVDocument]().
			WhereEq("id", docID).
			WhereNull("archived_at").
			LockForUpdate().
			First(tx)
		if err != nil {
			return err
		}
		if authErr := models.DeleteCVDocument(&doc)(user); authErr != nil {
			return authErr
		}
		if doc.IsPrimary {
			return ErrCannotDeletePrimaryCV
		}

		now := date.Now(tx).UTC()
		if updErr := model.Update(tx, &doc, db.Values{
			"archived_at":         now,
			"include_in_matching": false,
		}); updErr != nil {
			return updErr
		}
		// Clear dangling CV references on pre-apply pipeline items while preserving frozen applied items.
		linked, listErr := model.Query[models.PipelineItem]().
			WhereEq("user_id", user.ID).
			WhereEq("cv_document_id", doc.ID).
			WhereNull("applied_cv_snapshot_id").
			LockForUpdate().
			Get(tx)
		if listErr != nil {
			return fmt.Errorf("lookup pre-apply pipeline items for archived cv: %w", listErr)
		}
		for i := range linked {
			if updErr := model.Update(tx, &linked[i], db.Values{"cv_document_id": nil}); updErr != nil {
				return fmt.Errorf("clear archived cv from pipeline item %d: %w", linked[i].ID, updErr)
			}
		}
		return nil
	})
}

func SetPrimaryCVDocument(ctx context.Context, user *models.User, docID int64) (*models.CVDocument, error) {
	var promoted models.CVDocument
	err := db.TransactionWithAttempts(ctx, 3, func(tx context.Context) error {
		target, err := model.Query[models.CVDocument]().
			WhereEq("id", docID).
			WhereNull("archived_at").
			LockForUpdate().
			First(tx)
		if err != nil {
			return err
		}
		if authErr := models.UpdateCVDocument(&target)(user); authErr != nil {
			return authErr
		}
		if target.Kind != models.CVKindBase || target.ArchivedAt != nil {
			return ErrInvalidPrimaryTarget
		}
		ent, entErr := ResolveEntitlements(tx, user.ID)
		if entErr != nil {
			return entErr
		}
		if isDocReadOnly(tx, user.ID, &target, ent.MaxBaseCVs) {
			return ErrCVDocumentReadOnly
		}

		baseDocs, listErr := model.Query[models.CVDocument]().
			WhereEq("user_id", user.ID).
			WhereEq("kind", models.CVKindBase).
			WhereNull("archived_at").
			LockForUpdate().
			Get(tx)
		if listErr != nil {
			return fmt.Errorf("lock base cvs for primary swap: %w", listErr)
		}

		// Two-step swap satisfies the partial unique index (is_primary = true AND archived_at IS NULL).
		for i := range baseDocs {
			if baseDocs[i].IsPrimary && baseDocs[i].ID != target.ID {
				if updErr := model.Update(tx, &baseDocs[i], db.Values{
					"is_primary": false,
				}); updErr != nil {
					return fmt.Errorf("unset previous primary cv: %w", updErr)
				}
			}
		}

		if updErr := model.Update(tx, &target, db.Values{
			"is_primary":          true,
			"include_in_matching": true,
			"version":             target.Version + 1,
		}); updErr != nil {
			return fmt.Errorf("promote primary cv: %w", updErr)
		}
		promoted = target
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &promoted, nil
}
