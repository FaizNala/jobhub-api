package models

import (
	"database/sql"
	"encoding/json"
	"time"

	"github.com/lib/pq"
)

type Job struct {
	ID               string          `json:"id" db:"id"`
	CompanyID        string          `json:"company_id" db:"company_id"`
	Title            string          `json:"title" db:"title"`
	Description      sql.NullString  `json:"description" db:"description"`
	Location         sql.NullString  `json:"location" db:"location"`
	WorkModel        sql.NullString  `json:"work_model" db:"work_model"`
	SalaryMin        sql.NullInt64   `json:"salary_min" db:"salary_min"`
	SalaryMax        sql.NullInt64   `json:"salary_max" db:"salary_max"`
	Currency         sql.NullString  `json:"currency" db:"currency"`
	Seniority        sql.NullString  `json:"seniority" db:"seniority"`
	ApplyURL         sql.NullString  `json:"apply_url" db:"apply_url"`
	Source           sql.NullString  `json:"source" db:"source"`
	SourceURL        sql.NullString  `json:"source_url" db:"source_url"`
	ExternalID       sql.NullString  `json:"external_id" db:"external_id"`
	ContentHash      sql.NullString  `json:"content_hash" db:"content_hash"`
	Status           string          `json:"status" db:"status"`
	PostedAt         sql.NullTime    `json:"posted_at" db:"posted_at"`
	ExpiresAt        sql.NullTime    `json:"expires_at" db:"expires_at"`
	Tags             pq.StringArray  `json:"tags" db:"tags"`
	InterviewStages  json.RawMessage `json:"interview_stages" db:"interview_stages"`
	CreatedAt        time.Time       `json:"created_at" db:"created_at"`
	UpdatedAt        time.Time       `json:"updated_at" db:"updated_at"`
}

type JobMatch struct {
	ID        string          `json:"id" db:"id"`
	UserID    string          `json:"user_id" db:"user_id"`
	JobID     string          `json:"job_id" db:"job_id"`
	Score     float64         `json:"score" db:"score"`
	Reasons   json.RawMessage `json:"reasons" db:"reasons"`
	DeckDate  string          `json:"deck_date" db:"deck_date"`
	Status    string          `json:"status" db:"status"`
	ActedAt   sql.NullTime    `json:"acted_at" db:"acted_at"`
	CreatedAt time.Time       `json:"created_at" db:"created_at"`
	UpdatedAt time.Time       `json:"updated_at" db:"updated_at"`
}

type Application struct {
	ID         string         `json:"id" db:"id"`
	UserID     string         `json:"user_id" db:"user_id"`
	JobID      string         `json:"job_id" db:"job_id"`
	ResumeID   sql.NullString `json:"resume_id" db:"resume_id"`
	Stage      string         `json:"stage" db:"stage"`
	ApplyMethod sql.NullString `json:"apply_method" db:"apply_method"`
	Notes      sql.NullString `json:"notes" db:"notes"`
	NextEventAt sql.NullTime  `json:"next_event_at" db:"next_event_at"`
	AppliedAt  sql.NullTime   `json:"applied_at" db:"applied_at"`
	CreatedAt  time.Time      `json:"created_at" db:"created_at"`
	UpdatedAt  time.Time      `json:"updated_at" db:"updated_at"`
}

type ApplicationEvent struct {
	ID            string          `json:"id" db:"id"`
	ApplicationID string          `json:"application_id" db:"application_id"`
	Type          string          `json:"type" db:"type"`
	FromStage     sql.NullString  `json:"from_stage" db:"from_stage"`
	ToStage       sql.NullString  `json:"to_stage" db:"to_stage"`
	Payload       json.RawMessage `json:"payload" db:"payload"`
	CreatedAt     time.Time       `json:"created_at" db:"created_at"`
}

type DeckQuota struct {
	UserID     string    `json:"user_id" db:"user_id"`
	PeriodDate string    `json:"period_date" db:"period_date"`
	Used       int       `json:"used" db:"used"`
	LimitCount int       `json:"limit_count" db:"limit_count"`
}

func (dq *DeckQuota) Remaining() int {
	remaining := dq.LimitCount - dq.Used
	if remaining < 0 {
		return 0
	}
	return remaining
}

type Resume struct {
	ID            string          `json:"id" db:"id"`
	UserID        string          `json:"user_id" db:"user_id"`
	Kind          string          `json:"kind" db:"kind"`
	TargetRole    sql.NullString  `json:"target_role" db:"target_role"`
	JobID         sql.NullString  `json:"job_id" db:"job_id"`
	ParentID      sql.NullString  `json:"parent_id" db:"parent_id"`
	Title         string          `json:"title" db:"title"`
	Content       json.RawMessage `json:"content" db:"content"`
	SourceFileKey sql.NullString  `json:"source_file_key" db:"source_file_key"`
	StrengthScore sql.NullInt16   `json:"strength_score" db:"strength_score"`
	CreatedAt     time.Time       `json:"created_at" db:"created_at"`
	UpdatedAt     time.Time       `json:"updated_at" db:"updated_at"`
}
