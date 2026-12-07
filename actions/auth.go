package actions

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/hash"
	"go.laravel.com/model"

	"app/models"
	"app/services"
)

var ErrInvalidCredentials = errors.New("these credentials do not match our records")

type UserView struct {
	ID              int64      `json:"id"`
	Name            string     `json:"name"`
	Email           string     `json:"email"`
	AvatarURL       *string    `json:"avatar_url"`
	EmailVerifiedAt *time.Time `json:"email_verified_at"`
	LinkedProviders []string   `json:"linked_providers"`
}

type SubscriptionView struct {
	PlanSlug           string    `json:"plan_slug"`
	PlanName           string    `json:"plan_name"`
	Status             string    `json:"status"`
	MaxContextTokens   int       `json:"max_context_tokens"`
	CurrentPeriodStart time.Time `json:"current_period_start"`
	CurrentPeriodEnd   time.Time `json:"current_period_end"`
}

type WalletView struct {
	MonthlyAllowanceMicroUSD int64 `json:"monthly_allowance_micro_usd"`
	TopupBalanceMicroUSD     int64 `json:"topup_balance_micro_usd"`
	ReservedMicroUSD         int64 `json:"reserved_micro_usd"`
	AvailableMicroUSD        int64 `json:"available_micro_usd"`
	AvailableCredits         int64 `json:"available_credits"`
}

type AuthResult struct {
	Token        string            `json:"token,omitempty"`
	User         UserView          `json:"user"`
	Subscription *SubscriptionView `json:"subscription,omitempty"`
	Wallet       *WalletView       `json:"wallet,omitempty"`
}

func RegisterWithEmail(ctx context.Context, name, email, password string) (*models.User, error) {
	hashed, err := hash.Make(ctx, password)
	if err != nil {
		return nil, fmt.Errorf("hash password: %w", err)
	}

	displayName := strings.TrimSpace(name)
	if displayName == "" {
		localPart, _, _ := strings.Cut(email, "@")
		displayName = cmp.Or(localPart, "JobHub User")
	}

	user := models.User{
		Name:     displayName,
		Email:    email,
		Password: &hashed,
	}
	if err := ProvisionUserAccount(ctx, &user, nil); err != nil {
		return nil, err
	}

	return &user, nil
}

func AuthenticateWithPassword(ctx context.Context, email, password string) (*models.User, error) {
	user, err := model.Query[models.User]().
		WhereEq("email", email).
		First(ctx)
	if db.IsNotFound(err) {
		return nil, ErrInvalidCredentials
	}
	if err != nil {
		return nil, fmt.Errorf("lookup user by email: %w", err)
	}

	if user.Password == nil || !hash.Check(password, *user.Password) {
		return nil, ErrInvalidCredentials
	}

	if hash.NeedsRehash(ctx, *user.Password) {
		if rehashed, hashErr := hash.Make(ctx, password); hashErr == nil {
			_ = model.Update(ctx, &user, db.Values{"password": rehashed})
		}
	}

	return &user, nil
}

func ProvisionUserAccount(ctx context.Context, user *models.User, oauth *models.OAuthAccount) error {
	return db.Transaction(ctx, func(tx context.Context) error {
		if err := model.Create(tx, user); err != nil {
			return fmt.Errorf("create user: %w", err)
		}

		if oauth != nil {
			oauth.UserID = user.ID
			if err := model.Create(tx, oauth); err != nil {
				return fmt.Errorf("create oauth account: %w", err)
			}
		}

		return ensureBillingBaseline(tx, user.ID)
	})
}

func IssueAccessToken(ctx context.Context, userID int64, deviceName string) (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("generate access token: %w", err)
	}
	plaintext := hex.EncodeToString(raw)

	now := date.Now(ctx)
	expiresAt := now.Add(services.From(ctx).Auth.TokenTTL)

	token := models.AuthToken{
		UserID:     userID,
		Name:       cmp.Or(strings.TrimSpace(deviceName), "mobile-app"),
		TokenHash:  HashToken(plaintext),
		LastUsedAt: &now,
		ExpiresAt:  &expiresAt,
	}
	if err := model.Create(ctx, &token); err != nil {
		return "", fmt.Errorf("store access token: %w", err)
	}

	return plaintext, nil
}

func FindUserByBearerToken(ctx context.Context, rawToken string) (*models.User, error) {
	if rawToken == "" {
		return nil, nil
	}

	tok, err := model.Query[models.AuthToken]().
		WhereEq("token_hash", HashToken(rawToken)).
		First(ctx)
	if db.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("lookup access token: %w", err)
	}

	now := date.Now(ctx)
	if tok.ExpiresAt != nil && now.After(*tok.ExpiresAt) {
		return nil, nil
	}

	user, err := model.Find[models.User](ctx, tok.UserID)
	if db.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load token user: %w", err)
	}

	if tok.LastUsedAt == nil || now.Sub(*tok.LastUsedAt) >= 5*time.Minute {
		_ = model.Update(ctx, &tok, db.Values{"last_used_at": now})
	}

	return &user, nil
}

func RevokeAccessToken(ctx context.Context, rawToken string) error {
	if rawToken == "" {
		return nil
	}

	_, err := db.Table("auth_tokens").
		WhereEq("token_hash", HashToken(rawToken)).
		Delete(ctx)
	return err
}

func RevokeAllUserTokens(ctx context.Context, userID int64) error {
	_, err := db.Table("auth_tokens").
		WhereEq("user_id", userID).
		Delete(ctx)
	return err
}

func BuildAuthResult(ctx context.Context, user *models.User, token string) (AuthResult, error) {
	accounts, err := model.Query[models.OAuthAccount]().
		WhereEq("user_id", user.ID).
		OrderBy("provider").
		Get(ctx)
	if err != nil {
		return AuthResult{}, fmt.Errorf("load oauth accounts: %w", err)
	}

	providers := make([]string, 0, len(accounts))
	for _, acc := range accounts {
		providers = append(providers, acc.Provider)
	}

	result := AuthResult{
		Token: token,
		User: UserView{
			ID:              user.ID,
			Name:            user.Name,
			Email:           user.Email,
			AvatarURL:       user.AvatarURL,
			EmailVerifiedAt: user.EmailVerifiedAt,
			LinkedProviders: providers,
		},
	}

	sub, err := model.Query[models.UserSubscription]().
		WhereEq("user_id", user.ID).
		With("plan").
		First(ctx)
	if err == nil && sub.Plan != nil {
		result.Subscription = &SubscriptionView{
			PlanSlug:           sub.Plan.Slug,
			PlanName:           sub.Plan.Name,
			Status:             sub.Status,
			MaxContextTokens:   sub.Plan.MaxContextTokens,
			CurrentPeriodStart: sub.CurrentPeriodStart,
			CurrentPeriodEnd:   sub.CurrentPeriodEnd,
		}
	} else if err != nil && !db.IsNotFound(err) {
		return AuthResult{}, fmt.Errorf("load subscription: %w", err)
	}

	wallet, err := model.Query[models.CreditWallet]().
		WhereEq("user_id", user.ID).
		First(ctx)
	if err == nil {
		result.Wallet = &WalletView{
			MonthlyAllowanceMicroUSD: wallet.MonthlyAllowanceMicroUSD,
			TopupBalanceMicroUSD:     wallet.TopupBalanceMicroUSD,
			ReservedMicroUSD:         wallet.ReservedMicroUSD,
			AvailableMicroUSD:        wallet.AvailableMicroUSD(),
			AvailableCredits:         wallet.AvailableCredits(),
		}
	} else if err != nil && !db.IsNotFound(err) {
		return AuthResult{}, fmt.Errorf("load credit wallet: %w", err)
	}

	return result, nil
}

func HashToken(rawToken string) string {
	sum := sha256.Sum256([]byte(rawToken))
	return hex.EncodeToString(sum[:])
}

func ensureBillingBaseline(ctx context.Context, userID int64) error {
	freePlan, err := model.Query[models.Plan]().
		WhereEq("slug", models.PlanSlugFree).
		First(ctx)
	if err != nil {
		return fmt.Errorf("load free plan: %w", err)
	}

	now := date.Now(ctx)
	sub := models.UserSubscription{
		UserID:             userID,
		PlanID:             freePlan.ID,
		Status:             models.SubscriptionStatusActive,
		CurrentPeriodStart: now,
		CurrentPeriodEnd:   now.AddDate(0, 1, 0),
	}
	if err := model.Create(ctx, &sub); err != nil {
		return fmt.Errorf("create default subscription: %w", err)
	}

	wallet := models.CreditWallet{
		UserID:                   userID,
		MonthlyAllowanceMicroUSD: freePlan.MonthlyAllowanceMicroUSD,
		TopupBalanceMicroUSD:     0,
		ReservedMicroUSD:         0,
	}
	if err := model.Create(ctx, &wallet); err != nil {
		return fmt.Errorf("create credit wallet: %w", err)
	}

	return nil
}
