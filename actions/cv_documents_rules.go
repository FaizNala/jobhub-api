package actions

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/app/scraper"
	"app/models"
)

func computeReadOnlyBaseCVIDs(docs []models.CVDocument, maxBaseCVs int) map[int64]struct{} {
	if maxBaseCVs < 1 {
		maxBaseCVs = 1
	}
	var base []models.CVDocument
	for _, d := range docs {
		if d.Kind == models.CVKindBase && d.ArchivedAt == nil {
			base = append(base, d)
		}
	}
	if len(base) <= maxBaseCVs {
		return nil
	}

	// Primary CV is always editable; remaining slots go to the oldest active base CVs.
	slices.SortFunc(base, func(a, b models.CVDocument) int {
		if a.IsPrimary != b.IsPrimary {
			if a.IsPrimary {
				return -1
			}
			return 1
		}
		return cmp.Compare(a.ID, b.ID)
	})
	ro := make(map[int64]struct{}, len(base)-maxBaseCVs)
	for _, d := range base[maxBaseCVs:] {
		ro[d.ID] = struct{}{}
	}
	return ro
}

func isDocReadOnly(ctx context.Context, userID int64, doc *models.CVDocument, maxBaseCVs int) bool {
	if doc == nil || doc.Kind != models.CVKindBase || doc.IsPrimary {
		return false
	}
	docs, err := model.Query[models.CVDocument]().
		WhereEq("user_id", userID).
		WhereEq("kind", models.CVKindBase).
		WhereNull("archived_at").
		Get(ctx)
	if err != nil {
		return false
	}
	ro := computeReadOnlyBaseCVIDs(docs, maxBaseCVs)
	_, locked := ro[doc.ID]
	return locked
}

func buildRoleCoverage(docs []models.CVDocument, prefs *db.JSON[models.JobPreferences]) ([]RoleCoverageEntry, []string) {
	var primary *models.CVDocument
	cvByNormRole := make(map[string]models.CVDocument)
	coverage := make([]RoleCoverageEntry, 0)
	effective := make([]string, 0)
	seen := make(map[string]struct{})

	for i := range docs {
		d := docs[i]
		if d.Kind != models.CVKindBase || d.ArchivedAt != nil {
			continue
		}
		if d.IsPrimary {
			primary = &docs[i]
		}
		role := strings.TrimSpace(d.TargetRole)
		if role == "" || d.IsReadOnly || !d.IncludeInMatching {
			continue
		}
		key := strings.ToLower(role)
		if _, exists := cvByNormRole[key]; !exists {
			cvByNormRole[key] = d
		}
		if _, exists := seen[key]; !exists {
			seen[key] = struct{}{}
			id := d.ID
			coverage = append(coverage, RoleCoverageEntry{
				Role:           role,
				Source:         "cv",
				CoveredByCVID:  &id,
				CoveredByTitle: d.Title,
				IsFallback:     false,
			})
			effective = append(effective, role)
		}
	}

	if prefs != nil {
		for _, rawRole := range prefs.V.TargetRoles {
			role := strings.TrimSpace(rawRole)
			if role == "" {
				continue
			}
			key := strings.ToLower(role)
			if _, exists := seen[key]; exists {
				continue
			}
			seen[key] = struct{}{}
			effective = append(effective, role)

			entry := RoleCoverageEntry{
				Role:       role,
				Source:     "exploration",
				IsFallback: true,
			}
			if primary != nil {
				id := primary.ID
				entry.CoveredByCVID = &id
				entry.CoveredByTitle = primary.Title
			}
			coverage = append(coverage, entry)
		}
	}

	return coverage, effective
}

func hasEntityListPatch(in UpdateCVDocumentInput) bool {
	return in.Experiences != nil || in.Projects != nil || in.Organizations != nil || in.Education != nil || in.Certifications != nil
}

func enforceTailoredEntityLock(src *models.CVDocument, in UpdateCVDocumentInput) error {
	if in.Experiences != nil && !allEntitiesAllowed(
		src.Experiences.V, *in.Experiences,
		func(x models.WorkExperience) string { return strings.TrimSpace(x.ID) },
		func(x models.WorkExperience) string {
			return strings.ToLower(strings.TrimSpace(x.Company) + "|" + strings.TrimSpace(x.Role))
		},
	) {
		return ErrTailoredCVEntityLock
	}
	if in.Projects != nil && !allEntitiesAllowed(
		src.Projects.V, *in.Projects,
		func(x models.ProjectItem) string { return strings.TrimSpace(x.ID) },
		func(x models.ProjectItem) string {
			return strings.ToLower(strings.TrimSpace(x.Name))
		},
	) {
		return ErrTailoredCVEntityLock
	}
	if in.Organizations != nil && !allEntitiesAllowed(
		src.Organizations.V, *in.Organizations,
		func(x models.OrganizationItem) string { return strings.TrimSpace(x.ID) },
		func(x models.OrganizationItem) string {
			return strings.ToLower(strings.TrimSpace(x.Organization) + "|" + strings.TrimSpace(x.Role))
		},
	) {
		return ErrTailoredCVEntityLock
	}
	if in.Education != nil && !allEntitiesAllowed(
		src.Education.V, *in.Education,
		func(x models.EducationItem) string { return strings.TrimSpace(x.ID) },
		func(x models.EducationItem) string {
			return strings.ToLower(strings.TrimSpace(x.School) + "|" + strings.TrimSpace(x.Degree))
		},
	) {
		return ErrTailoredCVEntityLock
	}
	if in.Certifications != nil && !allEntitiesAllowed(
		src.Certifications.V, *in.Certifications,
		func(x models.CertificationItem) string { return strings.TrimSpace(x.ID) },
		func(x models.CertificationItem) string {
			return strings.ToLower(strings.TrimSpace(x.Name) + "|" + strings.TrimSpace(x.Issuer))
		},
	) {
		return ErrTailoredCVEntityLock
	}
	return nil
}

func allEntitiesAllowed[T any](source, incoming []T, idFn, fallbackKeyFn func(T) string) bool {
	idCounts := make(map[string]int, len(source))
	allowedIDs := make(map[string]struct{}, len(source))
	for _, item := range source {
		if id := idFn(item); id != "" {
			idCounts[id]++
			allowedIDs[id] = struct{}{}
		}
	}
	// Allow semantic-key matching only for source rows whose ID was empty or duplicated (renamed client-side by dedupeEntryIds).
	allowedFallbackKeys := make(map[string]struct{})
	for _, item := range source {
		id := idFn(item)
		if id == "" || idCounts[id] > 1 {
			if fk := fallbackKeyFn(item); fk != "" && fk != "|" {
				allowedFallbackKeys[fk] = struct{}{}
			}
		}
	}
	for _, item := range incoming {
		id := idFn(item)
		if id != "" {
			if _, ok := allowedIDs[id]; ok {
				continue
			}
		}
		fk := fallbackKeyFn(item)
		if _, ok := allowedFallbackKeys[fk]; !ok {
			return false
		}
	}
	return true
}

func enqueueCVScrapeDemand(ctx context.Context, userID int64, doc *models.CVDocument) {
	if doc == nil || strings.TrimSpace(doc.TargetRole) == "" {
		return
	}
	loc := ""
	workplace := ""
	if profile, err := model.Query[models.CandidateProfile]().WhereEq("user_id", userID).First(ctx); err == nil {
		loc = profile.Location
		if profile.Preferences != nil {
			if len(profile.Preferences.V.TargetLocations) > 0 {
				loc = profile.Preferences.V.TargetLocations[0]
			}
			if len(profile.Preferences.V.WorkModels) == 1 {
				workplace = profile.Preferences.V.WorkModels[0]
			}
		}
	}
	if doc.WorkplaceTypesOverride != nil && len(doc.WorkplaceTypesOverride.V) == 1 {
		workplace = doc.WorkplaceTypesOverride.V[0]
	}
	_ = RecordScrapeDemand(ctx, ScrapeDemandInput{
		Query:         doc.TargetRole,
		Location:      loc,
		WorkplaceType: workplace,
		Category:      scraper.InferCategory("", doc.TargetRole, ""),
	})
}

func trimOptStr(v *string) *string {
	if v == nil {
		return nil
	}
	t := strings.TrimSpace(*v)
	if t == "" {
		return nil
	}
	return &t
}

func nonNilSlice[T any](items []T) []T {
	if items == nil {
		return []T{}
	}
	return items
}
