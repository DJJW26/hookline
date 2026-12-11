package replay

import (
	"context"
	"errors"
	"time"

	"github.com/DJJW26/hookline/internal/delivery"
)

// Summarize returns the replay outcome safe to retain in history.
func Summarize(id string, at time.Time, result Result, err error) delivery.ReplayAttempt {
	attempt := delivery.ReplayAttempt{DeliveryID: id, At: at, StatusCode: result.StatusCode, Duration: result.Duration}
	switch {
	case errors.Is(err, context.Canceled):
		attempt.Failure = "canceled"
	case errors.Is(err, context.DeadlineExceeded):
		attempt.Failure = "timed out"
	case err != nil:
		attempt.Failure = "failed"
	}
	return attempt
}
