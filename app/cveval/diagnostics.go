package cveval

import (
	"fmt"
	"strings"
	"unicode"

	"app/models"
)

const RubricVersion = "cv_audit_v1"

type Issue struct {
	Code     string `json:"code"`
	Severity string `json:"severity"`
	Section  string `json:"section"`
	SourceID string `json:"source_id,omitempty"`
	Detail   string `json:"detail"`
}

type CVDiagnostics struct {
	RubricVersion      string  `json:"rubric_version"`
	DeterministicScore int     `json:"deterministic_score"`
	Issues             []Issue `json:"issues"`
	CleanBulletRatio   float64 `json:"clean_bullet_ratio"`
	SkillEvidenceRatio float64 `json:"skill_evidence_ratio"`
	UnprovenSkillCount int     `json:"unproven_skill_count"`
	TotalBullets       int     `json:"total_bullets"`
	QuantifiedBullets  int     `json:"quantified_bullets"`
}

// AnalyzeCV runs strictly objective hygiene and structure checks without naive mixed-language
// or universal per-bullet quantification penalties.
func AnalyzeCV(profile *models.CandidateProfile, doc *models.CVDocument, atsScore int, hasVacancy bool) CVDiagnostics {
	v := resolveCVView(profile, doc)
	var issues []Issue

	if strings.TrimSpace(v.headline) == "" {
		issues = append(issues, Issue{
			Code:     "missing_headline",
			Severity: "high",
			Section:  "headline",
			Detail:   "Headline is empty.",
		})
	}
	if HasPlaceholder(v.headline) {
		issues = append(issues, Issue{
			Code:     "placeholder_leak",
			Severity: "high",
			Section:  "headline",
			Detail:   "Headline contains placeholder text.",
		})
	}

	summaryRunes := len([]rune(strings.TrimSpace(v.summary)))
	if summaryRunes == 0 {
		issues = append(issues, Issue{
			Code:     "missing_summary",
			Severity: "high",
			Section:  "summary",
			Detail:   "Summary is empty.",
		})
	} else if summaryRunes < 40 {
		issues = append(issues, Issue{
			Code:     "short_summary",
			Severity: "medium",
			Section:  "summary",
			Detail:   "Summary is shorter than 40 characters.",
		})
	} else if summaryRunes > 900 {
		issues = append(issues, Issue{
			Code:     "extreme_length",
			Severity: "low",
			Section:  "summary",
			Detail:   "Summary exceeds 900 characters.",
		})
	}
	if HasPlaceholder(v.summary) {
		issues = append(issues, Issue{
			Code:     "placeholder_leak",
			Severity: "high",
			Section:  "summary",
			Detail:   "Summary contains placeholder text.",
		})
	}

	hardSkills := v.hardSkills
	if len(hardSkills) == 0 {
		hardSkills = v.skills
	}
	if len(hardSkills) == 0 && len(v.softSkills) == 0 {
		issues = append(issues, Issue{
			Code:     "missing_skills",
			Severity: "high",
			Section:  "skills",
			Detail:   "No skills listed.",
		})
	}
	skillEvidenceRatio, unprovenSkills := computeSkillEvidence(hardSkills, v)
	if len(hardSkills) >= 4 && (len(unprovenSkills) >= 3 || skillEvidenceRatio < 0.65) {
		issues = append(issues, Issue{
			Code:     "unproven_skills",
			Severity: "medium",
			Section:  "skills",
			Detail:   fmt.Sprintf("%d listed hard skills lack evidence in experience, projects, or certifications.", len(unprovenSkills)),
		})
	}

	totalBullets := 0
	cleanBullets := 0
	quantifiedBullets := 0
	seenExact := make(map[string]string)

	checkHighlights := func(section, sourceID string, highlights []string) {
		if len(highlights) == 0 && section == "experience" {
			issues = append(issues, Issue{
				Code:     "empty_experience_bullets",
				Severity: "medium",
				Section:  section,
				SourceID: sourceID,
				Detail:   "Experience entry has no bullet highlights.",
			})
			return
		}
		var intraTokens []map[string]struct{}
		for i, raw := range highlights {
			trimmed := strings.TrimSpace(raw)
			if trimmed == "" {
				continue
			}
			totalBullets++
			bulletClean := true

			if HasPlaceholder(trimmed) || hasTrailingEllipsis(trimmed) {
				bulletClean = false
				issues = append(issues, Issue{
					Code:     "placeholder_leak",
					Severity: "high",
					Section:  section,
					SourceID: sourceID,
					Detail:   fmt.Sprintf("Bullet [%d] contains placeholder or truncated text.", i),
				})
			}

			if len([]rune(trimmed)) > 320 {
				bulletClean = false
				issues = append(issues, Issue{
					Code:     "extreme_length",
					Severity: "low",
					Section:  section,
					SourceID: sourceID,
					Detail:   fmt.Sprintf("Bullet [%d] exceeds 320 characters.", i),
				})
			}

			norm := normalizeBulletKey(trimmed)
			if norm != "" {
				if prevLoc, dup := seenExact[norm]; dup {
					bulletClean = false
					issues = append(issues, Issue{
						Code:     "duplicate_bullet",
						Severity: "medium",
						Section:  section,
						SourceID: sourceID,
						Detail:   fmt.Sprintf("Bullet [%d] duplicates %s.", i, prevLoc),
					})
				} else {
					seenExact[norm] = fmt.Sprintf("%s:%s[%d]", section, sourceID, i)
				}
			}

			// Detect near-duplicate stacking only within the same entry, never across separate employers.
			tokSet := bulletTokenSet(trimmed)
			for _, prev := range intraTokens {
				if jaccardSimilarity(tokSet, prev) >= 0.78 {
					bulletClean = false
					issues = append(issues, Issue{
						Code:     "duplicate_bullet",
						Severity: "medium",
						Section:  section,
						SourceID: sourceID,
						Detail:   fmt.Sprintf("Bullet [%d] heavily repeats another bullet in the same entry.", i),
					})
					break
				}
			}
			intraTokens = append(intraTokens, tokSet)

			if bulletHasQuantifiedSignal(trimmed) {
				quantifiedBullets++
			}
			if bulletClean {
				cleanBullets++
			}
		}
	}

	if len(v.experiences) == 0 && len(v.projects) == 0 {
		issues = append(issues, Issue{
			Code:     "missing_experience",
			Severity: "high",
			Section:  "experience",
			Detail:   "No work experience or project entries listed.",
		})
	} else if len(v.experiences) == 0 && len(v.projects) > 0 {
		issues = append(issues, Issue{
			Code:     "missing_work_experience",
			Severity: "medium",
			Section:  "experience",
			Detail:   "Projects are listed without formal work experience entries.",
		})
	}
	for i, e := range v.experiences {
		sid := entryID(e.ID, "exp", i)
		checkHighlights("experience", sid, e.Highlights)
	}
	for i, p := range v.projects {
		sid := entryID(p.ID, "proj", i)
		checkHighlights("project", sid, p.Highlights)
	}

	cleanRatio := 1.0
	if totalBullets > 0 {
		cleanRatio = float64(cleanBullets) / float64(totalBullets)
	} else {
		cleanRatio = 0.0
	}

	detScore := computeDeterministicScore(v, atsScore, hasVacancy, cleanRatio, skillEvidenceRatio, totalBullets, quantifiedBullets, issues)
	return CVDiagnostics{
		RubricVersion:      RubricVersion,
		DeterministicScore: detScore,
		Issues:             issues,
		CleanBulletRatio:   cleanRatio,
		SkillEvidenceRatio: skillEvidenceRatio,
		UnprovenSkillCount: len(unprovenSkills),
		TotalBullets:       totalBullets,
		QuantifiedBullets:  quantifiedBullets,
	}
}

func computeSkillEvidence(hardSkills []string, v cvView) (float64, []string) {
	if len(hardSkills) == 0 {
		return 0, nil
	}
	var b strings.Builder
	for _, e := range v.experiences {
		b.WriteString(e.Role + " " + strings.Join(e.Highlights, " ") + " ")
	}
	for _, p := range v.projects {
		b.WriteString(p.Name + " " + strings.Join(p.TechStack, " ") + " ")
		if p.Overview != nil {
			b.WriteString(*p.Overview + " ")
		}
		if p.Description != nil {
			b.WriteString(*p.Description + " ")
		}
		b.WriteString(strings.Join(p.Highlights, " ") + " ")
	}
	for _, o := range v.organizations {
		b.WriteString(o.Role + " " + o.Description + " " + strings.Join(o.Highlights, " ") + " ")
	}
	for _, c := range v.certifications {
		b.WriteString(c.Name + " " + c.Issuer + " ")
	}
	evidence := strings.ToLower(b.String())

	proven := 0
	var unproven []string
	seen := make(map[string]struct{}, len(hardSkills))
	for _, raw := range hardSkills {
		skill := strings.TrimSpace(raw)
		if skill == "" {
			continue
		}
		key := strings.ToLower(skill)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		if termPresentWithSynonyms(evidence, key) {
			proven++
		} else {
			unproven = append(unproven, skill)
		}
	}
	total := proven + len(unproven)
	if total == 0 {
		return 0, nil
	}
	return float64(proven) / float64(total), unproven
}

func computeDeterministicScore(
	v cvView,
	atsScore int,
	hasVacancy bool,
	cleanRatio float64,
	skillEvidenceRatio float64,
	totalBullets int,
	quantifiedBullets int,
	issues []Issue,
) int {
	// Continuous structure + hygiene score (0..100).
	structure := 0.0
	if strings.TrimSpace(v.fullName) != "" {
		structure += 6
	}
	if strings.TrimSpace(v.headline) != "" {
		structure += 8
	}
	if strings.TrimSpace(v.email) != "" {
		structure += 6
	}
	summaryRunes := len([]rune(strings.TrimSpace(v.summary)))
	switch {
	case summaryRunes >= 80 && summaryRunes <= 900:
		structure += 15
	case summaryRunes > 900:
		structure += 10
	case summaryRunes >= 40:
		structure += 10
	case summaryRunes > 0:
		structure += 5
	}
	hardCount := len(v.hardSkills)
	if hardCount == 0 {
		hardCount = len(v.skills)
	}
	if hardCount > 0 {
		skillListPts := 6.0
		if hardCount < 4 || len(v.softSkills) < 2 {
			skillListPts = 4.0
		}
		structure += skillListPts + 9.0*max(0.0, min(1.0, skillEvidenceRatio))
	} else if len(v.softSkills) >= 2 {
		structure += 5
	} else if len(v.softSkills) >= 1 {
		structure += 3
	}
	if len(v.education) > 0 {
		structure += 10
	}
	if len(v.projects) > 0 || len(v.organizations) > 0 || len(v.certifications) > 0 {
		structure += 10
	}
	// Continuous bullet cleanliness (0..22) plus mild optional impact bonus (0..8) so non-tech CVs stay fair.
	if totalBullets > 0 {
		bulletPts := 22 * cleanRatio
		impactRatio := float64(quantifiedBullets) / float64(totalBullets)
		if impactRatio > 1 {
			impactRatio = 1
		}
		bulletPts += 8 * impactRatio
		if len(v.experiences) == 0 {
			bulletPts = min(15.0, bulletPts*0.5)
		}
		structure += bulletPts
	}

	penalty := 0.0
	for _, iss := range issues {
		switch iss.Code {
		case "placeholder_leak":
			penalty += 6
		case "duplicate_bullet":
			penalty += 4
		case "empty_experience_bullets":
			penalty += 4
		case "extreme_length":
			penalty += 2
		case "short_summary":
			penalty += 3
		case "unproven_skills":
			penalty += 5
		}
	}
	if penalty > 30 {
		penalty = 30
	}
	hygieneScore := max(0.0, min(100.0, structure-penalty))

	if hasVacancy {
		clampedATS := float64(max(0, min(100, atsScore)))
		det := 0.85*clampedATS + 0.15*hygieneScore
		if clampedATS < 40 {
			det = min(det, clampedATS+12)
		}
		return int(min(100.0, max(0.0, det)) + 0.5)
	}
	return int(hygieneScore + 0.5)
}

func hasTrailingEllipsis(text string) bool {
	return strings.HasSuffix(text, "...") || strings.HasSuffix(text, "\u2026")
}

func normalizeBulletKey(raw string) string {
	return strings.ToLower(strings.Join(strings.Fields(strings.Trim(raw, " .,-;:")), " "))
}

func bulletTokenSet(text string) map[string]struct{} {
	words := strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	set := make(map[string]struct{}, len(words))
	for _, w := range words {
		if len([]rune(w)) >= 3 {
			set[w] = struct{}{}
		}
	}
	return set
}

func jaccardSimilarity(a, b map[string]struct{}) float64 {
	if len(a) < 4 || len(b) < 4 {
		return 0
	}
	inter := 0
	for k := range a {
		if _, ok := b[k]; ok {
			inter++
		}
	}
	union := len(a) + len(b) - inter
	if union == 0 {
		return 0
	}
	return float64(inter) / float64(union)
}

type cvView struct {
	fullName       string
	email          string
	location       string
	headline       string
	summary        string
	skills         []string
	hardSkills     []string
	softSkills     []string
	experiences    []models.WorkExperience
	projects       []models.ProjectItem
	organizations  []models.OrganizationItem
	education      []models.EducationItem
	certifications []models.CertificationItem
}

func resolveCVView(profile *models.CandidateProfile, doc *models.CVDocument) cvView {
	var v cvView
	if profile != nil {
		v.fullName = profile.FullName
		v.location = profile.Location
		if profile.Contact != nil {
			v.email = profile.Contact.V.Email
		}
		v.headline = profile.Headline
		v.summary = profile.Summary
		v.skills = profile.Skills.V
		v.hardSkills = profile.HardSkills.V
		v.softSkills = profile.SoftSkills.V
		v.experiences = profile.Experiences.V
		v.projects = profile.Projects.V
		v.organizations = profile.Organizations.V
		v.education = profile.Education.V
		v.certifications = profile.Certifications.V
	}
	if doc != nil {
		if doc.ContactOverride != nil {
			if doc.ContactOverride.V.Email != nil && strings.TrimSpace(*doc.ContactOverride.V.Email) != "" {
				v.email = strings.TrimSpace(*doc.ContactOverride.V.Email)
			}
			if doc.ContactOverride.V.Location != nil && strings.TrimSpace(*doc.ContactOverride.V.Location) != "" {
				v.location = strings.TrimSpace(*doc.ContactOverride.V.Location)
			}
		}
		v.headline = doc.Headline
		v.summary = doc.Summary
		v.skills = doc.Skills.V
		v.hardSkills = doc.HardSkills.V
		v.softSkills = doc.SoftSkills.V
		v.experiences = doc.Experiences.V
		v.projects = doc.Projects.V
		v.organizations = doc.Organizations.V
		v.education = doc.Education.V
		v.certifications = doc.Certifications.V
	}
	return v
}

func entryID(raw, prefix string, index int) string {
	if trimmed := strings.TrimSpace(raw); trimmed != "" {
		return trimmed
	}
	return fmt.Sprintf("%s-%d", prefix, index+1)
}
