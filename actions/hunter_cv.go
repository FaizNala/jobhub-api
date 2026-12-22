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
			nextExp := append([]models.WorkExperience(nil), patch.Experiences...)
			ensureUniqueItemIDs(nextExp, "ai-exp", func(x *models.WorkExperience) *string { return &x.ID })
			dst.Experiences = db.NewJSON(nextExp)
			addSummary(fmt.Sprintf("%d Experiences", len(nextExp)))
		}
		if len(patch.Projects) > 0 {
			nextProj := append([]models.ProjectItem(nil), patch.Projects...)
			ensureUniqueItemIDs(nextProj, "ai-proj", func(x *models.ProjectItem) *string { return &x.ID })
			dst.Projects = db.NewJSON(nextProj)
			addSummary(fmt.Sprintf("%d Projects", len(nextProj)))
		}
		if len(patch.Organizations) > 0 {
			nextOrg := append([]models.OrganizationItem(nil), patch.Organizations...)
			ensureUniqueItemIDs(nextOrg, "ai-org", func(x *models.OrganizationItem) *string { return &x.ID })
			dst.Organizations = db.NewJSON(nextOrg)
			addSummary(fmt.Sprintf("%d Organizations", len(nextOrg)))
		}
		if len(patch.Education) > 0 {
			nextEdu := append([]models.EducationItem(nil), patch.Education...)
			ensureUniqueItemIDs(nextEdu, "ai-edu", func(x *models.EducationItem) *string { return &x.ID })
			dst.Education = db.NewJSON(nextEdu)
			addSummary(fmt.Sprintf("%d Education", len(nextEdu)))
		}
		if len(patch.Certifications) > 0 {
			nextCert := append([]models.CertificationItem(nil), patch.Certifications...)
			ensureUniqueItemIDs(nextCert, "ai-cert", func(x *models.CertificationItem) *string { return &x.ID })
			dst.Certifications = db.NewJSON(nextCert)
			addSummary(fmt.Sprintf("%d Certifications", len(nextCert)))
		}
		return mode, summary
	}

	// Merge mode updates provided scalar/contact fields and enriches matching entries without wiping omitted sections.
	if patch.FullName != "" && patch.FullName != dst.FullName {
		if strings.TrimSpace(dst.FullName) == "" {
			addSummary("Added Name")
		} else {
			addSummary("Updated Name")
		}
		dst.FullName = patch.FullName
	}
	if patch.Headline != "" && patch.Headline != dst.Headline {
		dst.Headline = patch.Headline
		addSummary("Updated Headline")
	}
	if patch.Summary != "" && patch.Summary != dst.Summary {
		dst.Summary = patch.Summary
		addSummary("Updated Summary")
	}
	if patch.Location != "" && patch.Location != dst.Location {
		dst.Location = patch.Location
		addSummary("Updated Location")
	}

	if patch.Contact != nil {
		cur := models.ContactInfo{}
		if dst.Contact != nil {
			cur = dst.Contact.V
		}
		contactChanged := false
		if nextEmail := strings.TrimSpace(patch.Contact.Email); nextEmail != "" && nextEmail != cur.Email {
			cur.Email = nextEmail
			contactChanged = true
		}
		if nextLoc := strings.TrimSpace(cmp.Or(patch.Contact.Location, patch.Location)); nextLoc != "" && nextLoc != cur.Location {
			cur.Location = nextLoc
			contactChanged = true
		} else if strings.TrimSpace(cur.Location) == "" && strings.TrimSpace(dst.Location) != "" {
			cur.Location = dst.Location
		}
		if nextPhone, ok := nonEmptyOptString(patch.Contact.Phone); ok && (cur.Phone == nil || *cur.Phone != nextPhone) {
			cur.Phone = &nextPhone
			contactChanged = true
		}
		if nextPort, ok := nonEmptyOptString(patch.Contact.Portfolio); ok && (cur.Portfolio == nil || *cur.Portfolio != nextPort) {
			cur.Portfolio = &nextPort
			contactChanged = true
		}
		if nextGitHub, ok := nonEmptyOptString(patch.Contact.GitHub); ok && (cur.GitHub == nil || *cur.GitHub != nextGitHub) {
			cur.GitHub = &nextGitHub
			contactChanged = true
		}
		if nextLinkedIn, ok := nonEmptyOptString(patch.Contact.LinkedIn); ok && (cur.LinkedIn == nil || *cur.LinkedIn != nextLinkedIn) {
			cur.LinkedIn = &nextLinkedIn
			contactChanged = true
		}
		wrapped := db.NewJSON(cur)
		dst.Contact = &wrapped
		if contactChanged {
			addSummary("Updated Contact")
		}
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

	nextExp, expAdded, expUpdated := upsertMergedItems(
		dst.Experiences.V,
		patch.Experiences,
		func(x models.WorkExperience) string {
			return strings.ToLower(strings.TrimSpace(x.Role) + "|" + strings.TrimSpace(x.Company))
		},
		enrichWorkExperience,
	)
	ensureUniqueItemIDs(nextExp, "ai-exp", func(x *models.WorkExperience) *string { return &x.ID })
	recordSectionSummary(addSummary, "Experiences", expAdded, expUpdated)
	dst.Experiences = db.NewJSON(nextExp)

	nextProj, projAdded, projUpdated := upsertMergedItems(
		dst.Projects.V,
		patch.Projects,
		func(x models.ProjectItem) string {
			return strings.ToLower(strings.TrimSpace(x.Name))
		},
		enrichProjectItem,
	)
	ensureUniqueItemIDs(nextProj, "ai-proj", func(x *models.ProjectItem) *string { return &x.ID })
	recordSectionSummary(addSummary, "Projects", projAdded, projUpdated)
	dst.Projects = db.NewJSON(nextProj)

	nextOrg, orgAdded, orgUpdated := upsertMergedItems(
		dst.Organizations.V,
		patch.Organizations,
		func(x models.OrganizationItem) string {
			return strings.ToLower(strings.TrimSpace(x.Organization) + "|" + strings.TrimSpace(x.Role))
		},
		enrichOrganizationItem,
	)
	ensureUniqueItemIDs(nextOrg, "ai-org", func(x *models.OrganizationItem) *string { return &x.ID })
	recordSectionSummary(addSummary, "Organizations", orgAdded, orgUpdated)
	dst.Organizations = db.NewJSON(nextOrg)

	nextEdu, eduAdded, eduUpdated := upsertMergedItems(
		dst.Education.V,
		patch.Education,
		func(x models.EducationItem) string {
			return strings.ToLower(strings.TrimSpace(x.School) + "|" + strings.TrimSpace(x.Degree))
		},
		enrichEducationItem,
	)
	ensureUniqueItemIDs(nextEdu, "ai-edu", func(x *models.EducationItem) *string { return &x.ID })
	recordSectionSummary(addSummary, "Education", eduAdded, eduUpdated)
	dst.Education = db.NewJSON(nextEdu)

	nextCert, certAdded, certUpdated := upsertMergedItems(
		dst.Certifications.V,
		patch.Certifications,
		func(x models.CertificationItem) string {
			return strings.ToLower(strings.TrimSpace(x.Name) + "|" + strings.TrimSpace(x.Issuer))
		},
		enrichCertificationItem,
	)
	ensureUniqueItemIDs(nextCert, "ai-cert", func(x *models.CertificationItem) *string { return &x.ID })
	recordSectionSummary(addSummary, "Certifications", certAdded, certUpdated)
	dst.Certifications = db.NewJSON(nextCert)

	if len(summary) == 0 {
		summary = []string{"Profile already up to date"}
	}
	return mode, summary
}

func nonEmptyOptString(ptr *string) (string, bool) {
	if ptr == nil {
		return "", false
	}
	trimmed := strings.TrimSpace(*ptr)
	return trimmed, trimmed != ""
}

func recordSectionSummary(add func(string), label string, added, updated int) {
	if added > 0 {
		add(fmt.Sprintf("+%d %s", added, label))
	}
	if updated > 0 {
		add(fmt.Sprintf("Updated %s", label))
	}
}

func enrichWorkExperience(dst *models.WorkExperience, inc models.WorkExperience) bool {
	changed := false
	if p := strings.TrimSpace(inc.Period); p != "" && p != dst.Period {
		dst.Period = p
		changed = true
	}
	if loc, ok := nonEmptyOptString(inc.Location); ok && (dst.Location == nil || *dst.Location != loc) {
		dst.Location = &loc
		changed = true
	}
	mergedHighlights := dedupeStrings(dst.Highlights, inc.Highlights)
	if len(mergedHighlights) != len(dst.Highlights) {
		dst.Highlights = mergedHighlights
		changed = true
	}
	return changed
}

func enrichProjectItem(dst *models.ProjectItem, inc models.ProjectItem) bool {
	changed := false
	if r := strings.TrimSpace(inc.Role); r != "" && r != dst.Role {
		dst.Role = r
		changed = true
	}
	if p := strings.TrimSpace(inc.Period); p != "" && p != dst.Period {
		dst.Period = p
		changed = true
	}
	if ov, ok := nonEmptyOptString(inc.Overview); ok && (dst.Overview == nil || *dst.Overview != ov) {
		dst.Overview = &ov
		changed = true
	}
	if urlVal, ok := nonEmptyOptString(inc.URL); ok && (dst.URL == nil || *dst.URL != urlVal) {
		dst.URL = &urlVal
		changed = true
	}
	if mergedTech := dedupeStrings(dst.TechStack, inc.TechStack); len(mergedTech) != len(dst.TechStack) {
		dst.TechStack = mergedTech
		changed = true
	}
	if mergedHighlights := dedupeStrings(dst.Highlights, inc.Highlights); len(mergedHighlights) != len(dst.Highlights) {
		dst.Highlights = mergedHighlights
		changed = true
	}
	return changed
}

func enrichOrganizationItem(dst *models.OrganizationItem, inc models.OrganizationItem) bool {
	changed := false
	if p := strings.TrimSpace(inc.Period); p != "" && p != dst.Period {
		dst.Period = p
		changed = true
	}
	if d := strings.TrimSpace(inc.Description); d != "" && d != dst.Description {
		dst.Description = d
		changed = true
	}
	if merged := dedupeStrings(dst.Highlights, inc.Highlights); len(merged) != len(dst.Highlights) {
		dst.Highlights = merged
		changed = true
	}
	return changed
}

func enrichEducationItem(dst *models.EducationItem, inc models.EducationItem) bool {
	changed := false
	if f, ok := nonEmptyOptString(inc.Field); ok && (dst.Field == nil || *dst.Field != f) {
		dst.Field = &f
		changed = true
	}
	if y := strings.TrimSpace(inc.Year); y != "" && y != dst.Year {
		dst.Year = y
		changed = true
	}
	if g, ok := nonEmptyOptString(inc.GPA); ok && (dst.GPA == nil || *dst.GPA != g) {
		dst.GPA = &g
		changed = true
	}
	if merged := dedupeStrings(dst.Highlights, inc.Highlights); len(merged) != len(dst.Highlights) {
		dst.Highlights = merged
		changed = true
	}
	return changed
}

func enrichCertificationItem(dst *models.CertificationItem, inc models.CertificationItem) bool {
	changed := false
	if d := strings.TrimSpace(inc.IssueDate); d != "" && d != dst.IssueDate {
		dst.IssueDate = d
		changed = true
	}
	if u, ok := nonEmptyOptString(inc.CredentialURL); ok && (dst.CredentialURL == nil || *dst.CredentialURL != u) {
		dst.CredentialURL = &u
		changed = true
	}
	return changed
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

func upsertMergedItems[T any](
	existing, incoming []T,
	keyFn func(T) string,
	enrichFn func(*T, T) bool,
) ([]T, int, int) {
	out := make([]T, 0, len(existing)+len(incoming))
	indexByKey := make(map[string]int, len(existing)+len(incoming))
	for _, item := range existing {
		indexByKey[keyFn(item)] = len(out)
		out = append(out, item)
	}

	added, updated := 0, 0
	for _, item := range incoming {
		key := keyFn(item)
		if key == "" || key == "|" {
			continue
		}
		if idx, exists := indexByKey[key]; exists {
			if enrichFn != nil && enrichFn(&out[idx], item) {
				updated++
			}
			continue
		}
		indexByKey[key] = len(out)
		out = append(out, item)
		added++
	}
	return out, added, updated
}

func ensureUniqueItemIDs[T any](items []T, prefix string, idPtr func(*T) *string) {
	seen := make(map[string]struct{}, len(items))
	nextSeq := 1
	for i := range items {
		p := idPtr(&items[i])
		id := strings.TrimSpace(*p)
		if id != "" {
			if _, dup := seen[id]; !dup {
				seen[id] = struct{}{}
				*p = id
				continue
			}
		}
		for {
			candidate := fmt.Sprintf("%s-%d", prefix, nextSeq)
			nextSeq++
			if _, dup := seen[candidate]; !dup {
				seen[candidate] = struct{}{}
				*p = candidate
				break
			}
		}
	}
}
