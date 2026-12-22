package models

import (
	"time"

	"go.laravel.com/db"
)

const (
	AITierStandard = "standard"
	AITierDeep     = "deep"
)

type AIModelPricing struct {
	ModelID                  string            `json:"model_id"`
	FallbackModels           db.JSON[[]string] `json:"fallback_models"`
	Tier                     string            `json:"tier"`
	InputMicroUSDPer1M       int64             `json:"input_micro_usd_per_1m"`
	CachedInputMicroUSDPer1M int64             `json:"cached_input_micro_usd_per_1m"`
	OutputMicroUSDPer1M      int64             `json:"output_micro_usd_per_1m"`
	MaxContextTokens         int               `json:"max_context_tokens"`
	MaxOutputTokens          int               `json:"max_output_tokens"`
	MarkupBps                int               `json:"markup_bps"`
	SupportsJSONSchema       bool              `json:"supports_json_schema"`
}

type CVAuditRewrite struct {
	Section   string `json:"section"`
	Original  string `json:"original"`
	Suggested string `json:"suggested"`
	Reason    string `json:"reason"`
}

type CVAuditResult struct {
	OverallScore    int              `json:"overall_score"`
	Summary         string           `json:"summary"`
	Strengths       []string         `json:"strengths"`
	Gaps            []string         `json:"gaps"`
	MissingKeywords []string         `json:"missing_keywords"`
	BulletRewrites  []CVAuditRewrite `json:"bullet_rewrites"`
}

type CVAudit struct {
	ID               int64                  `json:"id"`
	UserID           int64                  `json:"user_id"`
	VacancyID        *int64                 `json:"vacancy_id"`
	CVDocumentID     *int64                 `json:"cv_document_id,omitempty" db:"cv_document_id"`
	CVVersion        *int                   `json:"cv_version,omitempty" db:"cv_version"`
	HoldID           *int64                 `json:"hold_id"`
	Tier             string                 `json:"tier"`
	ModelUsed        string                 `json:"model_used"`
	IdempotencyKey   *string                `json:"idempotency_key,omitempty"`
	Result           db.JSON[CVAuditResult] `json:"result"`
	PromptTokens     int64                  `json:"prompt_tokens" db:",default"`
	CompletionTokens int64                  `json:"completion_tokens" db:",default"`
	CachedTokens     int64                  `json:"cached_tokens" db:",default"`
	CostMicroUSD     int64                  `json:"cost_micro_usd" db:",default"`
	CreatedAt        time.Time              `json:"created_at"`
	UpdatedAt        time.Time              `json:"updated_at"`
}

func (CVAudit) TableName() string {
	return "cv_audits"
}
