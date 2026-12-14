package sync

import (
	"errors"
	"log/slog"
	"time"

	"github.com/darin/braindump/internal/crypto"
	"github.com/darin/braindump/internal/ports"
)

// ErrInvalidResolution indicates an unrecognized conflict resolution choice.
var ErrInvalidResolution = errors.New("sync: invalid conflict resolution")

// State represents the Status Bar sync state machine.
type State string

const (
	StateDisabled  State = "disabled"
	StateSynced    State = "synced"
	StateSyncing   State = "syncing"
	StateOffline   State = "offline"
	StateConflict  State = "conflict"
	StateAuthError State = "auth_error"
)

// ConflictResolution defines how a user resolves a sync conflict.
type ConflictResolution string

const (
	ResolutionKeepLocal  ConflictResolution = "keep_local"
	ResolutionKeepRemote ConflictResolution = "keep_remote"
	ResolutionKeepBoth   ConflictResolution = "keep_both"
	ResolutionUseMerged  ConflictResolution = "use_merged"
)

// StatusEvent is emitted to WindowEventBus ("sync:status") for the Status Bar.
type StatusEvent struct {
	MindID       string    `json:"mindId"`
	State        State     `json:"state"`
	Label        string    `json:"label"`
	PendingCount int       `json:"pendingCount,omitempty"`
	Progress     int       `json:"progress,omitempty"`
	Total        int       `json:"total,omitempty"`
	LastSyncedAt time.Time `json:"lastSyncedAt,omitempty"`
	ErrorMessage string    `json:"errorMessage,omitempty"`
}

// ConflictItem describes a file that diverged locally and remotely.
type ConflictItem struct {
	Path            string    `json:"path"`
	LocalUpdatedAt  time.Time `json:"localUpdatedAt"`
	RemoteUpdatedAt time.Time `json:"remoteUpdatedAt"`
	LocalPreview    string    `json:"localPreview"`
	RemotePreview   string    `json:"remotePreview"`
	LocalContent    string    `json:"localContent,omitempty"`
	RemoteContent   string    `json:"remoteContent,omitempty"`
	BaseContent     string    `json:"baseContent,omitempty"`
	MergedPreview   string    `json:"mergedPreview,omitempty"`
	IsBinary        bool      `json:"isBinary,omitempty"`
}

// SyncResult summarizes one sync pass or conflict-resolution pass.
type SyncResult struct {
	State        State          `json:"state"`
	LastSyncedAt time.Time      `json:"lastSyncedAt,omitempty"`
	Uploaded     int            `json:"uploaded"`
	Downloaded   int            `json:"downloaded"`
	Deleted      int            `json:"deleted"`
	Conflicts    []ConflictItem `json:"conflicts,omitempty"`
}

// VerifyIntegrityResult summarizes a full disk-to-remote-manifest SHA-256 verification pass.
type VerifyIntegrityResult struct {
	RemoteFiles    int      `json:"remoteFiles"`
	LocalFiles     int      `json:"localFiles"`
	Matched        int      `json:"matched"`
	MissingLocally []string `json:"missingLocally"`
	ExtraLocally   []string `json:"extraLocally"`
	SHAMismatches  []string `json:"shaMismatches"`
	Passed         bool     `json:"passed"`
}

// EngineDeps configures SyncEngine via pure dependency injection.
type EngineDeps struct {
	MindFS     ports.MindFS
	KeyManager *crypto.KeyManager
	Clock      ports.Clock
	EventBus   ports.WindowEventBus
	Logger     *slog.Logger
}
