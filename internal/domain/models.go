package domain

import "time"

const (
	ChannelTelegram = "telegram"

	OccurrencePending   = "pending"
	OccurrenceDone      = "done"
	OccurrenceCancelled = "cancelled"

	JobPending   = "pending"
	JobClaimed   = "claimed"
	JobSent      = "sent"
	JobSkipped   = "skipped"
	JobFailed    = "failed"
	JobCancelled = "cancelled"

	ConnectionConnected      = "connected"
	ConnectionNeedsAttention = "needs_attention"
	ConnectionDisconnected   = "disconnected"

	MaxDurationDays       = 365
	MaxTimesPerDay        = 10
	MaxOccurrencesPerPlan = 1000
	MaxNudges             = 10
	MinNudgeInterval      = 5
	MaxNudgeInterval      = 720
	MaxTitleRunes         = 120
	MaxDescriptionRunes   = 1500
	MaxCategoryNameRunes  = 40
)

type ValidationError struct {
	Field   string
	Message string
}

func (e *ValidationError) Error() string { return e.Message }

type ConflictError struct {
	Message string
}

func (e *ConflictError) Error() string { return e.Message }

type User struct {
	ID                string `json:"id"`
	TelegramUserID    int64  `json:"telegram_user_id"`
	TelegramUsername  string `json:"telegram_username"`
	FirstName         string `json:"first_name"`
	LastName          string `json:"last_name"`
	Timezone          string `json:"timezone"`
	QuietStart        string `json:"quiet_start"`
	QuietEnd          string `json:"quiet_end"`
	TelegramConnected bool   `json:"telegram_connected"`
	TelegramStatus    string `json:"telegram_status,omitempty"`
	CreatedAt         string `json:"created_at"`
	UpdatedAt         string `json:"updated_at"`
}

type ChannelConnection struct {
	ID         string `json:"id"`
	UserID     string `json:"user_id"`
	Channel    string `json:"channel"`
	ExternalID string `json:"external_id"`
	Username   string `json:"username"`
	Status     string `json:"status"`
	CreatedAt  string `json:"created_at"`
	UpdatedAt  string `json:"updated_at"`
}

type CategoryCounts struct {
	Plans   int `json:"plans"`
	Pending int `json:"pending"`
	Overdue int `json:"overdue"`
}

type Category struct {
	ID        string         `json:"id"`
	Name      string         `json:"name"`
	Color     string         `json:"color"`
	Icon      string         `json:"icon"`
	Position  int            `json:"position"`
	Counts    CategoryCounts `json:"counts"`
	CreatedAt string         `json:"created_at"`
	UpdatedAt string         `json:"updated_at"`
}

type CategoryRef struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Color string `json:"color"`
	Icon  string `json:"icon"`
}

type CategoryInput struct {
	Name  string `json:"name"`
	Color string `json:"color"`
	Icon  string `json:"icon"`
}

type PlanCounts struct {
	Total     int `json:"total"`
	Pending   int `json:"pending"`
	Done      int `json:"done"`
	Cancelled int `json:"cancelled"`
	Overdue   int `json:"overdue"`
}

type Plan struct {
	ID                   string       `json:"id"`
	CategoryID           string       `json:"category_id"`
	Category             CategoryRef  `json:"category"`
	Title                string       `json:"title"`
	Description          string       `json:"description"`
	StartDate            string       `json:"start_date"`
	DurationDays         int          `json:"duration_days"`
	Times                []string     `json:"times"`
	Timezone             string       `json:"timezone"`
	NudgeIntervalMinutes int          `json:"nudge_interval_minutes"`
	MaxNudges            int          `json:"max_nudges"`
	Counts               PlanCounts   `json:"counts"`
	NextOccurrenceAt     *string      `json:"next_occurrence_at"`
	Occurrences          []Occurrence `json:"occurrences,omitempty"`
	CreatedAt            string       `json:"created_at"`
	UpdatedAt            string       `json:"updated_at"`
}

type PlanInput struct {
	CategoryID           string   `json:"category_id"`
	Title                string   `json:"title"`
	Description          string   `json:"description"`
	StartDate            string   `json:"start_date"`
	DurationDays         int      `json:"duration_days"`
	Times                []string `json:"times"`
	Timezone             string   `json:"timezone"`
	NudgeIntervalMinutes int      `json:"nudge_interval_minutes"`
	MaxNudges            int      `json:"max_nudges"`
}

type Preview struct {
	Total       int                 `json:"total"`
	SkippedPast int                 `json:"skipped_past"`
	Occurrences []PreviewOccurrence `json:"occurrences"`
}

type PreviewOccurrence struct {
	LocalDate   string `json:"local_date"`
	LocalTime   string `json:"local_time"`
	ScheduledAt string `json:"scheduled_at"`
}

type Occurrence struct {
	ID                   string      `json:"id"`
	PlanID               string      `json:"plan_id"`
	UserID               string      `json:"-"`
	CreatedAt            string      `json:"-"`
	PlanTitle            string      `json:"plan_title"`
	PlanDescription      string      `json:"plan_description"`
	PlanTimezone         string      `json:"plan_timezone"`
	PlanDurationDays     int         `json:"plan_duration_days"`
	NudgeIntervalMinutes int         `json:"nudge_interval_minutes"`
	MaxNudges            int         `json:"max_nudges"`
	Category             CategoryRef `json:"category"`
	LocalDate            string      `json:"local_date"`
	LocalTime            string      `json:"local_time"`
	ScheduledAt          string      `json:"scheduled_at"`
	Status               string      `json:"status"`
	CompletedAt          *string     `json:"completed_at"`
	CompletedVia         *string     `json:"completed_via"`
	CancelledAt          *string     `json:"cancelled_at"`
}

type NotificationJob struct {
	ID             string
	OccurrenceID   string
	UserID         string
	Channel        string
	Kind           string
	AttemptNo      int
	DueAt          string
	Status         string
	SendAttempts   int
	ClaimToken     string
	LeaseExpiresAt string
}

type GeneratedOccurrence struct {
	LocalDate   string
	LocalTime   string
	ScheduledAt time.Time
}

func FormatTime(t time.Time) string {
	return t.UTC().Truncate(time.Second).Format(time.RFC3339)
}

func ParseTime(value string) (time.Time, error) {
	return time.Parse(time.RFC3339, value)
}
