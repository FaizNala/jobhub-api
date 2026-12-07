package auth

import (
	"errors"
	"net/http"
	"strings"

	"go.laravel.com/hash"
	"go.laravel.com/model"
	"go.laravel.com/rate"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/actions"
	"app/handlers/system"
	"app/models"
)

var (
	_ = system.ErrorResponse{}
	_ = system.ValidationErrorResponse{}
)

type AuthDataResponse struct {
	Data actions.AuthResult `json:"data"`
}

type MessageResponse struct {
	Message string `json:"message" example:"Logged out successfully."`
}

type RegisterInput struct {
	Name       string `json:"name"`
	Email      string `json:"email" transform:"lowercase"`
	Password   string `json:"password"`
	DeviceName string `json:"device_name"`
}

func (f *RegisterInput) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Name, rule.Max(255)),
		rule.Field(&f.Email, rule.Required, rule.Email, rule.Max(255), model.Unique[models.User]()),
		rule.Field(&f.Password, rule.Required, rule.Min(8), hash.Password),
		rule.Field(&f.DeviceName, rule.Max(120)),
	)
}

type LoginInput struct {
	Email      string `json:"email" transform:"lowercase"`
	Password   string `json:"password"`
	DeviceName string `json:"device_name"`
}

func (f *LoginInput) Rules() validation.Rules {
	return validation.For(f,
		rule.Field(&f.Email, rule.Required, rule.Email),
		rule.Field(&f.Password, rule.Required),
		rule.Field(&f.DeviceName, rule.Max(120)),
	)
}

type GoogleInput struct {
	IDToken      string `json:"id_token"`
	Code         string `json:"code"`
	CodeVerifier string `json:"code_verifier"`
	RedirectURI  string `json:"redirect_uri"`
	DeviceName   string `json:"device_name"`
}

func (f *GoogleInput) Rules() validation.Rules {
	return validation.For(f, oauthCredentialRules(&f.IDToken, &f.Code, &f.CodeVerifier, &f.RedirectURI, &f.DeviceName)...)
}

type OAuthInput struct {
	Provider     string `json:"provider" transform:"lowercase"`
	IDToken      string `json:"id_token"`
	Code         string `json:"code"`
	CodeVerifier string `json:"code_verifier"`
	RedirectURI  string `json:"redirect_uri"`
	DeviceName   string `json:"device_name"`
}

func (f *OAuthInput) Rules() validation.Rules {
	return validation.For(f, oauthCredentialRules(
		&f.IDToken,
		&f.Code,
		&f.CodeVerifier,
		&f.RedirectURI,
		&f.DeviceName,
		rule.Field(&f.Provider, rule.Required, rule.In(models.ProviderGoogle)),
	)...)
}

func oauthCredentialRules(idToken, code, codeVerifier, redirectURI, deviceName *string, extra ...validation.FieldRules) []validation.FieldRules {
	rules := make([]validation.FieldRules, 0, 5+len(extra))
	rules = append(rules, extra...)
	return append(rules,
		rule.Field(idToken, rule.Max(4096)),
		rule.Field(code, rule.Max(2048)),
		rule.Field(codeVerifier, rule.Max(512)),
		rule.Field(redirectURI, rule.Max(1024)),
		rule.Field(deviceName, rule.Max(120)),
	)
}

// Register creates a user account, provisions a baseline wallet, and issues a bearer token.
//
//	@Summary	Register with email and password
//	@Tags		Auth
//	@Accept		json
//	@Produce	json
//	@Param		payload	body		RegisterInput	true	"Registration payload"
//	@Success	201		{object}	AuthDataResponse
//	@Failure	422		{object}	system.ValidationErrorResponse
//	@Router		/v1/auth/register [post]
func Register(r *web.Request) *web.Response {
	form, err := r.Validate[RegisterInput]()
	if err != nil {
		return web.Fail(err)
	}

	user, err := actions.RegisterWithEmail(r, form.Name, form.Email, form.Password)
	if err != nil {
		return web.Fail(err)
	}

	return issueSessionResponse(r, user, form.DeviceName, http.StatusCreated)
}

// Login authenticates with email and password and issues a bearer token.
//
//	@Summary	Login with email and password
//	@Tags		Auth
//	@Accept		json
//	@Produce	json
//	@Param		payload	body		LoginInput	true	"Login payload"
//	@Success	200		{object}	AuthDataResponse
//	@Failure	422		{object}	system.ValidationErrorResponse
//	@Failure	429		{object}	system.ErrorResponse
//	@Router		/v1/auth/login [post]
func Login(r *web.Request) *web.Response {
	form, err := r.Validate[LoginInput]()
	if err != nil {
		return web.Fail(err)
	}

	limit := rate.PerMinute(5)
	throttleKey := "login:" + strings.ToLower(form.Email) + "|" + r.IP()

	if _, err := rate.Check(r, throttleKey, limit); err != nil {
		return web.Fail(err)
	}

	user, err := actions.AuthenticateWithPassword(r, form.Email, form.Password)
	if errors.Is(err, actions.ErrInvalidCredentials) {
		if hitErr := rate.Hit(r, throttleKey, limit); hitErr != nil {
			return web.Fail(hitErr)
		}
		return web.Invalid("email", "These credentials do not match our records.")
	}
	if err != nil {
		return web.Fail(err)
	}

	_ = rate.Clear(r, throttleKey)

	return issueSessionResponse(r, user, form.DeviceName, http.StatusOK)
}

// Google authenticates or registers a user via Google ID token or authorization code.
//
//	@Summary	Authenticate with Google
//	@Tags		Auth
//	@Accept		json
//	@Produce	json
//	@Param		payload	body		GoogleInput	true	"Google credential payload"
//	@Success	200		{object}	AuthDataResponse
//	@Success	201		{object}	AuthDataResponse
//	@Failure	422		{object}	system.ValidationErrorResponse
//	@Failure	503		{object}	system.ErrorResponse
//	@Router		/v1/auth/google [post]
func Google(r *web.Request) *web.Response {
	form, err := r.Validate[GoogleInput]()
	if err != nil {
		return web.Fail(err)
	}

	return handleGoogleLogin(r, actions.GoogleAuthInput{
		IDToken:      form.IDToken,
		Code:         form.Code,
		CodeVerifier: form.CodeVerifier,
		RedirectURI:  form.RedirectURI,
	}, form.DeviceName)
}

// OAuth authenticates or registers a user via a named OAuth provider.
//
//	@Summary	Authenticate with OAuth provider
//	@Tags		Auth
//	@Accept		json
//	@Produce	json
//	@Param		payload	body		OAuthInput	true	"OAuth credential payload"
//	@Success	200		{object}	AuthDataResponse
//	@Success	201		{object}	AuthDataResponse
//	@Failure	422		{object}	system.ValidationErrorResponse
//	@Failure	503		{object}	system.ErrorResponse
//	@Router		/v1/auth/oauth [post]
func OAuth(r *web.Request) *web.Response {
	form, err := r.Validate[OAuthInput]()
	if err != nil {
		return web.Fail(err)
	}

	return handleGoogleLogin(r, actions.GoogleAuthInput{
		IDToken:      form.IDToken,
		Code:         form.Code,
		CodeVerifier: form.CodeVerifier,
		RedirectURI:  form.RedirectURI,
	}, form.DeviceName)
}

// Session returns the authenticated user profile, active subscription, and credit wallet.
//
//	@Summary	Get active session
//	@Tags		Auth
//	@Security	BearerAuth
//	@Produce	json
//	@Success	200	{object}	AuthDataResponse
//	@Failure	401	{object}	system.ErrorResponse
//	@Router		/v1/auth/session [get]
func Session(r *web.Request) *web.Response {
	user := models.CurrentUser(r)
	payload, err := actions.BuildAuthResult(r, user, "")
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"data": payload})
}

// Logout revokes the current bearer token.
//
//	@Summary	Logout current token
//	@Tags		Auth
//	@Security	BearerAuth
//	@Produce	json
//	@Success	200	{object}	MessageResponse
//	@Failure	401	{object}	system.ErrorResponse
//	@Router		/v1/auth/logout [post]
func Logout(r *web.Request) *web.Response {
	if err := actions.RevokeAccessToken(r, r.BearerToken()); err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"message": "Logged out successfully."})
}

// LogoutAll revokes all active bearer tokens for the current user.
//
//	@Summary	Logout all devices
//	@Tags		Auth
//	@Security	BearerAuth
//	@Produce	json
//	@Success	200	{object}	MessageResponse
//	@Failure	401	{object}	system.ErrorResponse
//	@Router		/v1/auth/logout-all [post]
func LogoutAll(r *web.Request) *web.Response {
	user := models.CurrentUser(r)
	if err := actions.RevokeAllUserTokens(r, user.ID); err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"message": "Logged out from all devices."})
}

func handleGoogleLogin(r *web.Request, input actions.GoogleAuthInput, deviceName string) *web.Response {
	if strings.TrimSpace(input.IDToken) == "" && strings.TrimSpace(input.Code) == "" {
		return web.Invalid("id_token", "Either id_token or code is required.")
	}

	identity, err := actions.VerifyGoogleCredentials(r, input)
	if errors.Is(err, actions.ErrGoogleNotConfigured) {
		return web.Abortf(http.StatusServiceUnavailable, "Google authentication is not configured.")
	}
	if errors.Is(err, actions.ErrInvalidGoogleToken) {
		return web.Invalid("id_token", "Google authentication failed or email is unverified.")
	}
	if err != nil {
		return web.Fail(err)
	}

	user, created, err := actions.AuthenticateWithGoogle(r, identity)
	if err != nil {
		return web.Fail(err)
	}

	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	return issueSessionResponse(r, user, deviceName, status)
}

func issueSessionResponse(r *web.Request, user *models.User, deviceName string, status int) *web.Response {
	token, err := actions.IssueAccessToken(r, user.ID, deviceName)
	if err != nil {
		return web.Fail(err)
	}

	payload, err := actions.BuildAuthResult(r, user, token)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(map[string]any{"data": payload}).WithStatus(status)
}
