package internal

// Credit constants
const (
	CreditUnitsPerCredit = int64(1000)
)

// Application stages
const (
	StageScouted   = "scouted"
	StageShortlist = "shortlist"
	StageApplied   = "applied"
	StageInterview = "interview"
	StageOffer     = "offer"
	StageRejected  = "rejected"
)

var ValidStages = []string{
	StageScouted,
	StageShortlist,
	StageApplied,
	StageInterview,
	StageOffer,
	StageRejected,
}

// Job match status
const (
	MatchStatusPending = "pending"
	MatchStatusPassed  = "passed"
	MatchStatusTracked = "tracked"
)

// Resume kinds
const (
	ResumeKindMaster   = "master"
	ResumeKindRole     = "role"
	ResumeKindTailored = "tailored"
)

// Auth providers
const (
	ProviderEmail  = "email"
	ProviderGoogle = "google"
	ProviderApple  = "apple"
)

// Application event types
const (
	EventTypeCreated       = "created"
	EventTypeStageChanged  = "stage_changed"
	EventTypeNoteUpdated   = "note_updated"
	EventTypeEventUpdated  = "event_updated"
	EventTypeResumeUpdated = "resume_updated"
)

// Job status
const (
	JobStatusActive = "active"
	JobStatusClosed = "closed"
)

// Credit ledger reasons
const (
	CreditReasonGrantMonthly   = "grant_monthly"
	CreditReasonGrantBonus     = "grant_bonus"
	CreditReasonPurchase       = "purchase"
	CreditReasonUsage          = "usage"
	CreditReasonSystemRefund   = "system_refund"
	CreditReasonAdminAdjustment = "admin_adjustment"
)

// Apply methods
const (
	ApplyMethodManual  = "manual"
	ApplyMethodAIEmail = "ai_email"
)

// Locales
const (
	LocaleID = "id"
	LocaleEN = "en"
)

// Default timezone
const DefaultTimezone = "UTC"

// Pagination defaults
const (
	DefaultPageSize    = 20
	MaxPageSize        = 100
	DefaultCursorSize  = 32
)
