package factories

import (
	"go.laravel.com/factory"

	"app/models"
)

var User = factory.New(func(fake *factory.Faker) models.User {
	return models.User{
		ID:       fake.UUID(),
		Name:     fake.Name(),
		Email:    fake.Unique().Email(),
		Locale:   "id",
		Timezone: "UTC",
	}
})
