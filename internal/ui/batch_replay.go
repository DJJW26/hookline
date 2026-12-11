package ui

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/DJJW26/hookline/internal/replay"
)

const (
	batchReplayMaxItems = 32
	batchReplayMaxBytes = 8 << 20
)

type replayBatch struct {
	items                []*pendingReplay
	skipped              int
	reviewLines          []string
	completed, succeeded int
	ctx                  context.Context
}

type batchReplayResultMsg struct {
	job, generation uint64
	index           int
	outcome         replay.Outcome
}

func (m *Model) reviewReplayBatch() tea.Cmd {
	if m.clearing || m.targetSaving {
		return m.showToast(toastWarn, "", "wait for the current change before reviewing a batch")
	}
	batch := &replayBatch{}
	bodyBytes := 0
	for _, d := range m.visible() {
		if d.Truncated {
			batch.skipped++
			continue
		}
		bodyBytes += len(d.Body)
		if len(batch.items) == batchReplayMaxItems || bodyBytes > batchReplayMaxBytes {
			limit := fmt.Sprintf("batch limit is %d deliveries and %d MiB of bodies · narrow the filter", batchReplayMaxItems, batchReplayMaxBytes>>20)
			return m.showToast(toastWarn, "", limit)
		}
		item, notice := m.newReplayReview(*d, nil)
		if notice != "" {
			return m.showToast(toastWarn, d.Method+" "+d.URL(), notice)
		}
		batch.items = append(batch.items, item)
	}
	if len(batch.items) == 0 {
		return m.showToast(toastWarn, "", "no complete deliveries match the current filter")
	}
	p := &pendingReplay{target: m.target, provider: m.runtime.SignProvider, secret: m.runtime.SignSecret, batch: batch}
	m.pendingReplay, m.mode = p, modeReplayConfirm
	m.toast = nil
	m.resetRemoteReview()
	return nil
}

func (p *pendingReplay) batchReviewText() string {
	batch := p.batch
	kind := "Batch replay"
	if !isLocalTarget(p.target) {
		kind = "Remote batch replay"
	}
	var review strings.Builder
	fmt.Fprintf(&review, "%s · %d deliveries to %s", kind, len(batch.items), strconv.QuoteToASCII(p.target))
	if batch.skipped > 0 {
		fmt.Fprintf(&review, " · %d truncated skipped", batch.skipped)
	}
	if p.provider != "" {
		fmt.Fprintf(&review, " · re-sign with %s", strconv.QuoteToASCII(p.provider))
	}
	for _, item := range batch.items {
		fmt.Fprintf(&review, "\n%s %s", strconv.QuoteToASCII(item.delivery.Method), strconv.QuoteToASCII(item.prepared.URL()))
		if item.prepared.RequestTarget() == "*" {
			review.WriteString(" · request target *")
		}
	}
	return review.String()
}

func (m *Model) sendReplayBatch(p *pendingReplay) tea.Cmd {
	m.batchReplay, m.pendingReplay = p.batch, nil
	m.batchReplay.reviewLines = nil
	m.mode = m.returnMode()
	m.replaySerial++
	m.replayPending = true
	m.toast = nil
	m.batchReplay.ctx, m.replayCancel = context.WithCancel(context.Background())
	return m.sendBatchItem()
}

// Schedule one request at a time through the session engine. Results appear in
// the workspace as they arrive, and cancellation stops scheduling new sends.
func (m *Model) sendBatchItem() tea.Cmd {
	batch := m.batchReplay
	index, ctx := batch.completed, batch.ctx
	item := batch.items[index]
	job, generation := m.replaySerial, m.historyGeneration
	do := m.cfg.Replay
	request := replay.Job{ID: job, Delivery: item.delivery, Target: item.target, Prepared: item.prepared, Timeout: 15 * time.Second}
	return func() tea.Msg {
		var outcome replay.Outcome
		if err := ctx.Err(); err != nil {
			outcome.Err = err
		} else {
			outcome = do(ctx, generation, request)
		}
		return batchReplayResultMsg{job: job, generation: generation, index: index, outcome: outcome}
	}
}

func (m *Model) applyBatchReplayResult(msg batchReplayResultMsg) tea.Cmd {
	batch := m.batchReplay
	if batch == nil || msg.job != m.replaySerial || msg.index != batch.completed {
		return nil
	}
	if msg.generation != m.historyGeneration {
		m.finishReplayBatch()
		return nil
	}
	item, outcome := batch.items[msg.index], msg.outcome
	attempt := replay.Summarize(item.delivery.ID, outcome.At, outcome.Result, outcome.Err)
	info := replayInfo{target: item.target, res: outcome.Result, batchFailure: attempt.Failure}
	if outcome.At.IsZero() && errors.Is(outcome.Err, context.Canceled) {
		info.batchFailure = "not sent"
	}
	if !outcome.At.IsZero() && !errors.Is(outcome.Err, replay.ErrQueueFull) && !errors.Is(outcome.Err, replay.ErrEngineClosed) {
		m.rememberReplayAttempt(attempt, true)
	}
	m.rememberReplayOutcome(item.delivery.ID, info)
	m.detail.cacheKey = ""
	batch.items[msg.index] = nil
	batch.completed++
	if outcome.Err == nil && outcome.Result.StatusCode >= 200 && outcome.Result.StatusCode < 300 {
		batch.succeeded++
	}
	canceled := batch.ctx.Err() != nil
	if !canceled && batch.completed < len(batch.items) {
		return m.sendBatchItem()
	}
	m.finishReplayBatch()
	if canceled {
		for _, item := range batch.items[batch.completed:] {
			m.rememberReplayOutcome(item.delivery.ID, replayInfo{batchFailure: "not sent"})
		}
		return m.showToast(toastNeutral, "", fmt.Sprintf("batch canceled · %d/%d returned 2xx", batch.succeeded, len(batch.items)))
	}
	kind := toastGood
	if batch.succeeded != len(batch.items) {
		kind = toastWarn
	}
	return m.showToast(kind, "", fmt.Sprintf("batch complete · %d/%d returned 2xx", batch.succeeded, len(batch.items)))
}

func (m *Model) finishReplayBatch() {
	m.replayCancel()
	m.batchReplay, m.replayCancel = nil, nil
	m.replayPending = false
}
