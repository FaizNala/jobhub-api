package models

import (
	"time"

	"go.laravel.com/db"
)

type ContactInfo struct {
	Email     string  `json:"email"`
	Phone     *string `json:"phone,omitempty"`
	Location  string  `json:"location"`
	Portfolio *string `json:"portfolio,omitempty"`
	GitHub    *string `json:"github,omitempty"`
	LinkedIn  *string `json:"linkedin,omitempty"`
}

type JobPreferences struct {
	TargetRoles     []string `json:"target_roles"`
	MinCompensation string   `json:"min_compensation"`
	SalaryMin       *int64   `json:"salary_min,omitempty"`
	SalaryCurrency  string   `json:"salary_currency,omitempty"`
	SalaryPeriod    string   `json:"salary_period,omitempty"`
	WorkModels      []string `json:"work_models"`
	TargetLocations []string `json:"target_locations"`
}

type WorkExperience struct {
	ID         string   `json:"id"`
	Company    string   `json:"company"`
	Role       string   `json:"role"`
	Period     string   `json:"period"`
	Location   *string  `json:"location,omitempty"`
	Highlights []string `json:"highlights"`
}

type ProjectItem struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Role        string   `json:"role"`
	Period      string   `json:"period"`
	TechStack   []string `json:"tech_stack"`
	Description *string  `json:"description,omitempty"`
	Overview    *string  `json:"overview,omitempty"`
	Highlights  []string `json:"highlights"`
	URL         *string  `json:"url,omitempty"`
}

type OrganizationItem struct {
	ID           string   `json:"id"`
	Organization string   `json:"organization"`
	Role         string   `json:"role"`
	Period       string   `json:"period"`
	Description  string   `json:"description"`
	Highlights   []string `json:"highlights,omitempty"`
}

type EducationItem struct {
	ID         string   `json:"id"`
	School     string   `json:"school"`
	Degree     string   `json:"degree"`
	Field      *string  `json:"field,omitempty"`
	Year       string   `json:"year"`
	GPA        *string  `json:"gpa,omitempty"`
	Highlights []string `json:"highlights,omitempty"`
}

type CertificationItem struct {
	ID            string  `json:"id"`
	Name          string  `json:"name"`
	Issuer        string  `json:"issuer"`
	IssueDate     string  `json:"issue_date"`
	CredentialURL *string `json:"credential_url,omitempty"`
}

type CandidateProfile struct {
	ID             int64                        `json:"id"`
	UserID         int64                        `json:"user_id"`
	FullName       string                       `json:"full_name"`
	Location       string                       `json:"location"`
	Contact        *db.JSON[ContactInfo]        `json:"contact,omitempty"`
	Preferences    *db.JSON[JobPreferences]     `json:"preferences,omitempty"`
	Headline       string                       `json:"headline" db:"-"`
	Summary        string                       `json:"summary" db:"-"`
	Skills         db.JSON[[]string]            `json:"skills" db:"-"`
	HardSkills     db.JSON[[]string]            `json:"hard_skills" db:"-"`
	SoftSkills     db.JSON[[]string]            `json:"soft_skills" db:"-"`
	Experiences    db.JSON[[]WorkExperience]    `json:"experiences" db:"-"`
	Projects       db.JSON[[]ProjectItem]       `json:"projects" db:"-"`
	Organizations  db.JSON[[]OrganizationItem]  `json:"organizations" db:"-"`
	Education      db.JSON[[]EducationItem]     `json:"education" db:"-"`
	Certifications db.JSON[[]CertificationItem] `json:"certifications" db:"-"`
	CreatedAt      time.Time                    `json:"created_at"`
	UpdatedAt      time.Time                    `json:"updated_at"`
}

func (CandidateProfile) TableName() string {
	return "candidate_profiles"
}
