package models

import (
	"time"

	"go.laravel.com/auth"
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

type HunterSessionFocus struct {
	Kind           string `json:"kind,omitempty"`
	PipelineItemID int64  `json:"pipeline_item_id,omitempty"`
	VacancyID      int64  `json:"vacancy_id,omitempty"`
	Label          string `json:"label,omitempty"`
	CVDocumentID   int64  `json:"cv_document_id,omitempty"`
	CVLabel        string `json:"cv_label,omitempty"`
	AuditID        int64  `json:"audit_id,omitempty"`
}

type HunterMessageContext struct {
	AttachmentName string              `json:"attachment_name,omitempty"`
	Focus          *HunterSessionFocus `json:"focus,omitempty"`
}

type HunterSession struct {
	ID             int64                        `json:"id"`
	UserID         int64                        `json:"user_id"`
	Title          string                       `json:"title" db:",default"`
	LastSnippet    *string                      `json:"last_snippet"`
	JobsFoundCount int                          `json:"jobs_found_count" db:",default"`
	FocusContext   *db.JSON[HunterSessionFocus] `json:"focus_context,omitempty"`
	CreatedAt      time.Time                    `json:"created_at"`
	UpdatedAt      time.Time                    `json:"updated_at"`
}

func (HunterSession) TableName() string {
	return "hunter_sessions"
}

func ViewHunterSession(session *HunterSession) auth.Ability[User] {
	return ownsHunterSession(session)
}

func UpdateHunterSession(session *HunterSession) auth.Ability[User] {
	return ownsHunterSession(session)
}

func DeleteHunterSession(session *HunterSession) auth.Ability[User] {
	return ownsHunterSession(session)
}

func ownsHunterSession(session *HunterSession) auth.Ability[User] {
	return func(user *User) error {
		if user == nil || session == nil || user.ID != session.UserID {
			return auth.DenyAsNotFound()
		}
		return nil
	}
}

type HunterMessage struct {
	ID               int64                          `json:"id"`
	SessionID        int64                          `json:"session_id"`
	Role             string                         `json:"role"`
	Content          string                         `json:"content"`
	Steps            db.JSON[[]HunterStatusStep]    `json:"steps"`
	Jobs             db.JSON[[]Vacancy]             `json:"jobs"`
	SuggestedPrompts db.JSON[[]string]              `json:"suggested_prompts"`
	ContextMeta      *db.JSON[HunterMessageContext] `json:"context_meta,omitempty"`
	HoldID           *int64                         `json:"hold_id,omitempty"`
	ModelUsed        *string                        `json:"model_used,omitempty"`
	PromptTokens     int64                          `json:"prompt_tokens" db:",default"`
	CompletionTokens int64                          `json:"completion_tokens" db:",default"`
	CachedTokens     int64                          `json:"cached_tokens" db:",default"`
	CostMicroUSD     int64                          `json:"cost_micro_usd" db:",default"`
	IdempotencyKey   *string                        `json:"idempotency_key,omitempty"`
	CreatedAt        time.Time                      `json:"created_at"`
	UpdatedAt        time.Time                      `json:"updated_at"`
}

func (HunterMessage) TableName() string {
	return "hunter_messages"
}
