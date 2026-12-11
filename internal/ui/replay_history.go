package ui

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/DJJW26/hookline/internal/delivery"
	"github.com/DJJW26/hookline/internal/replay"
	"github.com/DJJW26/hookline/internal/style"
)

const replayAttemptsPerDelivery = 20

func (m *Model) rememberReplayAttempt(attempt delivery.ReplayAttempt, live bool) {
	id := attempt.DeliveryID
	attempts, exists := m.replayAttempts[id]
	if !exists && len(m.replayAttempts) >= maxSessionItems {
		if !live {
			return
		}
		// Prefer live results when the older pages have filled the index.
		var oldest string
		for candidate, history := range m.replayAttempts {
			if oldest == "" || history[0].At.Before(m.replayAttempts[oldest][0].At) {
				oldest = candidate
			}
		}
		delete(m.replayAttempts, oldest)
	}
	i := sort.Search(len(attempts), func(i int) bool { return !attempts[i].At.After(attempt.At) })
	if i >= replayAttemptsPerDelivery {
		return
	}
	// An outstanding preview can still hold the previous slice.
	attempts = slices.Insert(slices.Clone(attempts), i, attempt)
	m.replayAttempts[id] = attempts[:min(len(attempts), replayAttemptsPerDelivery)]
}

func lastHTTPAttempt(attempts []delivery.ReplayAttempt) replay.Result {
	for _, attempt := range attempts {
		if attempt.StatusCode != 0 {
			return replay.Result{StatusCode: attempt.StatusCode, Duration: attempt.Duration}
		}
	}
	return replay.Result{}
}

func renderReplayAttempts(st style.Styles, attempts []delivery.ReplayAttempt, width int) string {
	if len(attempts) == 0 {
		return ""
	}
	var out strings.Builder
	out.WriteString("\n\n" + st.PanelTitle.Render("Recent replay attempts"))
	for _, attempt := range attempts {
		result := attempt.Failure
		if attempt.StatusCode != 0 {
			result = fmt.Sprintf("HTTP %d · %s", attempt.StatusCode, attempt.Duration.Round(time.Millisecond))
		}
		out.WriteByte('\n')
		out.WriteString(st.Wrap(attempt.At.Local().Format("Jan 02 15:04:05")+" · "+result, width))
	}
	return out.String()
}
