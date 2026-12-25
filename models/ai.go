package models

import (
	"time"

	"go.laravel.com/db"
)

const (
	AITierStandard = "standard"
	AITierDeep     = "deep"
)

// AIModelConfig holds runtime AI model and token-rate settings loaded from environment config.
type AIModelConfig struct {
	ModelID                  string `json:"model_id"`
	Tier                     string `json:"tier"`
	InputMicroUSDPer1M       int64  `json:"input_micro_usd_per_1m"`
	CachedInputMicroUSDPer1M int64  `json:"cached_input_micro_usd_per_1m"`
	OutputMicroUSDPer1M      int64  `json:"output_micro_usd_per_1m"`
	MaxContextTokens         int    `json:"max_context_tokens"`
	MaxOutputTokens          int    `json:"max_output_tokens"`
	MarkupBps                int    `json:"markup_bps"`
	SupportsJSONSchema       bool   `json:"supports_json_schema"`
}

type CVAuditRewrite struct {
	Section          string   `json:"section"`
	TargetType       string   `json:"target_type,omitempty"`
	SourceID         string   `json:"source_id,omitempty"`
	BulletIndex      *int     `json:"bullet_index,omitempty"`
	Original         string   `json:"original"`
	Suggested        string   `json:"suggested"`
	Reason           string   `json:"reason"`
	Verified         *bool    `json:"verified,omitempty"`
	UnverifiedClaims []string `json:"unverified_claims,omitempty"`
}

type CVAuditResult struct {
	OverallScore       int              `json:"overall_score"`
	BaselineScore      *int             `json:"baseline_score,omitempty"`
	ScoreMode          string           `json:"score_mode,omitempty"`
	RubricVersion      string           `json:"rubric_version,omitempty"`
	DeterministicScore *int             `json:"deterministic_score,omitempty"`
	SemanticScore      *int             `json:"semantic_score,omitempty"`
	SemanticChecks     map[string]bool  `json:"semantic_checks,omitempty"`
	DetectedIssues     []string         `json:"detected_issues,omitempty"`
	Summary            string           `json:"summary"`
	Strengths          []string         `json:"strengths"`
	Gaps               []string         `json:"gaps"`
	MissingKeywords    []string         `json:"missing_keywords"`
	BulletRewrites     []CVAuditRewrite `json:"bullet_rewrites"`
}

type CVAudit struct {
	ID               int64                  `json:"id"`
	UserID           int64                  `json:"user_id"`
	VacancyID        *int64                 `json:"vacancy_id"`
	CVDocumentID     *int64                 `json:"cv_document_id,omitempty" db:"cv_document_id"`
	CVVersion        *int                   `json:"cv_version,omitempty" db:"cv_version"`
	CVTitle          *string                `json:"cv_title,omitempty" db:"cv_title"`
	VacancyTitle     *string                `json:"vacancy_title,omitempty" db:"vacancy_title"`
	VacancyCompany   *string                `json:"vacancy_company,omitempty" db:"vacancy_company"`
	AppliedIndices   *db.JSON[[]int]        `json:"applied_indices,omitempty" db:"applied_indices"`
	AppliedCVVersion *int                   `json:"applied_cv_version,omitempty" db:"applied_cv_version"`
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
