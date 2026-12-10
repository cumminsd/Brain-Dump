package index

import (
	"time"

	"github.com/darin/braindump/internal/ports"
)

const (
	TopicIndexDelta      = "index.delta"
	TopicIndexDiagnostic = "index.diagnostic"
	TopicWatcherError    = "index.watcher.error"
)

type FileKind string

const (
	KindNote  FileKind = "note"
	KindEvent FileKind = "event"
	KindAsset FileKind = "asset"
)

type DeltaAction string

const (
	DeltaUpserted DeltaAction = "upserted"
	DeltaRemoved  DeltaAction = "removed"
)

type FileRecord struct {
	Path          string
	Kind          FileKind
	AssetCategory string
	Title         string
	Category      string
	Aliases       []string
	SHA256        string
	MtimeUnixNs   int64
	SizeBytes     int64
}

type EventRecord struct {
	Path           string
	EventID        string
	Title          string
	OccurredAtISO  string
	EventDate      string
	AudioAssetPath string
	SHA256         string
	MtimeUnixNs    int64
	SizeBytes      int64
}

type LinkRecord struct {
	ID           int64
	SourcePath   string
	SourceKind   FileKind
	TargetPath   string
	IsEmbed      bool
	LineNumber   int
	TargetExists bool
}

type ExternalLinkRecord struct {
	ID             int64
	SourcePath     string
	URL            string
	Domain         string
	Label          string
	IsBookmarkCard bool
	LineNumber     int
}

type TodoRecord struct {
	TodoID          string
	SourcePath      string
	SourceKind      FileKind
	LineNumber      int
	LineFingerprint string
	Completed       bool
	Body            string
	Category        string
	DueDate         string
	Properties      map[string]string
	PropertiesJSON  string
}

type TodoFilter struct {
	Completed     *bool
	Category      string
	DueDate       string
	DueOnOrBefore string
	SourcePath    string
	SourceKind    FileKind
	PropertyMatch map[string]string
}

type SearchResult struct {
	Path    string
	Kind    FileKind
	Title   string
	Snippet string
	Rank    float64
}

type IndexStats struct {
	FilesIndexed  int
	FilesRemoved  int
	FilesSkipped  int // unchanged (mtime, size) files not re-parsed by IndexAll
	NotesCount    int
	EventsCount   int
	AssetsCount   int
	TodosCount    int
	LinksCount    int
	Diagnostics   int
	ElapsedMillis int64
}

type IndexDelta struct {
	Path          string      `json:"path"`
	Action        DeltaAction `json:"action"`
	Kind          FileKind    `json:"kind,omitempty"`
	Title         string      `json:"title,omitempty"`
	OutgoingLinks int         `json:"outgoingLinks"`
	TodosCount    int         `json:"todosCount"`
	OccurredAt    time.Time   `json:"occurredAt"`
}

type DiagnosticAlert struct {
	Path       string    `json:"path"`
	Reason     string    `json:"reason"`
	DetectedAt time.Time `json:"detectedAt"`
}

type ParsedLink struct {
	TargetPath string
	IsEmbed    bool
	LineNumber int
}

type ParsedExternalLink struct {
	URL            string
	Domain         string
	Label          string
	IsBookmarkCard bool
	LineNumber     int
}

type ParsedTodo struct {
	TodoID          string
	LineNumber      int
	LineFingerprint string
	Completed       bool
	Body            string
	Category        string
	DueDate         string
	Properties      map[string]string
	PropertiesJSON  string
}

type ParsedEventMeta struct {
	EventID        string
	OccurredAtISO  string
	EventDate      string
	AudioAssetPath string
}

type Frontmatter struct {
	Type         string
	ID           string
	CreatedAt    string
	Title        string
	Category     string
	Aliases      []string
	Links        []string
	Tags         []string
	Audio        string
	ExcludeTodos bool
}

type ParsedDocument struct {
	Title          string
	SearchBody     string
	Frontmatter    Frontmatter
	HasFrontmatter bool
	Links          []ParsedLink
	ExternalLinks  []ParsedExternalLink
	Todos          []ParsedTodo
	Tags           []string
	EventMeta      *ParsedEventMeta
}

type IndexerDeps struct {
	Store    *Store
	MindFS   ports.MindFS
	Clock    ports.Clock
	EventBus ports.WindowEventBus
}
