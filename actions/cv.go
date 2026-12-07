package actions

import (
	"context"
	"fmt"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/app/ats"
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
		if createErr := model.Create(ctx, baseline); createErr != nil {
			return nil, fmt.Errorf("create candidate profile: %w", createErr)
		}
		return baseline, nil
	}

	apply(&profile)
	if saveErr := model.Save(ctx, &profile); saveErr != nil {
		return nil, fmt.Errorf("save candidate profile: %w", saveErr)
	}

	return &profile, nil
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

	return ats.CandidateSnapshot{
		Headline:            p.Headline,
		Summary:             p.Summary,
		Skills:              p.Skills.V,
		HardSkills:          p.HardSkills.V,
		SoftSkills:          p.SoftSkills.V,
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
