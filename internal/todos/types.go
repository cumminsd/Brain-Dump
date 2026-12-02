package todos

import (
	"errors"
	"time"
)

const (
	// TopicTodoUpdated is emitted on ports.WindowEventBus after a todo is mutated on disk.
	TopicTodoUpdated = "todo.updated"

	// SourceKindNote identifies a todo authored inside a Note Markdown file.
	SourceKindNote = "note"
	// SourceKindEvent identifies a todo authored inside an Event Markdown file.
	SourceKindEvent = "event"
)

var (
	// ErrTodoConflict indicates the target line fingerprint is missing or ambiguous in the file.
	ErrTodoConflict = errors.New("todo line fingerprint conflict")
	// ErrTodoNotFound indicates the target todo could not be located in the file.
	ErrTodoNotFound = errors.New("todo not found")
	// ErrInvalidTodoInput indicates missing or malformed request parameters.
	ErrInvalidTodoInput = errors.New("invalid todo input")
)

// Todo represents a parsed inline Markdown task with its extracted properties and fingerprint.
type Todo struct {
	TodoID          string            `json:"todoId"`
	SourcePath      string            `json:"sourcePath"`
	SourceKind      string            `json:"sourceKind"`
	LineNumber      int               `json:"lineNumber"`
	LineFingerprint string            `json:"lineFingerprint"`
	Completed       bool              `json:"completed"`
	Body            string            `json:"body"`
	Category        string            `json:"category,omitempty"`
	DueDate         string            `json:"dueDate,omitempty"`
	Priority        string            `json:"priority,omitempty"`
	CompletedDate   string            `json:"completedDate,omitempty"`
	Properties      map[string]string `json:"properties,omitempty"`
}

// TodoUpdatedEvent is broadcast on WindowEventBus when a todo is toggled or its properties change.
type TodoUpdatedEvent struct {
	TodoID          string            `json:"todoId"`
	SourcePath      string            `json:"sourcePath"`
	SourceKind      string            `json:"sourceKind"`
	LineNumber      int               `json:"lineNumber"`
	LineFingerprint string            `json:"lineFingerprint"`
	Completed       bool              `json:"completed"`
	Body            string            `json:"body"`
	Category        string            `json:"category,omitempty"`
	DueDate         string            `json:"dueDate,omitempty"`
	Priority        string            `json:"priority,omitempty"`
	CompletedDate   string            `json:"completedDate,omitempty"`
	Properties      map[string]string `json:"properties,omitempty"`
	UpdatedAt       time.Time         `json:"updatedAt"`
}

// ToggleRequest describes an atomic checkbox toggle against a specific todo line.
type ToggleRequest struct {
	SourcePath      string
	TodoID          string
	LineNumber      int
	LineFingerprint string
	Completed       bool
}

// UpdatePropertiesRequest describes an atomic inline [key:: value] property patch.
type UpdatePropertiesRequest struct {
	SourcePath      string
	TodoID          string
	LineNumber      int
	LineFingerprint string
	Set             map[string]string
	Remove          []string
}

// CompletionFilter controls whether open, completed, or all todos are returned.
type CompletionFilter int

const (
	FilterAll CompletionFilter = iota
	FilterOpen
	FilterDone
)

// QueryFilter filters todos across the Mind.
type QueryFilter struct {
	Completed  CompletionFilter
	Category   string
	DueBefore  string
	SourceKind string
	SearchText string
}

// GroupBy selects the grouping key for GroupTodos.
type GroupBy string

const (
	GroupByCategory GroupBy = "category"
	GroupByPriority GroupBy = "priority"
	GroupByDue      GroupBy = "due"
	GroupBySource   GroupBy = "source"
)

// TodoGroup holds a deterministically ordered bucket of todos.
type TodoGroup struct {
	Key   string `json:"key"`
	Todos []Todo `json:"todos"`
}
