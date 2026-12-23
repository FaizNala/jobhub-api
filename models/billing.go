package models

import (
	"time"

	"go.laravel.com/db"
)

const (
	PlanSlugFree = "free"
	PlanSlugPro  = "pro"

	SubscriptionStatusActive  = "active"
	SubscriptionStatusExpired = "expired"

	HoldStatusHeld     = "held"
	HoldStatusSettled  = "settled"
	HoldStatusRefunded = "refunded"
	HoldStatusExpired  = "expired"

	BucketMonthlyAllowance = "monthly_allowance"
	BucketTopupBalance     = "topup_balance"

	LedgerEntryMonthlyGrant = "monthly_grant"
	LedgerEntryTopup        = "topup"
	LedgerEntryAISpend      = "ai_spend"
	LedgerEntryRefund       = "refund"
	LedgerEntryAdjustment   = "adjustment"

	PaymentKindSubscription = "subscription"
	PaymentKindTopup        = "topup"

	PaymentStatusPending = "pending"
	PaymentStatusPaid    = "paid"
	PaymentStatusFailed  = "failed"
	PaymentStatusExpired = "expired"

	MicroUSDPerCredit int64 = 1000
)

type PlanEntitlements struct {
	MaxBaseCVs       int      `json:"max_base_cvs"`
	AllowedTemplates []string `json:"allowed_templates"`
	MultiCVMatching  bool     `json:"multi_cv_matching"`
	DailyDeckLimit   int      `json:"daily_deck_limit"`
}

type Plan struct {
	ID                       int64                     `json:"id"`
	Slug                     string                    `json:"slug"`
	Name                     string                    `json:"name"`
	PriceCents               int64                     `json:"price_cents" db:",default"`
	Currency                 string                    `json:"currency" db:",default"`
	Description              *string                   `json:"description"`
	Features                 db.JSON[[]string]         `json:"features"`
	Entitlements             db.JSON[PlanEntitlements] `json:"entitlements"`
	MonthlyAllowanceMicroUSD int64                     `json:"monthly_allowance_micro_usd"`
	MaxContextTokens         int                       `json:"max_context_tokens"`
	IsActive                 bool                      `json:"is_active"`
	CreatedAt                time.Time                 `json:"created_at"`
	UpdatedAt                time.Time                 `json:"updated_at"`
}

type UserSubscription struct {
	ID                 int64     `json:"id"`
	UserID             int64     `json:"user_id"`
	PlanID             int64     `json:"plan_id"`
	Status             string    `json:"status"`
	CurrentPeriodStart time.Time `json:"current_period_start"`
	CurrentPeriodEnd   time.Time `json:"current_period_end"`
	CreatedAt          time.Time `json:"created_at"`
	UpdatedAt          time.Time `json:"updated_at"`

	Plan *Plan `json:"plan,omitzero" model:"belongs_to"`
}

type CreditWallet struct {
	ID                       int64     `json:"id"`
	UserID                   int64     `json:"user_id"`
	MonthlyAllowanceMicroUSD int64     `json:"monthly_allowance_micro_usd"`
	TopupBalanceMicroUSD     int64     `json:"topup_balance_micro_usd"`
	ReservedMicroUSD         int64     `json:"reserved_micro_usd"`
	CreatedAt                time.Time `json:"created_at"`
	UpdatedAt                time.Time `json:"updated_at"`
}

func (w *CreditWallet) AvailableMicroUSD() int64 {
	if w == nil {
		return 0
	}
	avail := w.MonthlyAllowanceMicroUSD + w.TopupBalanceMicroUSD - w.ReservedMicroUSD
	if avail < 0 {
		return 0
	}
	return avail
}

func (w *CreditWallet) AvailableCredits() int64 {
	return w.AvailableMicroUSD() / MicroUSDPerCredit
}

type CreditHold struct {
	ID              int64     `json:"id"`
	UserID          int64     `json:"user_id"`
	WalletID        int64     `json:"wallet_id"`
	ReferenceType   string    `json:"reference_type"`
	ReferenceID     string    `json:"reference_id"`
	HeldMicroUSD    int64     `json:"held_micro_usd"`
	SettledMicroUSD int64     `json:"settled_micro_usd" db:",default"`
	Status          string    `json:"status" db:",default"`
	ExpiresAt       time.Time `json:"expires_at"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

type CreditLedgerEntry struct {
	ID                   int64                   `json:"id"`
	UserID               int64                   `json:"user_id"`
	WalletID             int64                   `json:"wallet_id"`
	Bucket               string                  `json:"bucket"`
	DeltaMicroUSD        int64                   `json:"delta_micro_usd"`
	BalanceAfterMicroUSD int64                   `json:"balance_after_micro_usd"`
	EntryType            string                  `json:"entry_type"`
	ReferenceType        string                  `json:"reference_type"`
	ReferenceID          string                  `json:"reference_id"`
	Metadata             db.JSON[map[string]any] `json:"metadata"`
	CreatedAt            time.Time               `json:"created_at"`
}

func (CreditLedgerEntry) TableName() string {
	return "credit_ledger"
}

type TopupPackage struct {
	ID             int64     `json:"id"`
	Slug           string    `json:"slug"`
	Name           string    `json:"name"`
	Description    *string   `json:"description"`
	PriceCents     int64     `json:"price_cents"`
	Currency       string    `json:"currency" db:",default"`
	CreditMicroUSD int64     `json:"credit_micro_usd"`
	IsActive       bool      `json:"is_active"`
	SortOrder      int       `json:"sort_order" db:",default"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

type PaymentTransaction struct {
	ID              int64                   `json:"id"`
	UserID          int64                   `json:"user_id"`
	Kind            string                  `json:"kind"`
	TargetID        int64                   `json:"target_id"`
	Provider        string                  `json:"provider"`
	ExternalOrderID string                  `json:"external_order_id"`
	IdempotencyKey  string                  `json:"idempotency_key"`
	AmountCents     int64                   `json:"amount_cents"`
	Currency        string                  `json:"currency" db:",default"`
	Status          string                  `json:"status" db:",default"`
	CheckoutURL     *string                 `json:"checkout_url"`
	RawPayload      db.JSON[map[string]any] `json:"raw_payload"`
	PaidAt          *time.Time              `json:"paid_at"`
	CreatedAt       time.Time               `json:"created_at"`
	UpdatedAt       time.Time               `json:"updated_at"`
}
