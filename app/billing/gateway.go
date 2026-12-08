package billing

import (
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/httpclient"
	"go.laravel.com/model"

	"app/models"
	"app/services"
)

var (
	ErrUnsupportedKind     = errors.New("unsupported checkout target kind")
	ErrTargetNotFound      = errors.New("billing target not found")
	ErrTransactionNotFound = errors.New("payment transaction not found")
)

type CheckoutParams struct {
	User           *models.User
	Kind           string
	TargetSlug     string
	IdempotencyKey string
}

type WebhookEvent struct {
	Provider        string
	ExternalOrderID string
	Status          string
	RawPayload      map[string]any
}

func CreateCheckout(ctx context.Context, params CheckoutParams) (*models.PaymentTransaction, bool, error) {
	cfg := services.From(ctx).Billing
	idempotencyKey := strings.TrimSpace(params.IdempotencyKey)
	if idempotencyKey != "" {
		existing, err := model.Query[models.PaymentTransaction]().
			WhereEq("idempotency_key", idempotencyKey).
			WhereEq("user_id", params.User.ID).
			First(ctx)
		if err == nil {
			return &existing, false, nil
		}
		if !db.IsNotFound(err) {
			return nil, false, fmt.Errorf("lookup idempotent checkout: %w", err)
		}
	}

	targetID, amountCents, currency, itemName, err := resolveCheckoutTarget(ctx, params.Kind, params.TargetSlug)
	if err != nil {
		return nil, false, err
	}

	var randBytes [4]byte
	_, _ = rand.Read(randBytes[:])
	orderID := fmt.Sprintf("jh_%s_%d_%s_%d", params.Kind, params.User.ID, hex.EncodeToString(randBytes[:]), date.Now(ctx).UTC().Unix())
	if idempotencyKey == "" {
		idempotencyKey = orderID
	}

	checkoutURL, rawPayload, gwErr := requestGatewayCheckout(ctx, cfg, orderID, amountCents, currency, itemName, params.User.Email)
	if gwErr != nil {
		return nil, false, gwErr
	}

	tx := models.PaymentTransaction{
		UserID:          params.User.ID,
		Kind:            params.Kind,
		TargetID:        targetID,
		Provider:        cmp.Or(cfg.Provider, "sandbox"),
		ExternalOrderID: orderID,
		IdempotencyKey:  idempotencyKey,
		AmountCents:     amountCents,
		Currency:        cmp.Or(currency, "USD"),
		Status:          models.PaymentStatusPending,
		CheckoutURL:     &checkoutURL,
		RawPayload:      db.NewJSON(nonNilMetadata(rawPayload)),
	}
	if err := model.Create(ctx, &tx); err != nil {
		return nil, false, fmt.Errorf("create payment transaction: %w", err)
	}

	return &tx, true, nil
}

func SettlePaymentWebhook(ctx context.Context, event WebhookEvent) (*models.PaymentTransaction, bool, error) {
	var settled models.PaymentTransaction
	credited := false

	err := db.TransactionWithAttempts(ctx, 3, func(ctx context.Context) error {
		tx, err := model.Query[models.PaymentTransaction]().
			WhereEq("external_order_id", event.ExternalOrderID).
			LockForUpdate().
			First(ctx)
		if err != nil {
			if db.IsNotFound(err) {
				return ErrTransactionNotFound
			}
			return fmt.Errorf("lock payment transaction: %w", err)
		}

		if tx.Status == models.PaymentStatusPaid {
			settled = tx
			return nil
		}

		status := strings.ToLower(strings.TrimSpace(event.Status))
		if status != models.PaymentStatusPaid {
			if status == "" {
				status = models.PaymentStatusFailed
			}
			if updErr := model.Update(ctx, &tx, db.Values{
				"status":      status,
				"raw_payload": db.NewJSON(nonNilMetadata(event.RawPayload)),
			}); updErr != nil {
				return fmt.Errorf("update failed payment: %w", updErr)
			}
			settled = tx
			return nil
		}

		now := date.Now(ctx).UTC()
		if updErr := model.Update(ctx, &tx, db.Values{
			"status":      models.PaymentStatusPaid,
			"paid_at":     now,
			"raw_payload": db.NewJSON(nonNilMetadata(event.RawPayload)),
		}); updErr != nil {
			return fmt.Errorf("mark payment paid: %w", updErr)
		}

		if applyErr := applyPaidOrder(ctx, &tx, now); applyErr != nil {
			return applyErr
		}

		settled = tx
		credited = true
		return nil
	})
	if err != nil {
		return nil, false, err
	}

	return &settled, credited, nil
}

func VerifyWebhookSignature(secret, headerSig string, body []byte) bool {
	if strings.TrimSpace(secret) == "" {
		return false
	}
	trimmed := strings.TrimSpace(headerSig)
	trimmed = strings.TrimPrefix(trimmed, "sha256=")
	if trimmed == "" {
		return false
	}

	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	expectedHex := hex.EncodeToString(mac.Sum(nil))
	return hmac.Equal([]byte(strings.ToLower(trimmed)), []byte(expectedHex))
}

func SignWebhookPayload(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func resolveCheckoutTarget(ctx context.Context, kind, slug string) (int64, int64, string, string, error) {
	switch kind {
	case models.PaymentKindTopup:
		pkg, err := model.Query[models.TopupPackage]().
			WhereEq("slug", slug).
			WhereEq("is_active", true).
			First(ctx)
		if err != nil {
			if db.IsNotFound(err) {
				return 0, 0, "", "", ErrTargetNotFound
			}
			return 0, 0, "", "", err
		}
		return pkg.ID, pkg.PriceCents, pkg.Currency, pkg.Name, nil

	case models.PaymentKindSubscription:
		plan, err := model.Query[models.Plan]().
			WhereEq("slug", slug).
			WhereEq("is_active", true).
			First(ctx)
		if err != nil {
			if db.IsNotFound(err) {
				return 0, 0, "", "", ErrTargetNotFound
			}
			return 0, 0, "", "", err
		}
		if plan.PriceCents <= 0 {
			return 0, 0, "", "", ErrTargetNotFound
		}
		return plan.ID, plan.PriceCents, plan.Currency, plan.Name + " Plan", nil

	default:
		return 0, 0, "", "", ErrUnsupportedKind
	}
}

func requestGatewayCheckout(
	ctx context.Context,
	cfg services.BillingConfig,
	orderID string,
	amountCents int64,
	currency, itemName, customerEmail string,
) (string, map[string]any, error) {
	gatewayURL := strings.TrimSpace(cfg.GatewayURL)
	if gatewayURL == "" {
		return fmt.Sprintf("https://sandbox.jobhub.local/checkout/%s", orderID), map[string]any{
			"mode":         "sandbox",
			"item":         itemName,
			"amount_cents": amountCents,
			"currency":     currency,
		}, nil
	}

	req := httpclient.Timeout(cfg.Timeout).AcceptJSON().JSON(map[string]any{
		"external_id":    orderID,
		"amount_cents":   amountCents,
		"currency":       currency,
		"description":    itemName,
		"customer_email": customerEmail,
	})
	if cfg.GatewayKey != "" {
		req = req.Token(cfg.GatewayKey)
	}
	res, err := req.Post(ctx, strings.TrimRight(gatewayURL, "/")+"/invoices")
	if err != nil {
		return "", nil, fmt.Errorf("payment gateway checkout request: %w", err)
	}
	if res.Status >= http.StatusBadRequest {
		return "", nil, fmt.Errorf("payment gateway returned HTTP %d", res.Status)
	}

	body, err := res.JSON[map[string]any]()
	if err != nil {
		return "", nil, fmt.Errorf("decode payment gateway response: %w", err)
	}
	urlStr, _ := body["checkout_url"].(string)
	if strings.TrimSpace(urlStr) == "" {
		urlStr = fmt.Sprintf("https://checkout.jobhub.local/%s", orderID)
	}

	return urlStr, body, nil
}

func applyPaidOrder(ctx context.Context, tx *models.PaymentTransaction, now time.Time) error {
	wallet, err := lockWalletByUser(ctx, tx.UserID)
	if err != nil {
		return fmt.Errorf("lock wallet for payment settlement: %w", err)
	}

	switch tx.Kind {
	case models.PaymentKindTopup:
		pkg, err := model.Find[models.TopupPackage](ctx, tx.TargetID)
		if err != nil {
			return fmt.Errorf("load topup package: %w", err)
		}
		nextTopup := wallet.TopupBalanceMicroUSD + pkg.CreditMicroUSD
		if updErr := model.Update(ctx, &wallet, db.Values{
			"topup_balance_micro_usd": nextTopup,
		}); updErr != nil {
			return fmt.Errorf("credit topup balance: %w", updErr)
		}
		return recordLedgerEntry(
			ctx,
			wallet.UserID,
			wallet.ID,
			models.BucketTopupBalance,
			pkg.CreditMicroUSD,
			nextTopup,
			models.LedgerEntryTopup,
			"payment_transaction",
			tx.ExternalOrderID,
			map[string]any{"package_slug": pkg.Slug, "provider": tx.Provider},
		)

	case models.PaymentKindSubscription:
		plan, err := model.Find[models.Plan](ctx, tx.TargetID)
		if err != nil {
			return fmt.Errorf("load target plan: %w", err)
		}
		sub, err := model.Query[models.UserSubscription]().
			WhereEq("user_id", tx.UserID).
			LockForUpdate().
			First(ctx)
		if err != nil && !db.IsNotFound(err) {
			return fmt.Errorf("lock subscription: %w", err)
		}

		periodEnd := now.AddDate(0, 1, 0)
		if db.IsNotFound(err) {
			newSub := models.UserSubscription{
				UserID:             tx.UserID,
				PlanID:             plan.ID,
				Status:             models.SubscriptionStatusActive,
				CurrentPeriodStart: now,
				CurrentPeriodEnd:   periodEnd,
			}
			if cErr := model.Create(ctx, &newSub); cErr != nil {
				return fmt.Errorf("create subscription: %w", cErr)
			}
		} else {
			if uErr := model.Update(ctx, &sub, db.Values{
				"plan_id":              plan.ID,
				"status":               models.SubscriptionStatusActive,
				"current_period_start": now,
				"current_period_end":   periodEnd,
			}); uErr != nil {
				return fmt.Errorf("upgrade subscription: %w", uErr)
			}
		}

		delta := plan.MonthlyAllowanceMicroUSD - wallet.MonthlyAllowanceMicroUSD
		if uErr := model.Update(ctx, &wallet, db.Values{
			"monthly_allowance_micro_usd": plan.MonthlyAllowanceMicroUSD,
		}); uErr != nil {
			return fmt.Errorf("grant plan monthly allowance: %w", uErr)
		}
		if delta != 0 {
			return recordLedgerEntry(
				ctx,
				wallet.UserID,
				wallet.ID,
				models.BucketMonthlyAllowance,
				delta,
				plan.MonthlyAllowanceMicroUSD,
				models.LedgerEntryMonthlyGrant,
				"payment_transaction",
				tx.ExternalOrderID,
				map[string]any{"plan_slug": plan.Slug, "provider": tx.Provider},
			)
		}
		return nil

	default:
		return ErrUnsupportedKind
	}
}
