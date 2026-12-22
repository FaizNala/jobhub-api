package actions

import (
	"cmp"
	"context"
	"fmt"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/app/ats"
	"app/app/scraper"
	"app/models"
)

// GetOrBuildCandidateProfile returns the global profile hydrated with the user's primary CV document (compatibility facade).
func GetOrBuildCandidateProfile(ctx context.Context, user *models.User) (*models.CandidateProfile, error) {
	profile, err := model.Query[models.CandidateProfile]().
		WhereEq("user_id", user.ID).
		First(ctx)
	if db.IsNotFound(err) {
		contact := db.NewJSON(models.ContactInfo{
			Email: user.Email,
		})
		prefs := db.NewJSON(models.JobPreferences{
			TargetRoles:     []string{},
			WorkModels:      []string{},
			TargetLocations: []string{},
		})
		profile = models.CandidateProfile{
			UserID:      user.ID,
			FullName:    user.Name,
			Contact:     &contact,
			Preferences: &prefs,
		}
	} else if err != nil {
		return nil, fmt.Errorf("load candidate profile: %w", err)
	}

	primaryDoc, docErr := findPrimaryCVDocument(ctx, user.ID)
	if docErr != nil {
		return nil, docErr
	}
	return hydrateProfileWithCVDocument(&profile, primaryDoc), nil
}

func hydrateProfileWithCVDocument(base *models.CandidateProfile, doc *models.CVDocument) *models.CandidateProfile {
	out := *base
	if doc == nil {
		out.Headline = ""
		out.Summary = ""
		out.Skills = db.NewJSON([]string{})
		out.HardSkills = db.NewJSON([]string{})
		out.SoftSkills = db.NewJSON([]string{})
		out.Experiences = db.NewJSON([]models.WorkExperience{})
		out.Projects = db.NewJSON([]models.ProjectItem{})
		out.Organizations = db.NewJSON([]models.OrganizationItem{})
		out.Education = db.NewJSON([]models.EducationItem{})
		out.Certifications = db.NewJSON([]models.CertificationItem{})
		return &out
	}

	out.Headline = doc.Headline
	out.Summary = doc.Summary
	out.Skills = db.NewJSON(nonNilSlice(doc.Skills.V))
	out.HardSkills = db.NewJSON(nonNilSlice(doc.HardSkills.V))
	out.SoftSkills = db.NewJSON(nonNilSlice(doc.SoftSkills.V))
	out.Experiences = db.NewJSON(nonNilSlice(doc.Experiences.V))
	out.Projects = db.NewJSON(nonNilSlice(doc.Projects.V))
	out.Organizations = db.NewJSON(nonNilSlice(doc.Organizations.V))
	out.Education = db.NewJSON(nonNilSlice(doc.Education.V))
	out.Certifications = db.NewJSON(nonNilSlice(doc.Certifications.V))
	return &out
}

// SaveCandidateProfile persists global identity/preferences to candidate_profiles and CV sections to the primary cv_document.
func SaveCandidateProfile(ctx context.Context, user *models.User, apply func(*models.CandidateProfile)) (*models.CandidateProfile, error) {
	var saved *models.CandidateProfile
	err := db.TransactionWithAttempts(ctx, 3, func(tx context.Context) error {
		hydrated, baseErr := GetOrBuildCandidateProfile(tx, user)
		if baseErr != nil {
			return baseErr
		}
		apply(hydrated)
		normalizeProfileSalaryPreferences(hydrated)

		globalRow, lookupErr := model.Query[models.CandidateProfile]().
			WhereEq("user_id", user.ID).
			LockForUpdate().
			First(tx)
		if db.IsNotFound(lookupErr) {
			globalRow = models.CandidateProfile{
				UserID:      user.ID,
				FullName:    hydrated.FullName,
				Location:    hydrated.Location,
				Contact:     hydrated.Contact,
				Preferences: hydrated.Preferences,
			}
			if createErr := model.Create(tx, &globalRow); createErr != nil {
				return fmt.Errorf("create candidate profile: %w", createErr)
			}
		} else if lookupErr != nil {
			return fmt.Errorf("lookup candidate profile: %w", lookupErr)
		} else {
			globalRow.FullName = hydrated.FullName
			globalRow.Location = hydrated.Location
			globalRow.Contact = hydrated.Contact
			globalRow.Preferences = hydrated.Preferences
			if saveErr := model.Save(tx, &globalRow); saveErr != nil {
				return fmt.Errorf("save candidate profile: %w", saveErr)
			}
		}

		primaryDoc, docErr := findPrimaryCVDocument(tx, user.ID)
		if docErr != nil {
			return docErr
		}
		if primaryDoc == nil {
			targetRole := ""
			if globalRow.Preferences != nil && len(globalRow.Preferences.V.TargetRoles) > 0 {
				targetRole = strings.TrimSpace(globalRow.Preferences.V.TargetRoles[0])
			}
			title := cmp.Or(targetRole, "Primary CV")
			newDoc := models.CVDocument{
				UserID:            user.ID,
				Kind:              models.CVKindBase,
				Title:             title,
				TargetRole:        targetRole,
				IsPrimary:         true,
				IncludeInMatching: true,
				TemplateID:        models.TemplateClassicATS,
				Version:           1,
				Headline:          hydrated.Headline,
				Summary:           hydrated.Summary,
				Skills:            db.NewJSON(nonNilSlice(hydrated.Skills.V)),
				HardSkills:        db.NewJSON(nonNilSlice(hydrated.HardSkills.V)),
				SoftSkills:        db.NewJSON(nonNilSlice(hydrated.SoftSkills.V)),
				Experiences:       db.NewJSON(nonNilSlice(hydrated.Experiences.V)),
				Projects:          db.NewJSON(nonNilSlice(hydrated.Projects.V)),
				Organizations:     db.NewJSON(nonNilSlice(hydrated.Organizations.V)),
				Education:         db.NewJSON(nonNilSlice(hydrated.Education.V)),
				Certifications:    db.NewJSON(nonNilSlice(hydrated.Certifications.V)),
			}
			if createErr := model.Create(tx, &newDoc); createErr != nil {
				return fmt.Errorf("create primary cv document: %w", createErr)
			}
			primaryDoc = &newDoc
		} else {
			updates := db.Values{
				"headline":       hydrated.Headline,
				"summary":        hydrated.Summary,
				"skills":         db.NewJSON(nonNilSlice(hydrated.Skills.V)),
				"hard_skills":    db.NewJSON(nonNilSlice(hydrated.HardSkills.V)),
				"soft_skills":    db.NewJSON(nonNilSlice(hydrated.SoftSkills.V)),
				"experiences":    db.NewJSON(nonNilSlice(hydrated.Experiences.V)),
				"projects":       db.NewJSON(nonNilSlice(hydrated.Projects.V)),
				"organizations":  db.NewJSON(nonNilSlice(hydrated.Organizations.V)),
				"education":      db.NewJSON(nonNilSlice(hydrated.Education.V)),
				"certifications": db.NewJSON(nonNilSlice(hydrated.Certifications.V)),
				"version":        primaryDoc.Version + 1,
			}
			if strings.TrimSpace(primaryDoc.TargetRole) == "" && globalRow.Preferences != nil && len(globalRow.Preferences.V.TargetRoles) > 0 {
				updates["target_role"] = strings.TrimSpace(globalRow.Preferences.V.TargetRoles[0])
			}
			if updErr := model.Update(tx, primaryDoc, updates); updErr != nil {
				return fmt.Errorf("update primary cv document: %w", updErr)
			}
		}

		saved = hydrateProfileWithCVDocument(&globalRow, primaryDoc)
		return nil
	})
	if err != nil {
		return nil, err
	}

	enqueueProfileScrapeDemand(ctx, saved)
	return saved, nil
}

func normalizeProfileSalaryPreferences(p *models.CandidateProfile) {
	if p == nil || p.Preferences == nil {
		return
	}
	prefs := p.Preferences.V
	if prefs.SalaryMin == nil && strings.TrimSpace(prefs.MinCompensation) != "" {
		parsed := scraper.ParseSalary(prefs.MinCompensation, "")
		if parsed.Min != nil {
			prefs.SalaryMin = parsed.Min
			if parsed.Currency != nil && prefs.SalaryCurrency == "" {
				prefs.SalaryCurrency = *parsed.Currency
			}
			if parsed.Period != nil && prefs.SalaryPeriod == "" {
				prefs.SalaryPeriod = *parsed.Period
			}
			p.Preferences.V = prefs
		}
	}
}

func enqueueProfileScrapeDemand(ctx context.Context, p *models.CandidateProfile) {
	if p == nil || p.Preferences == nil {
		return
	}
	prefs := p.Preferences.V
	workplace := ""
	if len(prefs.WorkModels) == 1 {
		workplace = prefs.WorkModels[0]
	}
	loc := p.Location
	if len(prefs.TargetLocations) > 0 {
		loc = prefs.TargetLocations[0]
	}

	enqueued := 0
	for _, role := range prefs.TargetRoles {
		if strings.TrimSpace(role) == "" {
			continue
		}
		_ = RecordScrapeDemand(ctx, ScrapeDemandInput{
			Query:         role,
			Location:      loc,
			WorkplaceType: workplace,
			Category:      scraper.InferCategory("", role, ""),
		})
		enqueued++
		if enqueued >= 2 {
			break
		}
	}
}

func CalculateATSForUser(ctx context.Context, user *models.User, vacancyID int64, customRequirements []string) (ats.MatchResult, error) {
	return CalculateATSForDocument(ctx, user, vacancyID, 0, customRequirements)
}

func CalculateATSForDocument(ctx context.Context, user *models.User, vacancyID int64, cvDocumentID int64, customRequirements []string) (ats.MatchResult, error) {
	var candidate ats.CandidateSnapshot
	if cvDocumentID > 0 {
		doc, err := FindOwnedCVDocument(ctx, user, cvDocumentID)
		if err != nil {
			return ats.MatchResult{}, err
		}
		candidate = cvDocumentToSnapshot(&doc, nil)
	} else {
		profile, err := GetOrBuildCandidateProfile(ctx, user)
		if err != nil {
			return ats.MatchResult{}, err
		}
		candidate = profileToSnapshot(profile)
	}

	vacancySnap := ats.VacancySnapshot{
		Requirements: customRequirements,
	}
	if vacancyID > 0 {
		vacancy, findErr := model.Find[models.Vacancy](ctx, vacancyID)
		if findErr != nil {
			return ats.MatchResult{}, findErr
		}
		vacancySnap = vacancyToSnapshot(&vacancy)
		if len(customRequirements) > 0 {
			vacancySnap.Requirements = append(vacancySnap.Requirements, customRequirements...)
		}
	}

	return ats.ScoreMatch(candidate, vacancySnap), nil
}

func cvDocumentToSnapshot(doc *models.CVDocument, fallbackTargetRoles []string) ats.CandidateSnapshot {
	highlights := make([]string, 0)
	for _, exp := range doc.Experiences.V {
		highlights = append(highlights, exp.Highlights...)
	}
	targetRoles := fallbackTargetRoles
	if strings.TrimSpace(doc.TargetRole) != "" {
		targetRoles = append([]string{strings.TrimSpace(doc.TargetRole)}, fallbackTargetRoles...)
	}
	return ats.CandidateSnapshot{
		Headline:            doc.Headline,
		Summary:             doc.Summary,
		Skills:              doc.Skills.V,
		HardSkills:          doc.HardSkills.V,
		SoftSkills:          doc.SoftSkills.V,
		TargetRoles:         targetRoles,
		ExperienceHighlight: highlights,
	}
}

func profileToSnapshot(p *models.CandidateProfile) ats.CandidateSnapshot {
	highlights := make([]string, 0)
	for _, exp := range p.Experiences.V {
		highlights = append(highlights, exp.Highlights...)
	}
	var targetRoles []string
	if p.Preferences != nil {
		targetRoles = p.Preferences.V.TargetRoles
	}

	return ats.CandidateSnapshot{
		Headline:            p.Headline,
		Summary:             p.Summary,
		Skills:              p.Skills.V,
		HardSkills:          p.HardSkills.V,
		SoftSkills:          p.SoftSkills.V,
		TargetRoles:         targetRoles,
		ExperienceHighlight: highlights,
	}
}

func vacancyToSnapshot(v *models.Vacancy) ats.VacancySnapshot {
	desc := ""
	if v.Description != nil {
		desc = *v.Description
	}
	return ats.VacancySnapshot{
		Title:        v.Title,
		Company:      v.Company,
		Tags:         v.Tags.V,
		Requirements: v.Requirements.V,
		Description:  desc,
	}
}
