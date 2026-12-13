package ai

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/darin/braindump/internal/ports"
)

const (
	ProviderOpenAI    = "openai"
	ProviderOllama    = "ollama"
	ProviderAnthropic = "anthropic"
	ProviderGemini    = "gemini"
)

const (
	DiffSame = "same"
	DiffAdd  = "add"
	DiffDel  = "del"
)

var (
	ErrNilProvider         = errors.New("ai: provider is required")
	ErrNilMindFS           = errors.New("ai: MindFS is required")
	ErrNilClock            = errors.New("ai: clock is required")
	ErrNilHTTPClient       = errors.New("ai: HTTP client is required")
	ErrNilSecretStore      = errors.New("ai: SecretStore is required for cloud providers")
	ErrNilWebFetcher       = errors.New("ai: WebFetcher is required when WebURLs are provided")
	ErrUnsupportedProvider = errors.New("ai: unsupported provider kind")
	ErrMissingModel        = errors.New("ai: model is required")
	ErrMissingSecretKey    = errors.New("ai: secret key name is required for cloud providers")
	ErrEmptyInput          = errors.New("ai: input text or prompt must not be empty")
	ErrEmptyResponse       = errors.New("ai: provider returned an empty response")
	ErrProviderHTTP        = errors.New("ai: provider returned unexpected HTTP status")
)

// HTTPDoer is the subset of *http.Client needed by HTTPProvider.
type HTTPDoer interface {
	Do(req *http.Request) (*http.Response, error)
}

// AIProvider abstracts text completion across local and cloud LLM backends.
type AIProvider interface {
	Complete(ctx context.Context, req CompletionRequest) (CompletionResponse, error)
}

// CompletionRequest describes a single LLM completion call.
type CompletionRequest struct {
	SystemPrompt string
	UserPrompt   string
	Model        string
	Temperature  float64
	MaxTokens    int
}

// CompletionResponse holds the model output and token accounting.
type CompletionResponse struct {
	Text         string
	Model        string
	InputTokens  int
	OutputTokens int
}

// ProviderConfig configures an HTTPProvider instance.
type ProviderConfig struct {
	Kind      string
	Endpoint  string
	Model     string
	SecretKey string
}

// SearchHit represents a local Mind FTS5 search result used as research context.
type SearchHit struct {
	Path    string
	Title   string
	Snippet string
}

// Searcher queries the local Mind index for relevant context.
type Searcher interface {
	SearchFTS(ctx context.Context, query string, limit int) ([]SearchHit, error)
}

// WebFetcher retrieves plain text or Markdown content from an external URL.
type WebFetcher interface {
	Fetch(ctx context.Context, url string) (string, error)
}

// Deps holds all explicit dependencies for Service.
type Deps struct {
	Provider   AIProvider
	MindFS     ports.MindFS
	Clock      ports.Clock
	Searcher   Searcher
	WebFetcher WebFetcher
	Logger     *slog.Logger
}

// RewriteRequest asks the AI assistant to transform text according to an instruction.
type RewriteRequest struct {
	Text        string
	Instruction string
}

// DiffLine represents a single line in an inline rewrite diff preview.
type DiffLine struct {
	Kind string // "same", "add", "del"
	Text string
}

// RewriteResult contains the original text, rewritten text, and line-level diff.
type RewriteResult struct {
	Original     string
	Rewritten    string
	DiffLines    []DiffLine
	Model        string
	InputTokens  int
	OutputTokens int
}

// SummarizeRequest asks the AI assistant to summarize text and optionally extract todos.
type SummarizeRequest struct {
	Text         string
	ExtractTodos bool
}

// SummaryResult contains the generated summary and any extracted "- [ ]" todos.
type SummaryResult struct {
	Summary        string
	SuggestedTodos []string
	Model          string
	InputTokens    int
	OutputTokens   int
}

// ResearchRequest asks the AI assistant to synthesize local and optional web sources into a note.
type ResearchRequest struct {
	Prompt         string
	TargetNotePath string
	WebURLs        []string
}

// ResearchResult describes the synthesized note written to MindFS.
type ResearchResult struct {
	TargetNotePath string
	Content        string
	LocalSources   []string
	WebSources     []string
	Model          string
	InputTokens    int
	OutputTokens   int
}
