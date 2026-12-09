// Package events implements Brain Dump's guarded Event engine, FormatGuard,
// live cross-window transclusion, timestamp rescheduling, Quick-Capture, and
// virtual read-only Daily Notes.
package events

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/darin/braindump/internal/index"
	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/templates"
)

const (
	TopicEventCreated     = "event.created"
	TopicEventLivePreview = "event.live.preview"
	TopicEventRescheduled = "event.rescheduled"

	FooterStartMarker = "<!-- braindump:events:start -->"
	FooterEndMarker   = "<!-- braindump:events:end -->"
	DailyNotePrefix   = "daily://"
)

var (
	ErrNilClock               = errors.New("events: Clock dependency is required")
	ErrNilEventBus            = errors.New("events: WindowEventBus dependency is required")
	ErrNilMindFS              = errors.New("events: MindFS is required")
	ErrEmptyQuickCapture      = errors.New("events: quick capture text cannot be empty")
	ErrInvalidEventPath       = errors.New("events: path must be a markdown file inside events/")
	ErrInvalidNotePath        = errors.New("events: path must be a markdown note outside events/")
	ErrInvalidDate            = errors.New("events: date must use YYYY-MM-DD format")
	ErrInvalidTimestamp       = errors.New("events: occurred_at timestamp is required")
	ErrEventTimestampConflict = errors.New("events: an event already exists at this date and time")
)

// CreateEventRequest configures a new guarded Event file.
type CreateEventRequest struct {
	Title          string
	Category       string
	Body           string
	OccurredAt     time.Time
	Links          []string
	Tags           []string
	AudioAssetPath string
	TemplateName   string
}

// EventRecord describes a persisted Event file.
type EventRecord struct {
	ID             string    `json:"id"`
	RelPath        string    `json:"relPath"`
	Title          string    `json:"title"`
	Category       string    `json:"category,omitempty"`
	OccurredAt     time.Time `json:"occurredAt"`
	Links          []string  `json:"links,omitempty"`
	Tags           []string  `json:"tags,omitempty"`
	AudioAssetPath string    `json:"audioAssetPath,omitempty"`
	Body           string    `json:"body"`
	RawMarkdown    string    `json:"rawMarkdown"`
}

// LinkedEventRef represents an Event entry in a Note's hybrid ## Events footer.
type LinkedEventRef struct {
	RelPath    string    `json:"relPath"`
	OccurredAt time.Time `json:"occurredAt"`
	Title      string    `json:"title"`
}

// VerifyResult reports the outcome of FormatGuard's VerifyOnOpen check.
type VerifyResult struct {
	Path     string `json:"path"`
	Repaired bool   `json:"repaired"`
	Content  string `json:"content"`
}

// LivePreviewPayload is emitted on TopicEventLivePreview for real-time cross-pane transclusion.
type LivePreviewPayload struct {
	EventPath     string    `json:"eventPath"`
	TargetNote    string    `json:"targetNote"`
	Title         string    `json:"title"`
	OccurredAt    time.Time `json:"occurredAt"`
	FormattedLine string    `json:"formattedLine"`
	RawMarkdown   string    `json:"rawMarkdown"`
}

// RescheduleResult describes an atomic Event timestamp reschedule.
type RescheduleResult struct {
	OldPath        string    `json:"oldPath"`
	NewPath        string    `json:"newPath"`
	OldAudioPath   string    `json:"oldAudioPath,omitempty"`
	NewAudioPath   string    `json:"newAudioPath,omitempty"`
	NewOccurredAt  time.Time `json:"newOccurredAt"`
	RewrittenFiles []string  `json:"rewrittenFiles"`
	AffectedDates  []string  `json:"affectedDates"`
}

// DailyNoteCard is a single chronological Event entry inside a virtual Daily Note.
type DailyNoteCard struct {
	EventPath      string    `json:"eventPath"`
	EventID        string    `json:"eventId"`
	Title          string    `json:"title"`
	Category       string    `json:"category,omitempty"`
	OccurredAt     time.Time `json:"occurredAt"`
	TimeLabel      string    `json:"timeLabel"`
	AudioAssetPath string    `json:"audioAssetPath,omitempty"`
	Body           string    `json:"body"`
	RawMarkdown    string    `json:"rawMarkdown"`
}

// DailyNote is a read-only chronological compilation of all Events for one calendar date.
type DailyNote struct {
	URI      string          `json:"uri"`
	Date     string          `json:"date"`
	ReadOnly bool            `json:"readOnly"`
	Cards    []DailyNoteCard `json:"cards"`
}

// EventIndexQuerier queries the SQLite index for events by date and incoming links.
type EventIndexQuerier interface {
	ListEventsByDate(ctx context.Context, dateISO string) ([]index.EventRecord, error)
	GetIncomingLinks(ctx context.Context, targetPath string) ([]index.LinkRecord, error)
}

// Service coordinates Event creation, FormatGuard, live transclusion, rescheduling, and Daily Notes.
type Service struct {
	mu           sync.Mutex
	seq          atomic.Uint64
	clock        ports.Clock
	bus          ports.WindowEventBus
	tplSvc       *templates.Service
	indexQuerier EventIndexQuerier
}

// SetIndexQuerier injects an optional SQLite index querier so Daily Notes, RescheduleEvent,
// and DeleteEvent avoid full-Mind markdown scans.
func (s *Service) SetIndexQuerier(q EventIndexQuerier) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.indexQuerier = q
}

// NewServiceWithIndex constructs an Event Service with an optional SQLite index querier.
func NewServiceWithIndex(clock ports.Clock, bus ports.WindowEventBus, querier EventIndexQuerier) (*Service, error) {
	svc, err := NewService(clock, bus)
	if err != nil {
		return nil, err
	}
	svc.indexQuerier = querier
	return svc, nil
}

// NewServiceWithTemplates constructs an Event Service with injected clock, bus, and template service.
func NewServiceWithTemplates(clock ports.Clock, bus ports.WindowEventBus, tplSvc *templates.Service) (*Service, error) {
	if clock == nil {
		return nil, ErrNilClock
	}
	if bus == nil {
		return nil, ErrNilEventBus
	}
	if tplSvc == nil {
		return nil, errors.New("events: TemplateService dependency is required")
	}
	return &Service{
		clock:  clock,
		bus:    bus,
		tplSvc: tplSvc,
	}, nil
}

// NewService constructs an Event Service with required injected dependencies.
func NewService(clock ports.Clock, bus ports.WindowEventBus) (*Service, error) {
	if clock == nil {
		return nil, ErrNilClock
	}
	if bus == nil {
		return nil, ErrNilEventBus
	}
	tplSvc, err := templates.NewService(clock)
	if err != nil {
		return nil, err
	}
	return NewServiceWithTemplates(clock, bus, tplSvc)
}
