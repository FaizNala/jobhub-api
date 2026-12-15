package models

import "time"

const (
	ScrapeTargetStatusActive = "active"
	ScrapeTargetStatusPaused = "paused"
)

type ScrapeTarget struct {
	ID              int64      `json:"id"`
	Query           string     `json:"query"`
	Location        string     `json:"location" db:",default"`
	CountryCode     *string    `json:"country_code,omitempty"`
	WorkplaceType   *string    `json:"workplace_type,omitempty"`
	Category        *string    `json:"category,omitempty"`
	TargetKey       string     `json:"target_key"`
	IsBaseline      bool       `json:"is_baseline" db:",default"`
	DemandCount     int        `json:"demand_count" db:",default"`
	CooldownHours   int        `json:"cooldown_hours" db:",default"`
	Status          string     `json:"status" db:",default"`
	LastRequestedAt time.Time  `json:"last_requested_at"`
	LastSyncedAt    *time.Time `json:"last_synced_at,omitempty"`
	NextSyncAt      *time.Time `json:"next_sync_at,omitempty"`
	LastError       *string    `json:"last_error,omitempty"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
}

func (ScrapeTarget) TableName() string {
	return "scrape_targets"
}
