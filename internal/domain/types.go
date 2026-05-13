package domain

import (
	"errors"
	"time"

	"forgelink/internal/events"
)

const (
	DeliveryPending    = "pending"
	DeliveryRunning    = "running"
	DeliverySucceeded  = "succeeded"
	DeliveryFailed     = "failed"
	DeliveryDeadLetter = "dead_letter"
	DeliverySkipped    = "skipped"

	AttemptRunning   = "running"
	AttemptSucceeded = "succeeded"
	AttemptFailed    = "failed"
	AttemptTimeout   = "timeout"
	AttemptCanceled  = "canceled"
)

type Delivery struct {
	ID                 string         `json:"id"`
	EventID            string         `json:"event_id"`
	ReplayOfDeliveryID string         `json:"replay_of_delivery_id,omitempty"`
	DestinationID      string         `json:"destination_id"`
	Adapter            string         `json:"adapter"`
	State              string         `json:"state"`
	Attempts           int            `json:"attempts"`
	MaxAttempts        int            `json:"max_attempts"`
	NextAttemptAt      *time.Time     `json:"next_attempt_at,omitempty"`
	CreatedAt          time.Time      `json:"created_at"`
	UpdatedAt          time.Time      `json:"updated_at"`
	LastError          string         `json:"last_error,omitempty"`
	RequestSummary     map[string]any `json:"request_summary,omitempty"`
	ResponseSummary    map[string]any `json:"response_summary,omitempty"`
	ExternalID         string         `json:"external_id,omitempty"`
	AttemptsList       []*Attempt     `json:"attempts_list,omitempty"`
}

type Attempt struct {
	ID              string         `json:"id"`
	DeliveryID      string         `json:"delivery_id"`
	AttemptNumber   int            `json:"attempt_number"`
	StartedAt       time.Time      `json:"started_at"`
	FinishedAt      *time.Time     `json:"finished_at,omitempty"`
	State           string         `json:"state"`
	Error           string         `json:"error,omitempty"`
	RequestSummary  map[string]any `json:"request_summary,omitempty"`
	ResponseSummary map[string]any `json:"response_summary,omitempty"`
}

type DeliveryTransition struct {
	From            string
	To              string
	Error           string
	NextAttemptAt   *time.Time
	RequestSummary  map[string]any
	ResponseSummary map[string]any
	ExternalID      string
}

type EventFilter struct {
	RepoConfigID string
	Status       string
	EventName    string
	Branch       string
	Tag          string
	Actor        string
	From         string
	To           string
}

type DeliveryFilter struct {
	RepoConfigID  string
	EventID       string
	DestinationID string
	Adapter       string
	State         string
	From          string
	To            string
}

type Pagination struct {
	Page  int
	Limit int
}

type EventPage struct {
	Items []*events.Event `json:"items"`
	Page  int             `json:"page"`
	Limit int             `json:"limit"`
	Total int64           `json:"total"`
}

type DeliveryPage struct {
	Items []*Delivery `json:"items"`
	Page  int         `json:"page"`
	Limit int         `json:"limit"`
	Total int64       `json:"total"`
}

type StatusReport struct {
	ID           string    `json:"id"`
	EventID      string    `json:"event_id"`
	DeliveryID   string    `json:"delivery_id,omitempty"`
	RepoConfigID string    `json:"repo_config_id"`
	SHA          string    `json:"sha"`
	Context      string    `json:"context"`
	State        string    `json:"state"`
	TargetURL    string    `json:"target_url,omitempty"`
	Description  string    `json:"description"`
	CreatedAt    time.Time `json:"created_at"`
	LastError    string    `json:"last_error,omitempty"`
}

type AuditEntry struct {
	ID        string         `json:"id"`
	EventID   string         `json:"event_id,omitempty"`
	ActorType string         `json:"actor_type"`
	ActorID   string         `json:"actor_id"`
	Level     string         `json:"level"`
	Message   string         `json:"message"`
	Metadata  map[string]any `json:"metadata,omitempty"`
	CreatedAt time.Time      `json:"created_at"`
}

type Metrics struct {
	EventsTotal          int64 `json:"events_total"`
	DeliveriesPending    int64 `json:"deliveries_pending"`
	DeliveriesRunning    int64 `json:"deliveries_running"`
	DeliveriesFailed     int64 `json:"deliveries_failed"`
	DeliveriesDeadLetter int64 `json:"deliveries_dead_letter"`
	QueueDepth           int64 `json:"queue_depth"`
}

func ValidateDeliveryTransition(from, to string) error {
	allowed := map[string][]string{
		DeliveryPending: {DeliveryRunning, DeliverySkipped},
		DeliveryRunning: {DeliveryPending, DeliverySucceeded, DeliveryFailed, DeliveryDeadLetter},
	}
	for _, candidate := range allowed[from] {
		if candidate == to {
			return nil
		}
	}
	return errors.New("invalid delivery state transition " + from + " -> " + to)
}

func ValidateAttemptTransition(from, to string) error {
	if from != AttemptRunning {
		return errors.New("invalid attempt state transition " + from + " -> " + to)
	}
	switch to {
	case AttemptSucceeded, AttemptFailed, AttemptTimeout, AttemptCanceled:
		return nil
	default:
		return errors.New("invalid attempt state transition " + from + " -> " + to)
	}
}
