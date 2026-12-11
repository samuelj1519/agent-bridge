// Package manager defines the unified adapter contract for terminal agent managers
// such as herdr-core, herdr, and rex.
package manager

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"time"
)

// Kind identifies a terminal agent manager implementation.
type Kind string

const (
	// KindHerdrCore represents the headless herdr-core (hc) JSON-RPC 2.0 daemon.
	KindHerdrCore Kind = "herdr-core"
	// KindHerdr represents the Herdr TUI socket server (protocol 22).
	KindHerdr Kind = "herdr"
	// KindRex represents Superlogical Rex (CLI / Server API + OSC 7501).
	KindRex Kind = "rex"
)

// State represents the normalized lifecycle state of a managed worker session.
type State string

const (
	// StateStarting indicates the session process is launching.
	StateStarting State = "starting"
	// StateWorking indicates the worker agent is actively executing a turn.
	StateWorking State = "working"
	// StateNeedsApproval indicates the worker is paused on a permission or approval prompt.
	StateNeedsApproval State = "needs_approval"
	// StateNeedsInput indicates the worker is waiting for a user clarification or answer.
	StateNeedsInput State = "needs_input"
	// StateIdle indicates the worker finished its turn and is ready for new instructions.
	StateIdle State = "idle"
	// StateFailed indicates an abnormal exit, crash, or unrecoverable tool/API error.
	StateFailed State = "failed"
	// StateExited indicates the underlying terminal process exited normally.
	StateExited State = "exited"
)

// EventKind categorizes real-time notifications emitted by a manager adapter.
type EventKind string

const (
	// EventStateChanged reports a worker state transition.
	EventStateChanged EventKind = "state_changed"
	// EventOutputChanged reports new terminal output worth re-evaluating.
	EventOutputChanged EventKind = "output_changed"
	// EventSessionExited reports that a managed terminal process terminated.
	EventSessionExited EventKind = "session_exited"
	// EventDisconnected reports that the live subscription dropped and requires resync.
	EventDisconnected EventKind = "disconnected"
)

// ErrScreenChanged is returned when a guarded key/input injection observes a stale screen hash.
var ErrScreenChanged = errors.New("terminal screen changed since observation")

// Endpoint describes a discovered, reachable local manager instance.
type Endpoint struct {
	Kind    Kind
	ID      string
	Address string
	Version string
}

// Session describes one terminal/agent session managed by a backend.
type Session struct {
	Manager   Kind
	Endpoint  string
	NativeID  string
	Title     string
	Worker    string
	Cwd       string
	State     State
	ExitCode  *int
	AttachCmd string
	UpdatedAt time.Time
}

// SpawnRequest specifies how a manager should launch a new worker session.
type SpawnRequest struct {
	Cwd     string
	Command []string
	Title   string
	Env     map[string]string
	Labels  map[string]string
}

// ScreenSnapshot holds cleaned terminal text, optional sanitized SGR ANSI text,
// and its deterministic content hash.
type ScreenSnapshot struct {
	Text       string
	ANSIText   string
	ANSI       bool
	ScreenHash string
	CapturedAt time.Time
}

// Event is a real-time notification pushed from a manager subscription.
type Event struct {
	Manager   Kind
	Endpoint  string
	NativeID  string
	Kind      EventKind
	State     State
	Title     string
	Worker    string
	Cwd       string
	ExitCode  *int
	Detail    string
	Timestamp time.Time
}

// Adapter is the minimal contract every terminal manager backend implements.
type Adapter interface {
	Kind() Kind
	Discover(ctx context.Context) ([]Endpoint, error)
	ListSessions(ctx context.Context, ep Endpoint) ([]Session, error)
	SpawnSession(ctx context.Context, ep Endpoint, req SpawnRequest) (Session, error)
	SendInput(ctx context.Context, sess Session, text string) error
	SendKeys(ctx context.Context, sess Session, keys []string) error
	Interrupt(ctx context.Context, sess Session, force bool) error
	ReadScreen(ctx context.Context, sess Session, lines int) (ScreenSnapshot, error)
	Subscribe(ctx context.Context, ep Endpoint, onEvent func(Event)) error
}

// ANSIReader is optionally implemented by adapters that can capture line-oriented SGR ANSI sequences.
type ANSIReader interface {
	ReadScreenANSI(ctx context.Context, sess Session, lines int) (ScreenSnapshot, error)
}

// HashScreen returns a short deterministic SHA-256 fingerprint for normalized screen text,
// used to prevent blind key injection if a terminal prompt changed mid-flight.
func HashScreen(text string) string {
	normalized := strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n"))
	sum := sha256.Sum256([]byte(normalized))
	return hex.EncodeToString(sum[:8])
}
