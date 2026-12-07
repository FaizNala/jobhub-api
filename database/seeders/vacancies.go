package seeders

import (
	"context"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/models"
)

func seedVacancies(ctx context.Context) error {
	brandDark := "#121212"
	postedRecent := "2d ago"
	samples := []models.Vacancy{
		{
			Title:          "Senior React Native Engineer",
			Company:        "Uber",
			CompanyInitial: "U",
			Location:       "San Francisco, CA",
			WorkplaceType:  models.WorkplaceHybrid,
			EmploymentType: models.EmploymentFullTime,
			Salary:         "$145k - $175k/yr",
			Category:       "tech",
			Tags:           db.NewJSON([]string{"Mobile Core", "TypeScript", "React Native"}),
			CardVariant:    "uber",
			BrandColor:     &brandDark,
			IsFeatured:     true,
			InterviewStages: db.NewJSON([]models.InterviewStage{
				{StageNumber: 1, Title: "Resume & Portfolio Review", Description: "Review focusing on React Native & Expo production apps.", ColorVariant: "lime"},
				{StageNumber: 2, Title: "Recruiter Screening Call", Description: "Discussion on role alignment and compensation expectations.", ColorVariant: "lime"},
				{StageNumber: 3, Title: "Architecture & System Design", Description: "Mobile offline-first syncing and performance profiling.", ColorVariant: "lime"},
			}),
			Requirements:   db.NewJSON([]string{"React Native", "TypeScript", "Mobile Architecture"}),
			PostedAt:       &postedRecent,
			SourceProvider: "seed",
			ExternalID:     ptrString("seed-uber-rn"),
			IsActive:       true,
		},
		{
			Title:          "Mobile Solutions Architect",
			Company:        "Amazon",
			CompanyInitial: "A",
			Location:       "Seattle, WA",
			WorkplaceType:  models.WorkplaceOnSite,
			EmploymentType: models.EmploymentFullTime,
			Salary:         "$180k - $210k/yr",
			Category:       "tech",
			Tags:           db.NewJSON([]string{"Staff L6", "AWS Cloud", "System Design"}),
			CardVariant:    "amazon",
			BrandColor:     &brandDark,
			IsFeatured:     true,
			InterviewStages: db.NewJSON([]models.InterviewStage{
				{StageNumber: 1, Title: "Resume Screen", Description: "Validation of distributed systems leadership.", ColorVariant: "lime"},
				{StageNumber: 2, Title: "System Design & Bar Raiser", Description: "High-throughput mobile sync and cloud APIs.", ColorVariant: "lime"},
			}),
			Requirements:   db.NewJSON([]string{"AWS", "Distributed Systems", "Mobile Architecture"}),
			PostedAt:       &postedRecent,
			SourceProvider: "seed",
			ExternalID:     ptrString("seed-amazon-msa"),
			IsActive:       true,
		},
		{
			Title:          "Product Mobile Designer",
			Company:        "Spotify",
			CompanyInitial: "S",
			Location:       "Stockholm, Sweden",
			WorkplaceType:  models.WorkplaceRemote,
			EmploymentType: models.EmploymentFullTime,
			Salary:         "$120k - $145k/yr",
			Category:       "design",
			Tags:           db.NewJSON([]string{"Design Systems", "Figma", "Audio UI"}),
			CardVariant:    "spotify",
			BrandColor:     &brandDark,
			IsFeatured:     true,
			InterviewStages: db.NewJSON([]models.InterviewStage{
				{StageNumber: 1, Title: "Portfolio Review", Description: "Mobile interaction design systems walkthrough.", ColorVariant: "lime"},
			}),
			Requirements:   db.NewJSON([]string{"Figma", "Design Systems", "Mobile UI"}),
			PostedAt:       &postedRecent,
			SourceProvider: "seed",
			ExternalID:     ptrString("seed-spotify-pmd"),
			IsActive:       true,
		},
		{
			Title:          "Staff Backend Engineer (Go)",
			Company:        "Stripe",
			CompanyInitial: "S",
			Location:       "Remote (Global)",
			WorkplaceType:  models.WorkplaceRemote,
			EmploymentType: models.EmploymentFullTime,
			Salary:         "$175k - $220k/yr",
			Category:       "finance",
			Tags:           db.NewJSON([]string{"Go", "PostgreSQL", "Payments"}),
			CardVariant:    "default",
			BrandColor:     &brandDark,
			IsFeatured:     false,
			InterviewStages: db.NewJSON([]models.InterviewStage{
				{StageNumber: 1, Title: "Backend Architecture", Description: "Idempotent ledger design and transactional integrity.", ColorVariant: "lime"},
			}),
			Requirements:   db.NewJSON([]string{"Go", "PostgreSQL", "Distributed Systems"}),
			PostedAt:       &postedRecent,
			SourceProvider: "seed",
			ExternalID:     ptrString("seed-stripe-go"),
			IsActive:       true,
		},
	}

	for i := range samples {
		existing, err := model.Query[models.Vacancy]().
			WhereEq("source_provider", samples[i].SourceProvider).
			WhereEq("external_id", *samples[i].ExternalID).
			First(ctx)
		if err == nil && existing.ID > 0 {
			continue
		}
		if err != nil && !db.IsNotFound(err) {
			return err
		}
		if err := model.Create(ctx, &samples[i]); err != nil {
			return err
		}
	}

	return nil
}

func ptrString(s string) *string {
	return &s
}
