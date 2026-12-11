package ui

import (
	"time"

	"github.com/DJJW26/hookline/internal/delivery"
	"github.com/DJJW26/hookline/internal/replay"
)

// Messages exchanged inside the UI. Everything asynchronous (listener
// activity, replay results, editor round-trips) lands here so Update stays
// a pure message reducer.

// deliveriesDoneMsg is sent when the events channel closes.
type deliveriesDoneMsg struct{}

type listenerStoppedMsg struct{ err error }
type captureBatch struct {
	events []CaptureEvent
	closed bool
}

// replayResultMsg reports the outcome of a replay attempt. resigned, when
// non-empty, names the provider the request was re-signed for so the toast
// can say so.
type replayResultMsg struct {
	d          delivery.Delivery
	target     string
	res        replay.Result
	err        error
	at         time.Time
	resigned   string
	edit       *pendingEdit
	job        uint64
	generation uint64
}

// editorDoneMsg carries the edited body or headers and the revision of its editor.
type editorDoneMsg struct {
	d        delivery.Delivery
	body     []byte
	headers  map[string][]string
	err      error
	revision uint64
}

// toastExpiredMsg identifies the status-line toast whose timer expired.
type toastExpiredMsg struct{ toast *toast }

// oscMsg carries a raw terminal escape sequence (OSC52 clipboard writes)
// that View must emit exactly once.
type oscMsg string

// oscFlushMsg clears the pending sequence after it has been rendered.
type oscFlushMsg struct{ version uint64 }

// toast renders on the status line for a few seconds.
type toast struct {
	text    string
	subject string // short context, e.g. "POST /hooks/github"
	kind    toastKind
}

type toastKind int

const (
	toastNeutral toastKind = iota
	toastGood
	toastWarn
	toastBad
)

// toastTTL is how long a toast stays on screen.
const toastTTL = 4 * time.Second

// oscFlushDelay is how long a pending escape sequence stays in View
// output before being cleared — long enough for the renderer (a ~60fps
// ticker) to have painted it at least once.
const oscFlushDelay = 80 * time.Millisecond

// focus names the pane receiving keys.
type focus int

const (
	focusList focus = iota
	focusDetail
)

// mode is the top-level interaction state.
type mode int

const (
	modeNormal        mode = iota
	modeSearch             // typing in the find input
	modeTarget             // typing a replay target
	modeDiff               // reviewing an edited payload before resending
	modeConfirm            // confirming a destructive action
	modeReplayConfirm      // confirming a remote replay or a batch
	modeHelp               // help overlay
	modeFixturePath        // confirming a reviewed fixture file path
	modeSettings
	modeBodyEditor
	modeDiscardDraft
	modeMethodPicker
	modeJSONPointer // copying a value from the captured JSON body
)

// pendingEdit holds an edited delivery awaiting confirmation in modeDiff.
type pendingEdit struct {
	orig        delivery.Delivery
	next        delivery.Delivery
	headerDiff  []diffLine
	scroll      int
	reviewWidth int
	reviewLines []string
	reviewable  bool
	calculation *preparedDiff
	calculating bool
}

// pendingReplay binds confirmation to the captured request and target.
type pendingReplay struct {
	delivery delivery.Delivery
	prepared *replay.PreparedRequest
	batch    *replayBatch
	target   string
	edit     *pendingEdit
	provider string
	secret   string
	offset   int
	seenEnd  int
}
