package models

import (
	"time"

	"go.laravel.com/auth"
	"go.laravel.com/db"
)

const (
	StageScouted      = "scouted"
	StageShortlisted  = "shortlisted"
	StageApplied      = "applied"
	StageInterviewing = "interviewing"
	StageOffered      = "offered"
	StageRejected     = "rejected"
)

type PipelineEmailDraft struct {
	To      string `json:"to,omitempty"`
	Subject string `json:"subject,omitempty"`
	Body    string `json:"body,omitempty"`
}

type PipelineItem struct {
	ID                int64                        `json:"id"`
	UserID            int64                        `json:"user_id"`
	VacancyID         int64                        `json:"vacancy_id"`
	Stage             string                       `json:"stage" db:",default"`
	AppliedDate       *string                      `json:"applied_date"`
	NextInterviewDate *string                      `json:"next_interview_date"`
	Notes             db.JSON[[]string]            `json:"notes"`
	EmailDraft        *db.JSON[PipelineEmailDraft] `json:"email_draft,omitempty"`
	ATSScore          *int                         `json:"ats_score"`
	CreatedAt         time.Time                    `json:"created_at"`
	UpdatedAt         time.Time                    `json:"updated_at"`

	Vacancy *Vacancy `json:"vacancy,omitzero" model:"belongs_to"`
}

func (PipelineItem) TableName() string {
	return "pipeline_items"
}

func ViewPipelineItem(item *PipelineItem) auth.Ability[User] {
	return ownsPipelineItem(item)
}

func UpdatePipelineItem(item *PipelineItem) auth.Ability[User] {
	return ownsPipelineItem(item)
}

func DeletePipelineItem(item *PipelineItem) auth.Ability[User] {
	return ownsPipelineItem(item)
}

func ownsPipelineItem(item *PipelineItem) auth.Ability[User] {
	return func(user *User) error {
		if user == nil || item == nil || user.ID != item.UserID {
			return auth.DenyAsNotFound()
		}
		return nil
	}
}
