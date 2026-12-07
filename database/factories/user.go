package factories

import (
	"sync"

	"go.laravel.com/factory"
	"golang.org/x/crypto/bcrypt"

	"app/models"
)

var (
	defaultPasswordOnce sync.Once
	defaultPasswordHash string
)

func testPasswordHash() string {
	defaultPasswordOnce.Do(func() {
		hashed, err := bcrypt.GenerateFromPassword([]byte("password"), bcrypt.MinCost)
		if err != nil {
			panic(err)
		}
		defaultPasswordHash = string(hashed)
	})
	return defaultPasswordHash
}

var User = factory.New(func(fake *factory.Faker) models.User {
	pw := testPasswordHash()
	return models.User{
		Name:            fake.Name(),
		Email:           fake.Unique().Email(),
		EmailVerifiedAt: new(fake.Now()),
		Password:        &pw,
	}
})

func Unverified(_ *factory.Faker, user *models.User) {
	user.EmailVerifiedAt = nil
}

func Passwordless(_ *factory.Faker, user *models.User) {
	user.Password = nil
}
