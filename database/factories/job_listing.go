package factories

import (
	"go.laravel.com/factory"

	"app/models"
)

var JobListing = factory.New(func(fake *factory.Faker) models.JobListing {
	description := fake.Paragraph()

	return models.JobListing{
		Title:          fake.Pick("Backend Engineer", "Frontend Engineer", "Fullstack Engineer", "Platform Engineer"),
		Company:        fake.Company(),
		Location:       fake.City(),
		EmploymentType: "full_time",
		Status:         "open",
		Description:    &description,
		IsRemote:       false,
	}
})
