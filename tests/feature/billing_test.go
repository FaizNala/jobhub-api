package feature_test

import (
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/httpclienttest"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/routing"
	"go.laravel.com/web"

	"app/app/billing"
	"app/database/factories"
	authhandler "app/handlers/auth"
	"app/jobs"
	"app/models"
	"app/tests"
)

func TestBillingCatalogAndProtectedWalletEndpoints(t *testing.T) {
	client := tests.New(t)

	client.GetJSON("/api/v1/billing/wallet").AssertUnauthorized()
	client.GetJSON("/api/v1/billing/ledger").AssertUnauthorized()
	client.PostJSON("/api/v1/billing/checkout", map[string]any{
		"kind":        "topup",
		"target_slug": "starter-pack",
	}).AssertUnauthorized()

	plansRes := client.GetJSON("/api/v1/billing/plans").AssertOK()
	plansPayload := plansRes.JSON[struct {
		Data []models.Plan `json:"data"`
	}]()
	if len(plansPayload.Data) < 2 {
		t.Fatalf("expected seeded plans, got %d", len(plansPayload.Data))
	}

	pkgsRes := client.GetJSON("/api/v1/billing/packages").AssertOK()
	pkgsPayload := pkgsRes.JSON[struct {
		Data []models.TopupPackage `json:"data"`
	}]()
	if len(pkgsPayload.Data) < 3 {
		t.Fatalf("expected seeded topup packages, got %d", len(pkgsPayload.Data))
	}

	_, token := registerBillingTestUser(client, "catalog-wallet@example.com")

	client.WithToken(token).
		GetJSON("/api/v1/billing/wallet").
		AssertOK().
		AssertJSONPath("data.subscription.plan_slug", models.PlanSlugFree).
		AssertJSONPath("data.wallet.available_credits", 0)

	client.WithToken(token).
		GetJSON("/api/v1/billing/ledger").
		AssertOK()
}

func TestBillingCheckoutIdempotencyAndWebhookCreditsWalletOnce(t *testing.T) {
	client := tests.New(t, laraveltest.Env(map[string]string{
		"BILLING_PROVIDER":       "xendit",
		"BILLING_GATEWAY_URL":    "https://pay.example.test",
		"BILLING_GATEWAY_KEY":    "secret-gw-key",
		"BILLING_WEBHOOK_SECRET": "test-hmac-secret",
	}))
	gateway := httpclienttest.New(client).Respond(
		"pay.example.test/invoices",
		httpclienttest.JSON(map[string]any{
			"id":           "inv_123",
			"checkout_url": "https://pay.example.test/checkout/inv_123",
		}),
	)

	userID, token := registerBillingTestUser(client, "billing.checkout@example.com")

	firstRes := client.WithToken(token).PostJSON("/api/v1/billing/checkout", map[string]any{
		"kind":            "topup",
		"target_slug":     "starter-pack",
		"idempotency_key": "idem-topup-1",
	}).AssertCreated()

	checkoutPayload := firstRes.JSON[struct {
		Data models.PaymentTransaction `json:"data"`
	}]()
	orderID := checkoutPayload.Data.ExternalOrderID
	if checkoutPayload.Data.CheckoutURL == nil || *checkoutPayload.Data.CheckoutURL != "https://pay.example.test/checkout/inv_123" {
		t.Fatalf("unexpected checkout_url: %v", checkoutPayload.Data.CheckoutURL)
	}

	gateway.AssertSentCount(1)

	secondRes := client.WithToken(token).PostJSON("/api/v1/billing/checkout", map[string]any{
		"kind":            "topup",
		"target_slug":     "starter-pack",
		"idempotency_key": "idem-topup-1",
	}).AssertOK()
	secondPayload := secondRes.JSON[struct {
		Data models.PaymentTransaction `json:"data"`
	}]()
	if secondPayload.Data.ID != checkoutPayload.Data.ID {
		t.Fatalf("idempotent checkout returned different transaction: %d vs %d", secondPayload.Data.ID, checkoutPayload.Data.ID)
	}

	rawEvent := []byte(`{"external_order_id":"` + orderID + `","status":"paid"}`)

	client.WithHeader("X-JobHub-Signature", "sha256=invalid").
		PostBody("/api/v1/billing/webhook/xendit", "application/json", rawEvent).
		AssertStatus(http.StatusUnauthorized)

	sig := billing.SignWebhookPayload("test-hmac-secret", rawEvent)
	for attempt := range 3 {
		res := client.WithHeader("X-JobHub-Signature", sig).
			PostBody("/api/v1/billing/webhook/xendit", "application/json", rawEvent).
			AssertOK()

		whPayload := res.JSON[struct {
			Data struct {
				Credited bool `json:"credited"`
			} `json:"data"`
		}]()
		wantCredited := attempt == 0
		if whPayload.Data.Credited != wantCredited {
			t.Fatalf("webhook attempt %d credited=%v, want %v", attempt, whPayload.Data.Credited, wantCredited)
		}
	}

	client.AssertDatabaseHas("credit_wallets", db.Values{
		"user_id":                 userID,
		"topup_balance_micro_usd": int64(5_000_000),
	})

	client.WithToken(token).
		GetJSON("/api/v1/billing/wallet").
		AssertOK().
		AssertJSONPath("data.wallet.topup_balance_micro_usd", 5_000_000).
		AssertJSONPath("data.wallet.available_credits", 5000)

	subCheckoutRes := client.WithToken(token).PostJSON("/api/v1/billing/checkout", map[string]any{
		"kind":        "subscription",
		"target_slug": "pro",
	}).AssertCreated()
	subCheckout := subCheckoutRes.JSON[struct {
		Data models.PaymentTransaction `json:"data"`
	}]()

	subEvent := []byte(`{"external_order_id":"` + subCheckout.Data.ExternalOrderID + `","status":"paid"}`)
	subSig := billing.SignWebhookPayload("test-hmac-secret", subEvent)
	client.WithHeader("X-JobHub-Signature", subSig).
		PostBody("/api/v1/billing/webhook/xendit", "application/json", subEvent).
		AssertOK()

	client.WithToken(token).
		GetJSON("/api/v1/billing/wallet").
		AssertOK().
		AssertJSONPath("data.subscription.plan_slug", "pro").
		AssertJSONPath("data.wallet.monthly_allowance_micro_usd", 5_000_000).
		AssertJSONPath("data.wallet.available_credits", 10000)

	ledgerRes := client.WithToken(token).GetJSON("/api/v1/billing/ledger").AssertOK()
	ledgerPayload := ledgerRes.JSON[struct {
		Data []models.CreditLedgerEntry `json:"data"`
	}]()
	if len(ledgerPayload.Data) != 2 {
		t.Fatalf("expected 2 ledger entries (topup + monthly_grant), got %d", len(ledgerPayload.Data))
	}
}

func TestHoldSettleSpendsMonthlyFirstAndSweeperRefundsExpired(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	user := client.Create(factories.User)

	wallet := models.CreditWallet{
		UserID:                   user.ID,
		MonthlyAllowanceMicroUSD: 600_000,
		TopupBalanceMicroUSD:     1_000_000,
		ReservedMicroUSD:         0,
	}
	if err := model.Create(ctx, &wallet); err != nil {
		t.Fatalf("create wallet: %v", err)
	}

	hold, err := billing.ReserveCredits(ctx, billing.ReserveInput{
		UserID:         user.ID,
		ReferenceType:  "cv_audit",
		ReferenceID:    "audit-1",
		AmountMicroUSD: 900_000,
		TTL:            10 * time.Minute,
	})
	if err != nil {
		t.Fatalf("ReserveCredits failed: %v", err)
	}

	if _, err := billing.SettleCredits(ctx, billing.SettleInput{
		HoldID:         hold.ID,
		ActualMicroUSD: 800_000,
		Metadata:       map[string]any{"model": "openai/gpt-4o-mini"},
	}); err != nil {
		t.Fatalf("SettleCredits failed: %v", err)
	}

	reloaded, err := model.Find[models.CreditWallet](ctx, wallet.ID)
	if err != nil {
		t.Fatalf("reload wallet: %v", err)
	}
	if reloaded.MonthlyAllowanceMicroUSD != 0 || reloaded.TopupBalanceMicroUSD != 800_000 || reloaded.ReservedMicroUSD != 0 {
		t.Fatalf("unexpected wallet after settle: %+v", reloaded)
	}

	ledger, err := model.Query[models.CreditLedgerEntry]().WhereEq("user_id", user.ID).Get(ctx)
	if err != nil {
		t.Fatalf("query ledger: %v", err)
	}
	if len(ledger) != 2 {
		t.Fatalf("expected split ledger entries for both buckets, got %d", len(ledger))
	}

	expiredHold, err := billing.ReserveCredits(ctx, billing.ReserveInput{
		UserID:         user.ID,
		ReferenceType:  "hunter_prompt",
		ReferenceID:    "prompt-stale",
		AmountMicroUSD: 300_000,
		TTL:            5 * time.Minute,
	})
	if err != nil {
		t.Fatalf("reserve stale hold: %v", err)
	}
	if err := model.Update(ctx, expiredHold, db.Values{
		"expires_at": date.Now(ctx).UTC().Add(-2 * time.Minute),
	}); err != nil {
		t.Fatalf("backdate hold expiry: %v", err)
	}

	if err := (jobs.SweepExpiredHolds{}).Handle(ctx); err != nil {
		t.Fatalf("SweepExpiredHolds failed: %v", err)
	}

	afterSweepWallet, err := model.Find[models.CreditWallet](ctx, wallet.ID)
	if err != nil {
		t.Fatalf("reload wallet after sweep: %v", err)
	}
	if afterSweepWallet.ReservedMicroUSD != 0 || afterSweepWallet.AvailableMicroUSD() != 800_000 {
		t.Fatalf("expected swept reserved=0 available=800000, got %+v", afterSweepWallet)
	}

	afterSweepHold, err := model.Find[models.CreditHold](ctx, expiredHold.ID)
	if err != nil {
		t.Fatalf("reload swept hold: %v", err)
	}
	if afterSweepHold.Status != models.HoldStatusExpired {
		t.Fatalf("expected hold status expired, got %s", afterSweepHold.Status)
	}
}

func TestConcurrentReservationsNeverOverdrawWallet(t *testing.T) {
	client := tests.New(t)
	ctx := client.Context()
	user := client.Create(factories.User)

	wallet := models.CreditWallet{
		UserID:                   user.ID,
		MonthlyAllowanceMicroUSD: 1_000_000,
		TopupBalanceMicroUSD:     0,
		ReservedMicroUSD:         0,
	}
	if err := model.Create(ctx, &wallet); err != nil {
		t.Fatalf("create wallet: %v", err)
	}

	var successes atomic.Int32
	var insufficient atomic.Int32
	var wg sync.WaitGroup

	for i := range 5 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_, err := billing.ReserveCredits(db.Concurrent(ctx), billing.ReserveInput{
				UserID:         user.ID,
				ReferenceType:  "concurrent_test",
				ReferenceID:    time.Now().Format("150405.000") + string(rune('a'+idx)),
				AmountMicroUSD: 400_000,
			})
			if err == nil {
				successes.Add(1)
			} else if err == billing.ErrInsufficientCredits {
				insufficient.Add(1)
			} else {
				t.Errorf("unexpected error in concurrent ReserveCredits: %v", err)
			}
		}(i)
	}
	wg.Wait()

	if successes.Load() != 2 || insufficient.Load() != 3 {
		t.Fatalf("expected 2 successes and 3 insufficient errors, got %d/%d", successes.Load(), insufficient.Load())
	}

	reloaded, err := model.Find[models.CreditWallet](ctx, wallet.ID)
	if err != nil {
		t.Fatalf("reload wallet: %v", err)
	}
	if reloaded.ReservedMicroUSD != 800_000 || reloaded.AvailableMicroUSD() != 200_000 {
		t.Fatalf("unexpected concurrent wallet balance: %+v", reloaded)
	}
}

func TestHasCreditsMiddlewareReturns402WhenWalletEmpty(t *testing.T) {
	client := tests.New(t, laraveltest.OptionFunc(func(_ testing.TB, opts *laravel.Options) {
		origAPI := opts.Routes.API
		opts.Routes.API = func(r *routing.Router, cfg *config.Config) {
			origAPI(r, cfg)
			r.Get("/v1/test-ai-guard", func(req *web.Request) *web.Response {
				return web.JSON(map[string]any{"ok": true})
			}).Middleware(auth.Via(authhandler.ResolveTokenUser), billing.HasCredits{MinMicroUSD: 1000})
		}
	}))

	userID, token := registerBillingTestUser(client, "empty-wallet-guard@example.com")

	client.WithToken(token).
		GetJSON("/api/v1/test-ai-guard").
		AssertPaymentRequired()

	wallet, err := model.Query[models.CreditWallet]().WhereEq("user_id", userID).First(client.Context())
	if err != nil {
		t.Fatalf("load wallet: %v", err)
	}
	if err := model.Update(client.Context(), &wallet, db.Values{
		"topup_balance_micro_usd": int64(5000),
	}); err != nil {
		t.Fatalf("topup wallet: %v", err)
	}

	client.WithToken(token).
		GetJSON("/api/v1/test-ai-guard").
		AssertOK()
}

func registerBillingTestUser(client *laraveltest.Client, email string) (int64, string) {
	res := client.PostJSON("/api/v1/auth/register", map[string]any{
		"name":     "Billing Tester",
		"email":    email,
		"password": "Password123!",
	}).AssertCreated()

	payload := res.JSON[struct {
		Data struct {
			Token string `json:"token"`
			User  struct {
				ID int64 `json:"id"`
			} `json:"user"`
		} `json:"data"`
	}]()
	return payload.Data.User.ID, payload.Data.Token
}
