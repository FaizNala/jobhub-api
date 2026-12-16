package actions

import (
	"context"
	"fmt"
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/app/ats"
	"app/app/scraper"
	"app/models"
)

func GetOrBuildCandidateProfile(ctx context.Context, user *models.User) (*models.CandidateProfile, error) {
	profile, err := model.Query[models.CandidateProfile]().
		WhereEq("user_id", user.ID).
		First(ctx)
	if err == nil {
		return &profile, nil
	}
	if !db.IsNotFound(err) {
		return nil, fmt.Errorf("load candidate profile: %w", err)
	}

	contact := db.NewJSON(models.ContactInfo{
		Email: user.Email,
	})
	prefs := db.NewJSON(models.JobPreferences{
		TargetRoles:     []string{},
		WorkModels:      []string{},
		TargetLocations: []string{},
	})

	return &models.CandidateProfile{
		UserID:         user.ID,
		FullName:       user.Name,
		Contact:        &contact,
		Preferences:    &prefs,
		Skills:         db.NewJSON([]string{}),
		HardSkills:     db.NewJSON([]string{}),
		SoftSkills:     db.NewJSON([]string{}),
		Experiences:    db.NewJSON([]models.WorkExperience{}),
		Projects:       db.NewJSON([]models.ProjectItem{}),
		Organizations:  db.NewJSON([]models.OrganizationItem{}),
		Education:      db.NewJSON([]models.EducationItem{}),
		Certifications: db.NewJSON([]models.CertificationItem{}),
	}, nil
}

func SaveCandidateProfile(ctx context.Context, user *models.User, apply func(*models.CandidateProfile)) (*models.CandidateProfile, error) {
	profile, err := model.Query[models.CandidateProfile]().
		WhereEq("user_id", user.ID).
		First(ctx)
	if err != nil && !db.IsNotFound(err) {
		return nil, fmt.Errorf("lookup candidate profile: %w", err)
	}

	if db.IsNotFound(err) {
		baseline, baseErr := GetOrBuildCandidateProfile(ctx, user)
		if baseErr != nil {
			return nil, baseErr
		}
		apply(baseline)
		normalizeProfileSalaryPreferences(baseline)
		if createErr := model.Create(ctx, baseline); createErr != nil {
			return nil, fmt.Errorf("create candidate profile: %w", createErr)
		}
		enqueueProfileScrapeDemand(ctx, baseline)
		return baseline, nil
	}

	apply(&profile)
	normalizeProfileSalaryPreferences(&profile)
	if saveErr := model.Save(ctx, &profile); saveErr != nil {
		return nil, fmt.Errorf("save candidate profile: %w", saveErr)
	}

	enqueueProfileScrapeDemand(ctx, &profile)
	return &profile, nil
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
	profile, err := GetOrBuildCandidateProfile(ctx, user)
	if err != nil {
		return ats.MatchResult{}, err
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

	return ats.ScoreMatch(profileToSnapshot(profile), vacancySnap), nil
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
