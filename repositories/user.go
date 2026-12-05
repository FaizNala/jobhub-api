package repositories

import (
	"context"
	"app/models"
	"go.laravel.com/model"
)

// UserRepository handles user database operations
type UserRepository struct{}

// NewUserRepository creates a new user repository
func NewUserRepository() *UserRepository {
	return &UserRepository{}
}

// FindByID fetches user by ID
func (r *UserRepository) FindByID(ctx context.Context, userID string) (*models.User, error) {
	user := &models.User{}
	if _, err := model.Query[models.User]().WhereEq("id", userID).First(user); err != nil {
		return nil, err
	}
	return user, nil
}

// FindByEmail fetches user by email (case-insensitive)
func (r *UserRepository) FindByEmail(ctx context.Context, email string) (*models.User, error) {
	user := &models.User{}
	if _, err := model.Query[models.User]().WhereRaw("LOWER(email) = ?", email).First(user); err != nil {
		return nil, err
	}
	return user, nil
}

// Create creates a new user
func (r *UserRepository) Create(ctx context.Context, user *models.User) error {
	return model.Create(ctx, user)
}

// Update updates user information
func (r *UserRepository) Update(ctx context.Context, user *models.User) error {
	return model.Update(ctx, user, map[string]interface{}{
		"name":      user.Name,
		"locale":    user.Locale,
		"country":   user.Country,
		"timezone":  user.Timezone,
	})
}

// Delete soft deletes a user
func (r *UserRepository) Delete(ctx context.Context, userID string) error {
	user := &models.User{ID: userID}
	return model.Delete(ctx, user)
}

// ExistsByEmail checks if email already exists
func (r *UserRepository) ExistsByEmail(ctx context.Context, email string) (bool, error) {
	var count int
	if _, err := model.Query[models.User]().WhereRaw("LOWER(email) = ?", email).Count(&count); err != nil {
		return false, err
	}
	return count > 0, nil
}
