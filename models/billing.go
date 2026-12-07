package models

import "time"

const (
	PlanSlugFree = "free"
	PlanSlugPro  = "pro"

	SubscriptionStatusActive = "active"

	MicroUSDPerCredit int64 = 1000
)

type Plan struct {
	ID                       int64     `json:"id"`
	Slug                     string    `json:"slug"`
	Name                     string    `json:"name"`
	MonthlyAllowanceMicroUSD int64     `json:"monthly_allowance_micro_usd"`
	MaxContextTokens         int       `json:"max_context_tokens"`
	IsActive                 bool      `json:"is_active"`
	CreatedAt                time.Time `json:"created_at"`
	UpdatedAt                time.Time `json:"updated_at"`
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
