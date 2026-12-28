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
	return in.Skills != nil || in.HardSkills != nil || in.SoftSkills != nil ||
		in.Experiences != nil || in.Projects != nil || in.Organizations != nil ||
		in.Education != nil || in.Certifications != nil
}

func normLockField(s string) string {
	return strings.ToLower(strings.Join(strings.Fields(strings.TrimSpace(s)), " "))
}

func normOptLockField(p *string) string {
	if p == nil {
		return ""
	}
	return normLockField(*p)
}

func enforceTailoredEntityLock(src *models.CVDocument, in UpdateCVDocumentInput) error {
	ownedSkills := collectOwnedSkillSet(src)
	if in.Skills != nil && !allSkillsOwned(*in.Skills, ownedSkills) {
		return ErrTailoredCVEntityLock
	}
	if in.HardSkills != nil && !allSkillsOwned(*in.HardSkills, ownedSkills) {
		return ErrTailoredCVEntityLock
	}
	if in.SoftSkills != nil && !allSkillsOwned(*in.SoftSkills, ownedSkills) {
		return ErrTailoredCVEntityLock
	}
	if in.Experiences != nil && !allEntitiesAllowed(
		src.Experiences.V, *in.Experiences,
		func(x models.WorkExperience) string { return strings.TrimSpace(x.ID) },
		func(x models.WorkExperience) string {
			return normLockField(x.Company) + "|" + normLockField(x.Role)
		},
		func(a, b models.WorkExperience) bool {
			return normLockField(a.Company) == normLockField(b.Company) &&
				normLockField(a.Role) == normLockField(b.Role) &&
				normLockField(a.Period) == normLockField(b.Period)
		},
	) {
		return ErrTailoredCVEntityLock
	}
	if in.Projects != nil && !allEntitiesAllowed(
		src.Projects.V, *in.Projects,
		func(x models.ProjectItem) string { return strings.TrimSpace(x.ID) },
		func(x models.ProjectItem) string {
			return normLockField(x.Name)
		},
		func(a, b models.ProjectItem) bool {
			return normLockField(a.Name) == normLockField(b.Name) &&
				normLockField(a.Role) == normLockField(b.Role) &&
				normLockField(a.Period) == normLockField(b.Period) &&
				allSkillsOwned(b.TechStack, ownedSkills)
		},
	) {
		return ErrTailoredCVEntityLock
	}
	if in.Organizations != nil && !allEntitiesAllowed(
		src.Organizations.V, *in.Organizations,
		func(x models.OrganizationItem) string { return strings.TrimSpace(x.ID) },
		func(x models.OrganizationItem) string {
			return normLockField(x.Organization) + "|" + normLockField(x.Role)
		},
		func(a, b models.OrganizationItem) bool {
			return normLockField(a.Organization) == normLockField(b.Organization) &&
				normLockField(a.Role) == normLockField(b.Role) &&
				normLockField(a.Period) == normLockField(b.Period)
		},
	) {
		return ErrTailoredCVEntityLock
	}
	if in.Education != nil && !allEntitiesAllowed(
		src.Education.V, *in.Education,
		func(x models.EducationItem) string { return strings.TrimSpace(x.ID) },
		func(x models.EducationItem) string {
			return normLockField(x.School) + "|" + normLockField(x.Degree)
		},
		func(a, b models.EducationItem) bool {
			return normLockField(a.School) == normLockField(b.School) &&
				normLockField(a.Degree) == normLockField(b.Degree) &&
				normOptLockField(a.Field) == normOptLockField(b.Field) &&
				normOptLockField(a.GPA) == normOptLockField(b.GPA) &&
				normLockField(a.Year) == normLockField(b.Year)
		},
	) {
		return ErrTailoredCVEntityLock
	}
	if in.Certifications != nil && !allEntitiesAllowed(
		src.Certifications.V, *in.Certifications,
		func(x models.CertificationItem) string { return strings.TrimSpace(x.ID) },
		func(x models.CertificationItem) string {
			return normLockField(x.Name) + "|" + normLockField(x.Issuer)
		},
		func(a, b models.CertificationItem) bool {
			return normLockField(a.Name) == normLockField(b.Name) &&
				normLockField(a.Issuer) == normLockField(b.Issuer) &&
				normLockField(a.IssueDate) == normLockField(b.IssueDate)
		},
	) {
		return ErrTailoredCVEntityLock
	}
	return nil
}

func allEntitiesAllowed[T any](source, incoming []T, idFn, fallbackKeyFn func(T) string, structuralMatchFn func(T, T) bool) bool {
	idCounts := make(map[string]int, len(source))
	sourceByID := make(map[string][]T, len(source))
	for _, item := range source {
		if id := idFn(item); id != "" {
			idCounts[id]++
			sourceByID[id] = append(sourceByID[id], item)
		}
	}
	// Allow semantic-key matching only for source rows whose ID was empty or duplicated.
	allowedFallback := make(map[string][]T)
	for _, item := range source {
		id := idFn(item)
		if id == "" || idCounts[id] > 1 {
			if fk := fallbackKeyFn(item); fk != "" && fk != "|" {
				allowedFallback[fk] = append(allowedFallback[fk], item)
			}
		}
	}
	for _, item := range incoming {
		id := idFn(item)
		if id != "" {
			if candidates, ok := sourceByID[id]; ok {
				for _, srcItem := range candidates {
					if structuralMatchFn == nil || structuralMatchFn(srcItem, item) {
						goto matched
					}
				}
				return false
			}
		}
		if candidates, ok := allowedFallback[fallbackKeyFn(item)]; ok {
			for _, srcItem := range candidates {
				if structuralMatchFn == nil || structuralMatchFn(srcItem, item) {
					goto matched
				}
			}
		}
		return false
	matched:
	}
	return true
}

func collectOwnedSkillSet(src *models.CVDocument) map[string]struct{} {
	owned := make(map[string]struct{})
	add := func(items []string) {
		for _, item := range items {
			if k := normLockField(item); k != "" {
				owned[k] = struct{}{}
			}
		}
	}
	add(src.Skills.V)
	add(src.HardSkills.V)
	add(src.SoftSkills.V)
	for _, p := range src.Projects.V {
		add(p.TechStack)
	}
	return owned
}

func allSkillsOwned(incoming []string, owned map[string]struct{}) bool {
	for _, item := range incoming {
		k := normLockField(item)
		if k == "" {
			continue
		}
		if _, ok := owned[k]; !ok {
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
	TriggerScraperWakeAsync(ctx, "targets", nil)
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
