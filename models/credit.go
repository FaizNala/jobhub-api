package models

import (
	"database/sql"
	"encoding/json"
	"time"

	"github.com/lib/pq"
)

type Preference struct {
	UserID    string          `json:"user_id" db:"user_id"`
	TargetRoles pq.StringArray `json:"target_roles" db:"target_roles"`
	WorkModels pq.StringArray `json:"work_models" db:"work_models"`
	Locations json.RawMessage `json:"locations" db:"locations"`
	SalaryMin sql.NullInt64   `json:"salary_min" db:"salary_min"`
	SalaryMax sql.NullInt64   `json:"salary_max" db:"salary_max"`
	Currency  sql.NullString  `json:"currency" db:"currency"`
	UpdatedAt time.Time       `json:"updated_at" db:"updated_at"`
}

type CreditAccount struct {
	UserID     string    `json:"user_id" db:"user_id"`
	Balance    int64     `json:"balance" db:"balance"`
	HeldUnits  int64     `json:"held_units" db:"held_units"`
	PeriodStart sql.NullTime `json:"period_start" db:"period_start"`
	PeriodEnd  sql.NullTime `json:"period_end" db:"period_end"`
	UpdatedAt  time.Time `json:"updated_at" db:"updated_at"`
}

// AvailableCredits returns balance - held_units
func (ca *CreditAccount) AvailableUnits() int64 {
	available := ca.Balance - ca.HeldUnits
	if available < 0 {
		return 0
	}
	return available
}

// AvailableCredits in display format (units / 1000)
func (ca *CreditAccount) AvailableCredits() float64 {
	return float64(ca.AvailableUnits()) / 1000.0
}

// Credits returns balance in display format (units / 1000)
func (ca *CreditAccount) Credits() float64 {
	return float64(ca.Balance) / 1000.0
}

// Held returns held_units in display format (units / 1000)
func (ca *CreditAccount) Held() float64 {
	return float64(ca.HeldUnits) / 1000.0
}

type CreditLedger struct {
	ID             string         `json:"id" db:"id"`
	UserID         string         `json:"user_id" db:"user_id"`
	Delta          int64          `json:"delta" db:"delta"`
	Reason         string         `json:"reason" db:"reason"`
	RefType        sql.NullString `json:"ref_type" db:"ref_type"`
	RefID          sql.NullString `json:"ref_id" db:"ref_id"`
	IdempotencyKey string         `json:"-" db:"idempotency_key"`
	CreatedAt      time.Time      `json:"created_at" db:"created_at"`
	UpdatedAt      time.Time      `json:"updated_at" db:"updated_at"`
}

// Credits returns delta in display format (units / 1000)
func (cl *CreditLedger) Credits() float64 {
	return float64(cl.Delta) / 1000.0
}

type LLMUsage struct {
	ID                  string         `json:"id" db:"id"`
	UserID              sql.NullString `json:"user_id" db:"user_id"`
	ConversationID      sql.NullString `json:"conversation_id" db:"conversation_id"`
	MessageID           sql.NullString `json:"message_id" db:"message_id"`
	Feature             string         `json:"feature" db:"feature"`
	Provider            string         `json:"provider" db:"provider"`
	ModelID             string         `json:"model_id" db:"model_id"`
	RateID              string         `json:"rate_id" db:"rate_id"`
	InputTokens         int            `json:"input_tokens" db:"input_tokens"`
	OutputTokens        int            `json:"output_tokens" db:"output_tokens"`
	CacheWriteTokens    int            `json:"cache_write_tokens" db:"cache_write_tokens"`
	CacheReadTokens     int            `json:"cache_read_tokens" db:"cache_read_tokens"`
	ContextTokens       int            `json:"context_tokens" db:"context_tokens"`
	CreditsChargedUnits int64          `json:"credits_charged_units" db:"credits_charged_units"`
	CostUSDMicro        int64          `json:"cost_usd_micro" db:"cost_usd_micro"`
	ProviderRequestID   sql.NullString `json:"provider_request_id" db:"provider_request_id"`
	IdempotencyKey      string         `json:"-" db:"idempotency_key"`
	Status              string         `json:"status" db:"status"`
	LatencyMS           sql.NullInt32  `json:"latency_ms" db:"latency_ms"`
	CreatedAt           time.Time      `json:"created_at" db:"created_at"`
	UpdatedAt           time.Time      `json:"updated_at" db:"updated_at"`
}

// Credits returns credits_charged_units in display format
func (lu *LLMUsage) Credits() float64 {
	return float64(lu.CreditsChargedUnits) / 1000.0
}

// CostUSD returns cost in USD
func (lu *LLMUsage) CostUSD() float64 {
	return float64(lu.CostUSDMicro) / 1000000.0
}
