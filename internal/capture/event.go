package capture

import "github.com/DJJW26/hookline/internal/delivery"

// Event carries the history outcome of an accepted delivery.
type Event struct {
	Delivery          delivery.Delivery
	HistoryError      error
	HistoryGeneration uint64
}
