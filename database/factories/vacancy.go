package factories

import (
	"strings"

	"go.laravel.com/db"
	"go.laravel.com/factory"

	"app/models"
)

var Vacancy = factory.New(func(fake *factory.Faker) models.Vacancy {
	company := fake.Company()
	initial := "J"
	if len(company) > 0 {
		initial = strings.ToUpper(company[:1])
	}
	desc := fake.Sentence()

	return models.Vacancy{
		Title:          fake.Pick("Senior Backend Engineer", "Staff Mobile Engineer", "Product Designer", "Platform Architect"),
		Company:        company,
		CompanyInitial: initial,
		Location:       fake.City() + ", " + fake.Country(),
		WorkplaceType:  models.WorkplaceRemote,
		EmploymentType: models.EmploymentFullTime,
		Salary:         "$130k - $165k/yr",
		Category:       "tech",
		Tags:           db.NewJSON([]string{"Go", "PostgreSQL", "TypeScript"}),
		CardVariant:    "default",
		IsFeatured:     false,
		InterviewStages: db.NewJSON([]models.InterviewStage{
			{
				StageNumber:  1,
				Title:        "Resume Review",
				Description:  "Initial technical screen against role requirements.",
				ColorVariant: "lime",
			},
		}),
		Description:    &desc,
		Requirements:   db.NewJSON([]string{"Go", "PostgreSQL", "API Design"}),
		SourceProvider: "manual",
		IsActive:       true,
	}
})
