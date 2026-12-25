package models

import (
	"slices"
	"time"

	"go.laravel.com/auth"
	"go.laravel.com/db"
)

const (
	CVKindBase     = "base"
	CVKindTailored = "tailored"

	TemplateClassicATS       = "classic_ats"
	TemplateModernExecutive  = "modern_executive"
	TemplateCompactTechnical = "compact_technical"
	TemplateEditorialClean   = "editorial_clean"
)

var AllTemplateIDs = []string{
	TemplateClassicATS,
	TemplateModernExecutive,
	TemplateCompactTechnical,
	TemplateEditorialClean,
}

func IsValidTemplateID(id string) bool {
	return slices.Contains(AllTemplateIDs, id)
}

type CVContactOverride struct {
	Email         *string `json:"email,omitempty"`
	Phone         *string `json:"phone,omitempty"`
	Location      *string `json:"location,omitempty"`
	Portfolio     *string `json:"portfolio,omitempty"`
	GitHub        *string `json:"github,omitempty"`
	LinkedIn      *string `json:"linkedin,omitempty"`
	ShowGitHub    *bool   `json:"show_github,omitempty"`
	ShowPortfolio *bool   `json:"show_portfolio,omitempty"`
}

type TailorReportSnapshot struct {
	Verified                 bool     `json:"verified"`
	UnverifiedClaims         []string `json:"unverified_claims,omitempty"`
	DroppedUnknownIDs        []string `json:"dropped_unknown_ids,omitempty"`
	SuggestedSkillsToConfirm []string `json:"suggested_skills_to_confirm,omitempty"`
	Rationale                string   `json:"rationale,omitempty"`
	ATSBeforeScore           int      `json:"ats_before_score"`
	ATSAfterScore            int      `json:"ats_after_score"`
	ModelUsed                string   `json:"model_used,omitempty"`
	VacancyID                int64    `json:"vacancy_id,omitempty"`
	SourceCVID               int64    `json:"source_cv_id,omitempty"`
}

type CVDocument struct {
	ID                     int64                          `json:"id"`
	UserID                 int64                          `json:"user_id"`
	Kind                   string                         `json:"kind" db:",default"`
	Title                  string                         `json:"title" db:",default"`
	TargetRole             string                         `json:"target_role" db:",default"`
	Seniority              *string                        `json:"seniority,omitempty"`
	SalaryMinOverride      *int64                         `json:"salary_min_override,omitempty"`
	WorkplaceTypesOverride *db.JSON[[]string]             `json:"workplace_types_override,omitempty"`
	IsPrimary              bool                           `json:"is_primary"`
	IncludeInMatching      bool                           `json:"include_in_matching"`
	TemplateID             string                         `json:"template_id" db:",default"`
	ContactOverride        *db.JSON[CVContactOverride]    `json:"contact_override,omitempty"`
	TargetVacancyID        *int64                         `json:"target_vacancy_id,omitempty"`
	TargetVacancyTitle     *string                        `json:"target_vacancy_title,omitempty"`
	TargetCompany          *string                        `json:"target_company,omitempty"`
	SourceCVID             *int64                         `json:"source_cv_id,omitempty" db:"source_cv_id"`
	SourceCVVersion        *int                           `json:"source_cv_version,omitempty" db:"source_cv_version"`
	TailoredAt             *time.Time                     `json:"tailored_at,omitempty" db:"tailored_at"`
	LastTailorReport       *db.JSON[TailorReportSnapshot] `json:"last_tailor_report,omitempty" db:"last_tailor_report"`
	Version                int                            `json:"version" db:",default"`
	ArchivedAt             *time.Time                     `json:"archived_at,omitempty"`
	Headline               string                         `json:"headline" db:",default"`
	Summary                string                         `json:"summary" db:",default"`
	Skills                 db.JSON[[]string]              `json:"skills"`
	HardSkills             db.JSON[[]string]              `json:"hard_skills"`
	SoftSkills             db.JSON[[]string]              `json:"soft_skills"`
	Experiences            db.JSON[[]WorkExperience]      `json:"experiences"`
	Projects               db.JSON[[]ProjectItem]         `json:"projects"`
	Organizations          db.JSON[[]OrganizationItem]    `json:"organizations"`
	Education              db.JSON[[]EducationItem]       `json:"education"`
	Certifications         db.JSON[[]CertificationItem]   `json:"certifications"`
	IsReadOnly             bool                           `json:"is_read_only" db:"-"`
	IsVacancyActive        *bool                          `json:"is_vacancy_active,omitempty" db:"-"`
	CreatedAt              time.Time                      `json:"created_at"`
	UpdatedAt              time.Time                      `json:"updated_at"`
}

func (CVDocument) TableName() string {
	return "cv_documents"
}

type CVSnapshotPayload struct {
	FullName       string              `json:"full_name"`
	Location       string              `json:"location"`
	Contact        ContactInfo         `json:"contact"`
	Title          string              `json:"title"`
	TargetRole     string              `json:"target_role"`
	Seniority      *string             `json:"seniority,omitempty"`
	TemplateID     string              `json:"template_id"`
	Headline       string              `json:"headline"`
	Summary        string              `json:"summary"`
	Skills         []string            `json:"skills"`
	HardSkills     []string            `json:"hard_skills"`
	SoftSkills     []string            `json:"soft_skills"`
	Experiences    []WorkExperience    `json:"experiences"`
	Projects       []ProjectItem       `json:"projects"`
	Organizations  []OrganizationItem  `json:"organizations"`
	Education      []EducationItem     `json:"education"`
	Certifications []CertificationItem `json:"certifications"`
}

type CVSnapshot struct {
	ID           int64                      `json:"id"`
	UserID       int64                      `json:"user_id"`
	CVDocumentID *int64                     `json:"cv_document_id,omitempty" db:"cv_document_id"`
	CVVersion    int                        `json:"cv_version" db:"cv_version"`
	Title        string                     `json:"title"`
	TemplateID   string                     `json:"template_id"`
	ContentHash  string                     `json:"content_hash"`
	Snapshot     db.JSON[CVSnapshotPayload] `json:"snapshot"`
	CreatedAt    time.Time                  `json:"created_at"`
}

func (CVSnapshot) TableName() string {
	return "cv_snapshots"
}

func ViewCVDocument(doc *CVDocument) auth.Ability[User] {
	return ownsCVDocument(doc)
}

func UpdateCVDocument(doc *CVDocument) auth.Ability[User] {
	return ownsCVDocument(doc)
}

func DeleteCVDocument(doc *CVDocument) auth.Ability[User] {
	return ownsCVDocument(doc)
}

func ownsCVDocument(doc *CVDocument) auth.Ability[User] {
	return func(user *User) error {
		if user == nil || doc == nil || user.ID != doc.UserID {
			return auth.DenyAsNotFound()
		}
		return nil
	}
}

func ViewCVSnapshot(snap *CVSnapshot) auth.Ability[User] {
	return func(user *User) error {
		if user == nil || snap == nil || user.ID != snap.UserID {
			return auth.DenyAsNotFound()
		}
		return nil
	}
}
