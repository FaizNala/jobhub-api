package models

import (
	"time"

	"go.laravel.com/db"
)

const (
	HunterRoleUser   = "user"
	HunterRoleAgent  = "agent"
	HunterRoleSystem = "system"

	HunterStepPending   = "pending"
	HunterStepRunning   = "running"
	HunterStepCompleted = "completed"
	HunterStepFailed    = "failed"
)

type HunterStatusStep struct {
	ID        string         `json:"id"`
	Label     string         `json:"label"`
	Status    string         `json:"status"`
	Timestamp int64          `json:"timestamp"`
	Meta      map[string]any `json:"meta,omitempty"`
}

type HunterSession struct {
	ID             int64     `json:"id"`
	UserID         int64     `json:"user_id"`
	Title          string    `json:"title" db:",default"`
	LastSnippet    *string   `json:"last_snippet"`
	JobsFoundCount int       `json:"jobs_found_count" db:",default"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

func (HunterSession) TableName() string {
	return "hunter_sessions"
}

type HunterMessage struct {
	ID               int64                       `json:"id"`
	SessionID        int64                       `json:"session_id"`
	Role             string                      `json:"role"`
	Content          string                      `json:"content"`
	Steps            db.JSON[[]HunterStatusStep] `json:"steps"`
	Jobs             db.JSON[[]Vacancy]          `json:"jobs"`
	SuggestedPrompts db.JSON[[]string]           `json:"suggested_prompts"`
	HoldID           *int64                      `json:"hold_id,omitempty"`
	ModelUsed        *string                     `json:"model_used,omitempty"`
	PromptTokens     int64                       `json:"prompt_tokens" db:",default"`
	CompletionTokens int64                       `json:"completion_tokens" db:",default"`
	CachedTokens     int64                       `json:"cached_tokens" db:",default"`
	CostMicroUSD     int64                       `json:"cost_micro_usd" db:",default"`
	IdempotencyKey   *string                     `json:"idempotency_key,omitempty"`
	CreatedAt        time.Time                   `json:"created_at"`
	UpdatedAt        time.Time                   `json:"updated_at"`
}

func (HunterMessage) TableName() string {
	return "hunter_messages"
}
