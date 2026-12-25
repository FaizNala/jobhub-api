package actions

import (
	"cmp"
	"fmt"
	"slices"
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
	highlightsMode := strings.ToLower(strings.TrimSpace(patch.HighlightsMode))
	if highlightsMode != "replace" && highlightsMode != "append" {
		highlightsMode = ""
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
			nextExp := dedupeSlice(patch.Experiences, experienceKey, func(x *models.WorkExperience) {
				x.Highlights = dedupeStrings(nil, x.Highlights)
			})
			ensureUniqueItemIDs(nextExp, "ai-exp", func(x *models.WorkExperience) *string { return &x.ID })
			dst.Experiences = db.NewJSON(nextExp)
			addSummary(fmt.Sprintf("%d Experiences", len(nextExp)))
		}
		if len(patch.Projects) > 0 {
			nextProj := dedupeSlice(patch.Projects, projectKey, func(x *models.ProjectItem) {
				x.TechStack = dedupeStrings(nil, x.TechStack)
				x.Highlights = dedupeStrings(nil, x.Highlights)
			})
			ensureUniqueItemIDs(nextProj, "ai-proj", func(x *models.ProjectItem) *string { return &x.ID })
			dst.Projects = db.NewJSON(nextProj)
			addSummary(fmt.Sprintf("%d Projects", len(nextProj)))
		}
		if len(patch.Organizations) > 0 {
			nextOrg := dedupeSlice(patch.Organizations, organizationKey, func(x *models.OrganizationItem) {
				x.Highlights = dedupeStrings(nil, x.Highlights)
			})
			ensureUniqueItemIDs(nextOrg, "ai-org", func(x *models.OrganizationItem) *string { return &x.ID })
			dst.Organizations = db.NewJSON(nextOrg)
			addSummary(fmt.Sprintf("%d Organizations", len(nextOrg)))
		}
		if len(patch.Education) > 0 {
			nextEdu := dedupeSlice(patch.Education, educationKey, func(x *models.EducationItem) {
				x.Highlights = dedupeStrings(nil, x.Highlights)
			})
			ensureUniqueItemIDs(nextEdu, "ai-edu", func(x *models.EducationItem) *string { return &x.ID })
			dst.Education = db.NewJSON(nextEdu)
			addSummary(fmt.Sprintf("%d Education", len(nextEdu)))
		}
		if len(patch.Certifications) > 0 {
			nextCert := dedupeSlice(patch.Certifications, certificationKey, nil)
			ensureUniqueItemIDs(nextCert, "ai-cert", func(x *models.CertificationItem) *string { return &x.ID })
			dst.Certifications = db.NewJSON(nextCert)
			addSummary(fmt.Sprintf("%d Certifications", len(nextCert)))
		}
		return mode, summary
	}

	// Merge mode updates provided scalar/contact fields and matches existing entries by ID,
	// exact normalized key, or unambiguous fallback key before appending a new item.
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
		func(x models.WorkExperience) string { return x.ID },
		experienceKey,
		experienceFallbackKey,
		func(a, b models.WorkExperience) bool {
			return normBaseTitle(a.Company) == normBaseTitle(b.Company) ||
				(normPeriodKey(a.Period) != "" && normPeriodKey(a.Period) == normPeriodKey(b.Period))
		},
		func(d *models.WorkExperience, inc models.WorkExperience) bool {
			return enrichWorkExperience(d, inc, highlightsMode)
		},
	)
	ensureUniqueItemIDs(nextExp, "ai-exp", func(x *models.WorkExperience) *string { return &x.ID })
	recordSectionSummary(addSummary, "Experiences", expAdded, expUpdated)
	dst.Experiences = db.NewJSON(nextExp)

	nextProj, projAdded, projUpdated := upsertMergedItems(
		dst.Projects.V,
		patch.Projects,
		func(x models.ProjectItem) string { return x.ID },
		projectKey,
		projectFallbackKey,
		func(a, b models.ProjectItem) bool {
			return normBaseTitle(a.Name) == normBaseTitle(b.Name) ||
				(normPeriodKey(a.Period) != "" && normPeriodKey(a.Period) == normPeriodKey(b.Period))
		},
		func(d *models.ProjectItem, inc models.ProjectItem) bool {
			return enrichProjectItem(d, inc, highlightsMode)
		},
	)
	ensureUniqueItemIDs(nextProj, "ai-proj", func(x *models.ProjectItem) *string { return &x.ID })
	recordSectionSummary(addSummary, "Projects", projAdded, projUpdated)
	dst.Projects = db.NewJSON(nextProj)

	nextOrg, orgAdded, orgUpdated := upsertMergedItems(
		dst.Organizations.V,
		patch.Organizations,
		func(x models.OrganizationItem) string { return x.ID },
		organizationKey,
		organizationFallbackKey,
		func(a, b models.OrganizationItem) bool {
			return normBaseTitle(a.Organization) == normBaseTitle(b.Organization) ||
				(normPeriodKey(a.Period) != "" && normPeriodKey(a.Period) == normPeriodKey(b.Period))
		},
		func(d *models.OrganizationItem, inc models.OrganizationItem) bool {
			return enrichOrganizationItem(d, inc, highlightsMode)
		},
	)
	ensureUniqueItemIDs(nextOrg, "ai-org", func(x *models.OrganizationItem) *string { return &x.ID })
	recordSectionSummary(addSummary, "Organizations", orgAdded, orgUpdated)
	dst.Organizations = db.NewJSON(nextOrg)

	nextEdu, eduAdded, eduUpdated := upsertMergedItems(
		dst.Education.V,
		patch.Education,
		func(x models.EducationItem) string { return x.ID },
		educationKey,
		educationFallbackKey,
		func(a, b models.EducationItem) bool {
			return normBaseTitle(a.School) == normBaseTitle(b.School) ||
				(normPeriodKey(a.Year) != "" && normPeriodKey(a.Year) == normPeriodKey(b.Year))
		},
		func(d *models.EducationItem, inc models.EducationItem) bool {
			return enrichEducationItem(d, inc, highlightsMode)
		},
	)
	ensureUniqueItemIDs(nextEdu, "ai-edu", func(x *models.EducationItem) *string { return &x.ID })
	recordSectionSummary(addSummary, "Education", eduAdded, eduUpdated)
	dst.Education = db.NewJSON(nextEdu)

	nextCert, certAdded, certUpdated := upsertMergedItems(
		dst.Certifications.V,
		patch.Certifications,
		func(x models.CertificationItem) string { return x.ID },
		certificationKey,
		certificationFallbackKey,
		func(a, b models.CertificationItem) bool {
			return normBaseTitle(a.Name) == normBaseTitle(b.Name) ||
				(normPeriodKey(a.IssueDate) != "" && normPeriodKey(a.IssueDate) == normPeriodKey(b.IssueDate))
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

func normKeyToken(s string) string {
	return strings.ToLower(strings.Join(strings.Fields(strings.TrimSpace(s)), " "))
}

func normBaseTitle(s string) string {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return ""
	}
	for _, sep := range []string{" - ", " \u2013 ", " \u2014 ", ": ", " ("} {
		if idx := strings.Index(trimmed, sep); idx > 0 {
			trimmed = trimmed[:idx]
		}
	}
	return normKeyToken(trimmed)
}

func normPeriodKey(s string) string {
	replacer := strings.NewReplacer("\u2013", "-", "\u2014", "-")
	return normKeyToken(replacer.Replace(s))
}

func experienceKey(x models.WorkExperience) string {
	r, c := normKeyToken(x.Role), normKeyToken(x.Company)
	if r == "" && c == "" {
		return ""
	}
	return r + "|" + c
}

func experienceFallbackKey(x models.WorkExperience) string {
	c, p := normBaseTitle(x.Company), normPeriodKey(x.Period)
	if c == "" || p == "" {
		return ""
	}
	return c + "|" + p
}

func projectKey(x models.ProjectItem) string {
	return normKeyToken(x.Name)
}

func projectFallbackKey(x models.ProjectItem) string {
	base, p := normBaseTitle(x.Name), normPeriodKey(x.Period)
	if base == "" || p == "" {
		return ""
	}
	return base + "|" + p
}

func organizationKey(x models.OrganizationItem) string {
	o, r := normKeyToken(x.Organization), normKeyToken(x.Role)
	if o == "" && r == "" {
		return ""
	}
	return o + "|" + r
}

func organizationFallbackKey(x models.OrganizationItem) string {
	o, p := normBaseTitle(x.Organization), normPeriodKey(x.Period)
	if o == "" || p == "" {
		return ""
	}
	return o + "|" + p
}

func educationKey(x models.EducationItem) string {
	s, d := normKeyToken(x.School), normKeyToken(x.Degree)
	if s == "" && d == "" {
		return ""
	}
	return s + "|" + d
}

func educationFallbackKey(x models.EducationItem) string {
	s, y := normBaseTitle(x.School), normPeriodKey(x.Year)
	if s == "" || y == "" {
		return ""
	}
	return s + "|" + y
}

func certificationKey(x models.CertificationItem) string {
	n, iss := normKeyToken(x.Name), normKeyToken(x.Issuer)
	if n == "" && iss == "" {
		return ""
	}
	return n + "|" + iss
}

func certificationFallbackKey(x models.CertificationItem) string {
	base, d := normBaseTitle(x.Name), normPeriodKey(x.IssueDate)
	if base == "" || d == "" {
		return ""
	}
	return base + "|" + d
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

// mergeHighlights prevents ID+EN or rewritten bullet stacking: explicit "replace" always replaces,
// explicit "append" always appends, and omitted mode replaces when incoming covers at least as many bullets.
func mergeHighlights(dst, inc []string, highlightsMode string) ([]string, bool) {
	cleanInc := dedupeStrings(nil, inc)
	if len(cleanInc) == 0 {
		cleanDst := dedupeStrings(nil, dst)
		return cleanDst, !slices.Equal(cleanDst, dst)
	}
	var next []string
	switch highlightsMode {
	case "replace":
		next = cleanInc
	case "append":
		next = dedupeStrings(dst, cleanInc)
	default:
		if len(cleanInc) >= len(dedupeStrings(nil, dst)) {
			next = cleanInc
		} else {
			next = dedupeStrings(dst, cleanInc)
		}
	}
	return next, !slices.Equal(next, dst)
}

func enrichWorkExperience(dst *models.WorkExperience, inc models.WorkExperience, highlightsMode string) bool {
	changed := false
	if r := strings.TrimSpace(inc.Role); r != "" && r != dst.Role {
		dst.Role = r
		changed = true
	}
	if c := strings.TrimSpace(inc.Company); c != "" && c != dst.Company {
		dst.Company = c
		changed = true
	}
	if p := strings.TrimSpace(inc.Period); p != "" && p != dst.Period {
		dst.Period = p
		changed = true
	}
	if loc, ok := nonEmptyOptString(inc.Location); ok && (dst.Location == nil || *dst.Location != loc) {
		dst.Location = &loc
		changed = true
	}
	if nextHighlights, hChanged := mergeHighlights(dst.Highlights, inc.Highlights, highlightsMode); hChanged {
		dst.Highlights = nextHighlights
		changed = true
	}
	return changed
}

func enrichProjectItem(dst *models.ProjectItem, inc models.ProjectItem, highlightsMode string) bool {
	changed := false
	if n := strings.TrimSpace(inc.Name); n != "" && n != dst.Name {
		dst.Name = n
		changed = true
	}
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
	if nextHighlights, hChanged := mergeHighlights(dst.Highlights, inc.Highlights, highlightsMode); hChanged {
		dst.Highlights = nextHighlights
		changed = true
	}
	return changed
}

func enrichOrganizationItem(dst *models.OrganizationItem, inc models.OrganizationItem, highlightsMode string) bool {
	changed := false
	if o := strings.TrimSpace(inc.Organization); o != "" && o != dst.Organization {
		dst.Organization = o
		changed = true
	}
	if r := strings.TrimSpace(inc.Role); r != "" && r != dst.Role {
		dst.Role = r
		changed = true
	}
	if p := strings.TrimSpace(inc.Period); p != "" && p != dst.Period {
		dst.Period = p
		changed = true
	}
	if d := strings.TrimSpace(inc.Description); d != "" && d != dst.Description {
		dst.Description = d
		changed = true
	}
	if nextHighlights, hChanged := mergeHighlights(dst.Highlights, inc.Highlights, highlightsMode); hChanged {
		dst.Highlights = nextHighlights
		changed = true
	}
	return changed
}

func enrichEducationItem(dst *models.EducationItem, inc models.EducationItem, highlightsMode string) bool {
	changed := false
	if s := strings.TrimSpace(inc.School); s != "" && s != dst.School {
		dst.School = s
		changed = true
	}
	if d := strings.TrimSpace(inc.Degree); d != "" && d != dst.Degree {
		dst.Degree = d
		changed = true
	}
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
	if nextHighlights, hChanged := mergeHighlights(dst.Highlights, inc.Highlights, highlightsMode); hChanged {
		dst.Highlights = nextHighlights
		changed = true
	}
	return changed
}

func enrichCertificationItem(dst *models.CertificationItem, inc models.CertificationItem) bool {
	changed := false
	if n := strings.TrimSpace(inc.Name); n != "" && n != dst.Name {
		dst.Name = n
		changed = true
	}
	if iss := strings.TrimSpace(inc.Issuer); iss != "" && iss != dst.Issuer {
		dst.Issuer = iss
		changed = true
	}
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

func dedupeSlice[T any](items []T, keyFn func(T) string, cleanFn func(*T)) []T {
	out := make([]T, 0, len(items))
	seen := make(map[string]struct{}, len(items))
	for _, item := range items {
		if cleanFn != nil {
			cleanFn(&item)
		}
		key := keyFn(item)
		if key != "" {
			if _, dup := seen[key]; dup {
				continue
			}
			seen[key] = struct{}{}
		}
		out = append(out, item)
	}
	return out
}

func upsertMergedItems[T any](
	existing, incoming []T,
	idFn func(T) string,
	keyFn func(T) string,
	fallbackKeyFn func(T) string,
	idCompatibleFn func(T, T) bool,
	enrichFn func(*T, T) bool,
) ([]T, int, int) {
	out := make([]T, 0, len(existing)+len(incoming))
	indexByID := make(map[string]int, len(existing)+len(incoming))
	indexByKey := make(map[string]int, len(existing)+len(incoming))
	fallbackIdx := make(map[string]int, len(existing)+len(incoming))
	fallbackCount := make(map[string]int, len(existing)+len(incoming))

	registerItem := func(idx int, item T) {
		if id := strings.TrimSpace(idFn(item)); id != "" {
			indexByID[id] = idx
		}
		if key := keyFn(item); key != "" {
			indexByKey[key] = idx
		}
		if fallbackKeyFn != nil {
			if fk := fallbackKeyFn(item); fk != "" {
				fallbackCount[fk]++
				if fallbackCount[fk] == 1 {
					fallbackIdx[fk] = idx
				} else {
					delete(fallbackIdx, fk)
				}
			}
		}
	}

	for _, item := range existing {
		idx := len(out)
		out = append(out, item)
		registerItem(idx, item)
	}

	added, updated := 0, 0
	for _, item := range incoming {
		id := strings.TrimSpace(idFn(item))
		key := keyFn(item)
		fk := ""
		if fallbackKeyFn != nil {
			fk = fallbackKeyFn(item)
		}
		if id == "" && key == "" && fk == "" {
			continue
		}

		matchedIdx := -1
		if id != "" {
			if idx, ok := indexByID[id]; ok {
				if idCompatibleFn == nil || idCompatibleFn(out[idx], item) {
					matchedIdx = idx
				}
			}
		}
		if matchedIdx < 0 && key != "" {
			if idx, ok := indexByKey[key]; ok {
				matchedIdx = idx
			}
		}
		if matchedIdx < 0 && fk != "" {
			if idx, ok := fallbackIdx[fk]; ok {
				matchedIdx = idx
			}
		}

		if matchedIdx >= 0 {
			oldKey := keyFn(out[matchedIdx])
			if enrichFn != nil && enrichFn(&out[matchedIdx], item) {
				updated++
			}
			newKey := keyFn(out[matchedIdx])
			if newKey != oldKey && newKey != "" {
				delete(indexByKey, oldKey)
				indexByKey[newKey] = matchedIdx
			}
			continue
		}

		idx := len(out)
		out = append(out, item)
		registerItem(idx, item)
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
