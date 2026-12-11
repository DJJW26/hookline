package delivery

import "time"

// ReplayAttempt retains a replay's outcome without its target, secret,
// response body, or raw error.
type ReplayAttempt struct {
	DeliveryID string        `json:"delivery_id"`
	At         time.Time     `json:"at"`
	StatusCode int           `json:"status,omitempty"`
	Duration   time.Duration `json:"duration_ns,omitempty"`
	Failure    string        `json:"failure,omitempty"`
}
