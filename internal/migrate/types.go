package migrate

import (
	"errors"
	"time"
)

var (
	// ErrInvalidSource indicates an empty or invalid source Obsidian vault path.
	ErrInvalidSource = errors.New("migrate: invalid source vault path")
	// ErrSourceNotFound indicates the source Obsidian vault directory does not exist.
	ErrSourceNotFound = errors.New("migrate: source vault directory not found")
	// ErrInvalidTarget indicates an empty or invalid target Mind name.
	ErrInvalidTarget = errors.New("migrate: invalid target Mind name")
	// ErrInvalidScratchAction indicates an unrecognized scratch action value.
	ErrInvalidScratchAction = errors.New("migrate: invalid scratch action (must be keep_as_note or convert_to_event)")
)

// ScratchAction defines how an unlinked scratch section from a daily note is handled.
type ScratchAction string

const (
	ScratchKeepAsNote     ScratchAction = "keep_as_note"
	ScratchConvertToEvent ScratchAction = "convert_to_event"
)

// ParseScratchAction validates a string as a known ScratchAction.
func ParseScratchAction(raw string) (ScratchAction, error) {
	switch ScratchAction(raw) {
	case ScratchKeepAsNote:
		return ScratchKeepAsNote, nil
	case ScratchConvertToEvent:
		return ScratchConvertToEvent, nil
	default:
		return "", fmtError(ErrInvalidScratchAction, raw)
	}
}

func fmtError(sentinel error, detail string) error {
	if detail == "" {
		return sentinel
	}
	return errors.New(sentinel.Error() + ": " + detail)
}

// PlannedEvent describes an event to be created in events/YYYY-MM-DDTHH-mm.md.
type PlannedEvent struct {
	EventPath   string    `json:"eventPath"`
	Title       string    `json:"title"`
	OccurredAt  time.Time `json:"occurredAt"`
	SourcePath  string    `json:"sourcePath"`
	LinkedNotes []string  `json:"linkedNotes"`
	Body        string    `json:"-"`
	Historical  bool      `json:"historical"`
}

// PlannedNote describes a target Markdown note to be written into the new Mind.
type PlannedNote struct {
	SourcePath            string `json:"sourcePath"`
	TargetPath            string `json:"targetPath"`
	ExtractedMeetingCount int    `json:"extractedMeetingCount"`
	CleanedBody           string `json:"-"`
}

// PlannedAsset describes a referenced vault attachment routed to assets/<type>/.
type PlannedAsset struct {
	SourcePath string `json:"sourcePath"`
	TargetPath string `json:"targetPath"`
	Category   string `json:"category"`
	SizeBytes  int64  `json:"sizeBytes"`
}

// ScratchItem describes unlinked content in a daily note needing user choice.
type ScratchItem struct {
	ID            string        `json:"id"`
	SourcePath    string        `json:"sourcePath"`
	Date          string        `json:"date"`
	Heading       string        `json:"heading"`
	Preview       string        `json:"preview"`
	DefaultAction ScratchAction `json:"defaultAction"`
	Body          string        `json:"-"`
}

// DryRunReport summarizes what the migration scanner discovered without mutating anything.
type DryRunReport struct {
	SourceRoot         string         `json:"sourceRoot"`
	TargetMindName     string         `json:"targetMindName"`
	DailyNotesScanned  int            `json:"dailyNotesScanned"`
	NotesScanned       int            `json:"notesScanned"`
	PlannedEvents      []PlannedEvent `json:"plannedEvents"`
	PlannedNotes       []PlannedNote  `json:"plannedNotes"`
	PlannedAssets      []PlannedAsset `json:"plannedAssets"`
	UnreferencedAssets []string       `json:"unreferencedAssets"`
	ScratchItems       []ScratchItem  `json:"scratchItems"`
	Warnings           []string       `json:"warnings"`
	SourceTodoCount    int            `json:"sourceTodoCount"`
}

// ProgressEvent describes incremental progress during migration execution.
type ProgressEvent struct {
	Phase     string `json:"phase"`
	Message   string `json:"message"`
	Completed int    `json:"completed"`
	Total     int    `json:"total"`
	Percent   int    `json:"percent"`
}

// ExecuteOptions configures migration execution.
type ExecuteOptions struct {
	DefaultScratchAction ScratchAction
	ScratchDecisions     map[string]ScratchAction
	Location             *time.Location
	OnProgress           func(ProgressEvent)
}

// VerificationReport summarizes Stage 4 post-migration integrity checks.
type VerificationReport struct {
	Passed             bool     `json:"passed"`
	CheckedFiles       int      `json:"checkedFiles"`
	VerifiedAssets     int      `json:"verifiedAssets"`
	PreservedTodos     int      `json:"preservedTodos"`
	ExpectedTodos      int      `json:"expectedTodos"`
	BrokenLinks        []string `json:"brokenLinks"`
	ChecksumMismatches []string `json:"checksumMismatches"`
	FailureReasons     []string `json:"failureReasons"`
}

// ExecuteResult summarizes the completed migration and its verification report.
type ExecuteResult struct {
	MindName      string             `json:"mindName"`
	EventsWritten int                `json:"eventsWritten"`
	NotesWritten  int                `json:"notesWritten"`
	AssetsCopied  int                `json:"assetsCopied"`
	Verification  VerificationReport `json:"verification"`
}
