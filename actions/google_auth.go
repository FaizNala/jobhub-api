package actions

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/httpclient"
	"go.laravel.com/model"

	"app/models"
	"app/services"
)

var (
	ErrGoogleNotConfigured = errors.New("google authentication is not configured")
	ErrInvalidGoogleToken  = errors.New("invalid or unverified google credential")
)

type GoogleAuthInput struct {
	IDToken      string
	Code         string
	CodeVerifier string
	RedirectURI  string
}

type GoogleIdentity struct {
	ProviderID string
	Email      string
	Name       string
	AvatarURL  string
}

type googleTokenExchangeResponse struct {
	IDToken string `json:"id_token"`
}

type googleTokenInfoResponse struct {
	Sub           string `json:"sub"`
	Email         string `json:"email"`
	EmailVerified string `json:"email_verified"`
	Name          string `json:"name"`
	Picture       string `json:"picture"`
	Aud           string `json:"aud"`
	Iss           string `json:"iss"`
	Exp           string `json:"exp"`
}

func VerifyGoogleCredentials(ctx context.Context, input GoogleAuthInput) (*GoogleIdentity, error) {
	cfg := services.From(ctx).GoogleAuth
	if len(cfg.ClientIDs) == 0 {
		return nil, ErrGoogleNotConfigured
	}

	idToken := strings.TrimSpace(input.IDToken)
	if idToken == "" {
		if strings.TrimSpace(input.Code) == "" {
			return nil, ErrInvalidGoogleToken
		}
		exchanged, err := exchangeGoogleCode(ctx, cfg, input)
		if err != nil {
			return nil, err
		}
		idToken = exchanged
	}

	res, err := httpclient.Timeout(cfg.Timeout).
		QueryParam("id_token", idToken).
		Get(ctx, cfg.TokenInfoURL)
	if err != nil {
		return nil, fmt.Errorf("verify google tokeninfo: %w", err)
	}
	if !res.Successful() {
		return nil, ErrInvalidGoogleToken
	}

	info, err := res.JSON[googleTokenInfoResponse]()
	if err != nil {
		return nil, ErrInvalidGoogleToken
	}

	if info.Sub == "" || info.Email == "" || !strings.EqualFold(info.EmailVerified, "true") {
		return nil, ErrInvalidGoogleToken
	}
	if !slices.Contains(cfg.ClientIDs, info.Aud) {
		return nil, ErrInvalidGoogleToken
	}
	if info.Iss != "" && info.Iss != "https://accounts.google.com" && info.Iss != "accounts.google.com" {
		return nil, ErrInvalidGoogleToken
	}
	if info.Exp != "" {
		expUnix, parseErr := strconv.ParseInt(info.Exp, 10, 64)
		if parseErr != nil || date.Now(ctx).Unix() >= expUnix {
			return nil, ErrInvalidGoogleToken
		}
	}

	return &GoogleIdentity{
		ProviderID: info.Sub,
		Email:      strings.ToLower(strings.TrimSpace(info.Email)),
		Name:       strings.TrimSpace(info.Name),
		AvatarURL:  strings.TrimSpace(info.Picture),
	}, nil
}

func AuthenticateWithGoogle(ctx context.Context, identity *GoogleIdentity) (*models.User, bool, error) {
	existingLink, err := model.Query[models.OAuthAccount]().
		WhereEq("provider", models.ProviderGoogle).
		WhereEq("provider_id", identity.ProviderID).
		First(ctx)
	if err == nil {
		user, findErr := model.Find[models.User](ctx, existingLink.UserID)
		if findErr != nil {
			return nil, false, findErr
		}
		if identity.AvatarURL != "" && user.AvatarURL == nil {
			_ = model.Update(ctx, &user, db.Values{"avatar_url": identity.AvatarURL})
		}
		return &user, false, nil
	}
	if !db.IsNotFound(err) {
		return nil, false, fmt.Errorf("lookup google oauth link: %w", err)
	}

	var created bool
	user, txErr := db.TransactionValue(ctx, func(tx context.Context) (*models.User, error) {
		existingUser, findErr := model.Query[models.User]().
			WhereEq("email", identity.Email).
			First(tx)
		if db.IsNotFound(findErr) {
			now := date.Now(tx)
			var avatarPtr *string
			if identity.AvatarURL != "" {
				avatarPtr = &identity.AvatarURL
			}
			newUser := models.User{
				Name:            cmp.Or(identity.Name, identity.Email),
				Email:           identity.Email,
				EmailVerifiedAt: &now,
				AvatarURL:       avatarPtr,
			}
			oauth := models.OAuthAccount{
				Provider:   models.ProviderGoogle,
				ProviderID: identity.ProviderID,
				AvatarURL:  avatarPtr,
			}
			if err := ProvisionUserAccount(tx, &newUser, &oauth); err != nil {
				return nil, err
			}
			created = true
			return &newUser, nil
		}
		if findErr != nil {
			return nil, fmt.Errorf("lookup user by google email: %w", findErr)
		}

		// Clear an unverified password when linking a verified Google identity so a prior password-squatter cannot keep access.
		if existingUser.EmailVerifiedAt == nil {
			if err := model.Update(tx, &existingUser, db.Values{
				"password":          nil,
				"email_verified_at": date.Now(tx),
			}); err != nil {
				return nil, fmt.Errorf("verify linked account: %w", err)
			}
		}

		var avatarPtr *string
		if identity.AvatarURL != "" {
			avatarPtr = &identity.AvatarURL
			if existingUser.AvatarURL == nil {
				if err := model.Update(tx, &existingUser, db.Values{"avatar_url": identity.AvatarURL}); err != nil {
					return nil, err
				}
			}
		}

		oauth := models.OAuthAccount{
			UserID:     existingUser.ID,
			Provider:   models.ProviderGoogle,
			ProviderID: identity.ProviderID,
			AvatarURL:  avatarPtr,
		}
		if err := model.Create(tx, &oauth); err != nil {
			return nil, fmt.Errorf("link google account: %w", err)
		}

		return &existingUser, nil
	})
	if txErr != nil {
		return nil, false, txErr
	}

	return user, created, nil
}

func exchangeGoogleCode(ctx context.Context, cfg services.GoogleAuthConfig, input GoogleAuthInput) (string, error) {
	form := url.Values{
		"grant_type": {"authorization_code"},
		"code":       {strings.TrimSpace(input.Code)},
		"client_id":  {cfg.ClientIDs[0]},
	}
	if cfg.ClientSecret != "" {
		form.Set("client_secret", cfg.ClientSecret)
	}
	if strings.TrimSpace(input.RedirectURI) != "" {
		form.Set("redirect_uri", strings.TrimSpace(input.RedirectURI))
	}
	if strings.TrimSpace(input.CodeVerifier) != "" {
		form.Set("code_verifier", strings.TrimSpace(input.CodeVerifier))
	}

	res, err := httpclient.Timeout(cfg.Timeout).
		Form(form).
		Post(ctx, cfg.TokenExchangeURL)
	if err != nil {
		return "", fmt.Errorf("exchange google authorization code: %w", err)
	}
	if !res.Successful() {
		return "", ErrInvalidGoogleToken
	}

	tok, err := res.JSON[googleTokenExchangeResponse]()
	if err != nil || tok.IDToken == "" {
		return "", ErrInvalidGoogleToken
	}

	return tok.IDToken, nil
}
