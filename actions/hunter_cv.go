package actions

import (
	"cmp"
	"fmt"
	"strings"

	"go.laravel.com/db"

	"app/app/ai"
	"app/models"
)

func applyHunterCVPatch(dst *models.CandidateProfile, patch *ai.HunterCVPatch) (string, []string) {
	mode := "merge"
	if strings.EqualFold(strings.TrimSpace(patch.Mode), "replace") {
		mode = "replace"
	}

	var summary []string
	addSummary := func(item string) {
		if item != "" {
			summary = append(summary, item)
		}
	}

	if mode == "replace" {
		if patch.FullName != "" {
			dst.FullName = patch.FullName
			addSummary("Updated Name")
		}
		if patch.Headline != "" {
			dst.Headline = patch.Headline
			addSummary("Updated Headline")
		}
		if patch.Summary != "" {
			dst.Summary = patch.Summary
			addSummary("Updated Summary")
		}
		if patch.Location != "" {
			dst.Location = patch.Location
		}
		if patch.Contact != nil {
			cur := models.ContactInfo{}
			if dst.Contact != nil {
				cur = dst.Contact.V
			}
			cur.Email = cmp.Or(strings.TrimSpace(patch.Contact.Email), cur.Email)
			cur.Location = cmp.Or(strings.TrimSpace(patch.Contact.Location), patch.Location, cur.Location)
			cur.Phone = patch.Contact.Phone
			cur.Portfolio = patch.Contact.Portfolio
			cur.GitHub = patch.Contact.GitHub
			cur.LinkedIn = patch.Contact.LinkedIn
			wrapped := db.NewJSON(cur)
			dst.Contact = &wrapped
		}
		if patch.Preferences != nil {
			cur := models.JobPreferences{}
			if dst.Preferences != nil {
				cur = dst.Preferences.V
			}
			nextPrefs := applyHunterPreferencesPatch(cur, patch.Preferences)
			wrapped := db.NewJSON(nextPrefs)
			dst.Preferences = &wrapped
			addSummary("Updated Preferences")
		}
		if len(patch.HardSkills) > 0 || len(patch.SoftSkills) > 0 || len(patch.Skills) > 0 {
			if len(patch.HardSkills) > 0 {
				dst.HardSkills = db.NewJSON(dedupeStrings(nil, patch.HardSkills))
			}
			if len(patch.SoftSkills) > 0 {
				dst.SoftSkills = db.NewJSON(dedupeStrings(nil, patch.SoftSkills))
			}
			combined := dedupeStrings(dst.HardSkills.V, dst.SoftSkills.V)
			combined = dedupeStrings(combined, patch.Skills)
			if len(combined) > 0 {
				dst.Skills = db.NewJSON(combined)
				addSummary(fmt.Sprintf("%d Skills", len(combined)))
			}
		}
		if len(patch.Experiences) > 0 {
			dst.Experiences = db.NewJSON(patch.Experiences)
			addSummary(fmt.Sprintf("%d Experiences", len(patch.Experiences)))
		}
		if len(patch.Projects) > 0 {
			dst.Projects = db.NewJSON(patch.Projects)
			addSummary(fmt.Sprintf("%d Projects", len(patch.Projects)))
		}
		if len(patch.Organizations) > 0 {
			dst.Organizations = db.NewJSON(patch.Organizations)
			addSummary(fmt.Sprintf("%d Organizations", len(patch.Organizations)))
		}
		if len(patch.Education) > 0 {
			dst.Education = db.NewJSON(patch.Education)
			addSummary(fmt.Sprintf("%d Education", len(patch.Education)))
		}
		if len(patch.Certifications) > 0 {
			dst.Certifications = db.NewJSON(patch.Certifications)
			addSummary(fmt.Sprintf("%d Certifications", len(patch.Certifications)))
		}
		return mode, summary
	}

	// Merge mode preserves existing fields and job preferences while filling gaps and appending unique items.
	if strings.TrimSpace(dst.FullName) == "" && patch.FullName != "" {
		dst.FullName = patch.FullName
		addSummary("Added Name")
	}
	if strings.TrimSpace(dst.Headline) == "" && patch.Headline != "" {
		dst.Headline = patch.Headline
		addSummary("Updated Headline")
	}
	if strings.TrimSpace(dst.Summary) == "" && patch.Summary != "" {
		dst.Summary = patch.Summary
		addSummary("Updated Summary")
	}
	if strings.TrimSpace(dst.Location) == "" && patch.Location != "" {
		dst.Location = patch.Location
	}

	if patch.Contact != nil {
		cur := models.ContactInfo{}
		if dst.Contact != nil {
			cur = dst.Contact.V
		}
		cur.Email = cmp.Or(strings.TrimSpace(cur.Email), strings.TrimSpace(patch.Contact.Email))
		cur.Location = cmp.Or(strings.TrimSpace(cur.Location), strings.TrimSpace(patch.Contact.Location), dst.Location)
		if cur.Phone == nil && patch.Contact.Phone != nil {
			cur.Phone = patch.Contact.Phone
		}
		if cur.Portfolio == nil && patch.Contact.Portfolio != nil {
			cur.Portfolio = patch.Contact.Portfolio
		}
		if cur.GitHub == nil && patch.Contact.GitHub != nil {
			cur.GitHub = patch.Contact.GitHub
		}
		if cur.LinkedIn == nil && patch.Contact.LinkedIn != nil {
			cur.LinkedIn = patch.Contact.LinkedIn
		}
		wrapped := db.NewJSON(cur)
		dst.Contact = &wrapped
	}
	if patch.Preferences != nil {
		cur := models.JobPreferences{}
		if dst.Preferences != nil {
			cur = dst.Preferences.V
		}
		nextPrefs := applyHunterPreferencesPatch(cur, patch.Preferences)
		wrapped := db.NewJSON(nextPrefs)
		dst.Preferences = &wrapped
		addSummary("Updated Preferences")
	}

	nextHard := dedupeStrings(dst.HardSkills.V, patch.HardSkills)
	nextSoft := dedupeStrings(dst.SoftSkills.V, patch.SoftSkills)
	nextAll := dedupeStrings(dst.Skills.V, append(append([]string{}, patch.HardSkills...), patch.SoftSkills...))
	nextAll = dedupeStrings(nextAll, patch.Skills)
	addedSkills := len(nextAll) - len(dst.Skills.V)
	dst.HardSkills = db.NewJSON(nextHard)
	dst.SoftSkills = db.NewJSON(nextSoft)
	dst.Skills = db.NewJSON(nextAll)
	if addedSkills > 0 {
		addSummary(fmt.Sprintf("+%d Skills", addedSkills))
	}

	nextExp := mergeUniqueByKey(dst.Experiences.V, patch.Experiences, func(x models.WorkExperience) string {
		return strings.ToLower(strings.TrimSpace(x.Role) + "|" + strings.TrimSpace(x.Company))
	})
	if added := len(nextExp) - len(dst.Experiences.V); added > 0 {
		addSummary(fmt.Sprintf("+%d Experiences", added))
	}
	dst.Experiences = db.NewJSON(nextExp)

	nextProj := mergeUniqueByKey(dst.Projects.V, patch.Projects, func(x models.ProjectItem) string {
		return strings.ToLower(strings.TrimSpace(x.Name))
	})
	if added := len(nextProj) - len(dst.Projects.V); added > 0 {
		addSummary(fmt.Sprintf("+%d Projects", added))
	}
	dst.Projects = db.NewJSON(nextProj)

	nextOrg := mergeUniqueByKey(dst.Organizations.V, patch.Organizations, func(x models.OrganizationItem) string {
		return strings.ToLower(strings.TrimSpace(x.Organization) + "|" + strings.TrimSpace(x.Role))
	})
	if added := len(nextOrg) - len(dst.Organizations.V); added > 0 {
		addSummary(fmt.Sprintf("+%d Organizations", added))
	}
	dst.Organizations = db.NewJSON(nextOrg)

	nextEdu := mergeUniqueByKey(dst.Education.V, patch.Education, func(x models.EducationItem) string {
		return strings.ToLower(strings.TrimSpace(x.School) + "|" + strings.TrimSpace(x.Degree))
	})
	if added := len(nextEdu) - len(dst.Education.V); added > 0 {
		addSummary(fmt.Sprintf("+%d Education", added))
	}
	dst.Education = db.NewJSON(nextEdu)

	nextCert := mergeUniqueByKey(dst.Certifications.V, patch.Certifications, func(x models.CertificationItem) string {
		return strings.ToLower(strings.TrimSpace(x.Name) + "|" + strings.TrimSpace(x.Issuer))
	})
	if added := len(nextCert) - len(dst.Certifications.V); added > 0 {
		addSummary(fmt.Sprintf("+%d Certifications", added))
	}
	dst.Certifications = db.NewJSON(nextCert)

	if len(summary) == 0 {
		summary = []string{"Profile already up to date"}
	}
	return mode, summary
}

func applyHunterPreferencesPatch(cur models.JobPreferences, incoming *models.JobPreferences) models.JobPreferences {
	if incoming == nil {
		return cur
	}
	if roles := dedupeStrings(nil, incoming.TargetRoles); len(roles) > 0 {
		cur.TargetRoles = roles
	}
	if modelsList := dedupeStrings(nil, incoming.WorkModels); len(modelsList) > 0 {
		cur.WorkModels = modelsList
	}
	if locs := dedupeStrings(nil, incoming.TargetLocations); len(locs) > 0 {
		cur.TargetLocations = locs
	}
	if v := strings.TrimSpace(incoming.MinCompensation); v != "" {
		cur.MinCompensation = v
	}
	if incoming.SalaryMin != nil {
		cur.SalaryMin = incoming.SalaryMin
	}
	if v := strings.TrimSpace(incoming.SalaryCurrency); v != "" {
		cur.SalaryCurrency = v
	}
	if v := strings.TrimSpace(incoming.SalaryPeriod); v != "" {
		cur.SalaryPeriod = v
	}
	return cur
}

func dedupeStrings(existing, incoming []string) []string {
	out := make([]string, 0, len(existing)+len(incoming))
	seen := make(map[string]struct{}, len(existing)+len(incoming))
	for _, list := range [][]string{existing, incoming} {
		for _, item := range list {
			trimmed := strings.TrimSpace(item)
			if trimmed == "" {
				continue
			}
			key := strings.ToLower(trimmed)
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			out = append(out, trimmed)
		}
	}
	return out
}

func mergeUniqueByKey[T any](existing, incoming []T, keyFn func(T) string) []T {
	out := make([]T, 0, len(existing)+len(incoming))
	seen := make(map[string]struct{}, len(existing)+len(incoming))
	for _, item := range existing {
		out = append(out, item)
		seen[keyFn(item)] = struct{}{}
	}
	for _, item := range incoming {
		key := keyFn(item)
		if key == "" || key == "|" {
			continue
		}
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, item)
	}
	return out
}
