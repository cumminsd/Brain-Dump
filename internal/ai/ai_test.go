package ai_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/darin/braindump/internal/ai"
	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/testkit"
)

type fakeHTTPDoer struct {
	mu      sync.Mutex
	reqs    []*http.Request
	bodies  [][]byte
	handler func(req *http.Request, body []byte) (*http.Response, error)
}

func (f *fakeHTTPDoer) Do(req *http.Request) (*http.Response, error) {
	var body []byte
	if req.Body != nil {
		var err error
		body, err = io.ReadAll(req.Body)
		if err != nil {
			return nil, err
		}
	}
	f.mu.Lock()
	f.reqs = append(f.reqs, req)
	f.bodies = append(f.bodies, body)
	f.mu.Unlock()
	return f.handler(req, body)
}

func jsonResponse(status int, payload string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(payload)),
	}
}

type fakeProvider struct {
	mu       sync.Mutex
	requests []ai.CompletionRequest
	resp     ai.CompletionResponse
	err      error
}

func (p *fakeProvider) Complete(_ context.Context, req ai.CompletionRequest) (ai.CompletionResponse, error) {
	p.mu.Lock()
	p.requests = append(p.requests, req)
	p.mu.Unlock()
	if p.err != nil {
		return ai.CompletionResponse{}, p.err
	}
	return p.resp, nil
}

type fakeSearcher struct {
	hits []ai.SearchHit
	err  error
}

func (s *fakeSearcher) SearchFTS(_ context.Context, _ string, _ int) ([]ai.SearchHit, error) {
	if s.err != nil {
		return nil, s.err
	}
	return s.hits, nil
}

type fakeWebFetcher struct {
	pages map[string]string
	err   error
}

func (w *fakeWebFetcher) Fetch(_ context.Context, rawURL string) (string, error) {
	if w.err != nil {
		return "", w.err
	}
	if text, ok := w.pages[rawURL]; ok {
		return text, nil
	}
	return "", errors.New("not found")
}

func TestNewHTTPProvider_FailFastValidation(t *testing.T) {
	ctx := context.Background()
	secrets := testkit.NewFakeSecretStore(nil)
	httpClient := &fakeHTTPDoer{}

	tests := []struct {
		name    string
		cfg     ai.ProviderConfig
		client  ai.HTTPDoer
		secrets ports.SecretStore
		wantErr error
	}{
		{
			name:    "nil http client",
			cfg:     ai.ProviderConfig{Kind: ai.ProviderOllama, Model: "llama3"},
			client:  nil,
			secrets: secrets,
			wantErr: ai.ErrNilHTTPClient,
		},
		{
			name:    "unsupported provider",
			cfg:     ai.ProviderConfig{Kind: "unknown", Model: "m"},
			client:  httpClient,
			secrets: secrets,
			wantErr: ai.ErrUnsupportedProvider,
		},
		{
			name:    "missing model",
			cfg:     ai.ProviderConfig{Kind: ai.ProviderOllama, Model: "  "},
			client:  httpClient,
			secrets: secrets,
			wantErr: ai.ErrMissingModel,
		},
		{
			name:    "invalid endpoint scheme",
			cfg:     ai.ProviderConfig{Kind: ai.ProviderOllama, Endpoint: "ftp://localhost:11434", Model: "llama3"},
			client:  httpClient,
			secrets: secrets,
			wantErr: ports.ErrDisallowedURLScheme,
		},
		{
			name:    "openai nil secret store",
			cfg:     ai.ProviderConfig{Kind: ai.ProviderOpenAI, Model: "gpt-4o", SecretKey: "openai_key"},
			client:  httpClient,
			secrets: nil,
			wantErr: ai.ErrNilSecretStore,
		},
		{
			name:    "anthropic missing secret key name",
			cfg:     ai.ProviderConfig{Kind: ai.ProviderAnthropic, Model: "claude-3-7-sonnet", SecretKey: ""},
			client:  httpClient,
			secrets: secrets,
			wantErr: ai.ErrMissingSecretKey,
		},
		{
			name:    "gemini missing secret in store",
			cfg:     ai.ProviderConfig{Kind: ai.ProviderGemini, Model: "gemini-2.5-flash", SecretKey: "gemini_key"},
			client:  httpClient,
			secrets: secrets,
			wantErr: ports.ErrSecretNotFound,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ai.NewHTTPProvider(ctx, tc.cfg, tc.client, tc.secrets)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("expected error %v, got %v", tc.wantErr, err)
			}
		})
	}
}

func TestHTTPProvider_OpenAI(t *testing.T) {
	ctx := context.Background()
	secrets := testkit.NewFakeSecretStore(nil)
	if err := secrets.SetSecret(ctx, "openai_key", "sk-test-123"); err != nil {
		t.Fatal(err)
	}

	client := &fakeHTTPDoer{
		handler: func(req *http.Request, body []byte) (*http.Response, error) {
			if req.URL.String() != "https://api.openai.com/v1/chat/completions" {
				t.Fatalf("unexpected URL: %s", req.URL.String())
			}
			if got := req.Header.Get("Authorization"); got != "Bearer sk-test-123" {
				t.Fatalf("unexpected Authorization header: %q", got)
			}
			var payload map[string]any
			if err := json.Unmarshal(body, &payload); err != nil {
				t.Fatal(err)
			}
			if payload["model"] != "gpt-4o-mini" {
				t.Fatalf("unexpected model: %v", payload["model"])
			}
			return jsonResponse(http.StatusOK, `{
				"model": "gpt-4o-mini",
				"choices": [{"message": {"content": "Hello from OpenAI"}}],
				"usage": {"prompt_tokens": 12, "completion_tokens": 5}
			}`), nil
		},
	}

	p, err := ai.NewHTTPProvider(ctx, ai.ProviderConfig{
		Kind:      ai.ProviderOpenAI,
		Model:     "gpt-4o-mini",
		SecretKey: "openai_key",
	}, client, secrets)
	if err != nil {
		t.Fatalf("NewHTTPProvider failed: %v", err)
	}

	resp, err := p.Complete(ctx, ai.CompletionRequest{
		SystemPrompt: "Be concise.",
		UserPrompt:   "Say hi",
		Temperature:  0.1,
		MaxTokens:    100,
	})
	if err != nil {
		t.Fatalf("Complete failed: %v", err)
	}
	if resp.Text != "Hello from OpenAI" || resp.InputTokens != 12 || resp.OutputTokens != 5 {
		t.Fatalf("unexpected response: %+v", resp)
	}
}

func TestHTTPProvider_OllamaNoSecretRequired(t *testing.T) {
	ctx := context.Background()
	client := &fakeHTTPDoer{
		handler: func(req *http.Request, _ []byte) (*http.Response, error) {
			if req.URL.String() != "http://127.0.0.1:11434/v1/chat/completions" {
				t.Fatalf("unexpected Ollama URL: %s", req.URL.String())
			}
			if auth := req.Header.Get("Authorization"); auth != "" {
				t.Fatalf("expected no Authorization header for local ollama, got %q", auth)
			}
			return jsonResponse(http.StatusOK, `{
				"model": "llama3.2",
				"choices": [{"message": {"content": "Local response"}}]
			}`), nil
		},
	}

	p, err := ai.NewHTTPProvider(ctx, ai.ProviderConfig{
		Kind:  ai.ProviderOllama,
		Model: "llama3.2",
	}, client, nil)
	if err != nil {
		t.Fatalf("NewHTTPProvider failed: %v", err)
	}

	resp, err := p.Complete(ctx, ai.CompletionRequest{UserPrompt: "Ping"})
	if err != nil {
		t.Fatalf("Complete failed: %v", err)
	}
	if resp.Text != "Local response" {
		t.Fatalf("unexpected response: %+v", resp)
	}
}

func TestHTTPProvider_Anthropic(t *testing.T) {
	ctx := context.Background()
	secrets := testkit.NewFakeSecretStore(nil)
	_ = secrets.SetSecret(ctx, "anthropic_key", "sk-ant-999")

	client := &fakeHTTPDoer{
		handler: func(req *http.Request, body []byte) (*http.Response, error) {
			if req.URL.String() != "https://api.anthropic.com/v1/messages" {
				t.Fatalf("unexpected URL: %s", req.URL.String())
			}
			if req.Header.Get("x-api-key") != "sk-ant-999" {
				t.Fatalf("missing x-api-key header")
			}
			if req.Header.Get("anthropic-version") == "" {
				t.Fatalf("missing anthropic-version header")
			}
			var payload map[string]any
			if err := json.Unmarshal(body, &payload); err != nil {
				t.Fatal(err)
			}
			if payload["system"] != "Sys" {
				t.Fatalf("expected system prompt, got %v", payload["system"])
			}
			return jsonResponse(http.StatusOK, `{
				"model": "claude-3-7-sonnet",
				"content": [{"type": "text", "text": "Hello from Claude"}],
				"usage": {"input_tokens": 9, "output_tokens": 4}
			}`), nil
		},
	}

	p, err := ai.NewHTTPProvider(ctx, ai.ProviderConfig{
		Kind:      ai.ProviderAnthropic,
		Model:     "claude-3-7-sonnet",
		SecretKey: "anthropic_key",
	}, client, secrets)
	if err != nil {
		t.Fatalf("NewHTTPProvider failed: %v", err)
	}

	resp, err := p.Complete(ctx, ai.CompletionRequest{
		SystemPrompt: "Sys",
		UserPrompt:   "Hi",
	})
	if err != nil {
		t.Fatalf("Complete failed: %v", err)
	}
	if resp.Text != "Hello from Claude" || resp.InputTokens != 9 || resp.OutputTokens != 4 {
		t.Fatalf("unexpected response: %+v", resp)
	}
}

func TestHTTPProvider_Gemini(t *testing.T) {
	ctx := context.Background()
	secrets := testkit.NewFakeSecretStore(nil)
	_ = secrets.SetSecret(ctx, "gemini_key", "AIzaTestKey")

	client := &fakeHTTPDoer{
		handler: func(req *http.Request, body []byte) (*http.Response, error) {
			wantURL := "https://generativelanguage.googleapis.com/v1beta/models/gemini-2.5-flash:generateContent"
			if req.URL.String() != wantURL {
				t.Fatalf("unexpected URL: %s", req.URL.String())
			}
			if req.Header.Get("x-goog-api-key") != "AIzaTestKey" {
				t.Fatalf("missing x-goog-api-key header")
			}
			var payload map[string]any
			if err := json.Unmarshal(body, &payload); err != nil {
				t.Fatal(err)
			}
			if _, ok := payload["systemInstruction"]; !ok {
				t.Fatalf("expected systemInstruction in payload")
			}
			return jsonResponse(http.StatusOK, `{
				"candidates": [{"content": {"parts": [{"text": "Hello from Gemini"}]}}],
				"usageMetadata": {"promptTokenCount": 7, "candidatesTokenCount": 3}
			}`), nil
		},
	}

	p, err := ai.NewHTTPProvider(ctx, ai.ProviderConfig{
		Kind:      ai.ProviderGemini,
		Model:     "gemini-2.5-flash",
		SecretKey: "gemini_key",
	}, client, secrets)
	if err != nil {
		t.Fatalf("NewHTTPProvider failed: %v", err)
	}

	resp, err := p.Complete(ctx, ai.CompletionRequest{
		SystemPrompt: "Be helpful",
		UserPrompt:   "Hi",
	})
	if err != nil {
		t.Fatalf("Complete failed: %v", err)
	}
	if resp.Text != "Hello from Gemini" || resp.InputTokens != 7 || resp.OutputTokens != 3 {
		t.Fatalf("unexpected response: %+v", resp)
	}
}

func TestHTTPProvider_HTTPErrorAndEmptyResponse(t *testing.T) {
	ctx := context.Background()

	errClient := &fakeHTTPDoer{
		handler: func(_ *http.Request, _ []byte) (*http.Response, error) {
			return jsonResponse(http.StatusUnauthorized, `{"error":"bad key"}`), nil
		},
	}
	p, err := ai.NewHTTPProvider(ctx, ai.ProviderConfig{Kind: ai.ProviderOllama, Model: "llama3"}, errClient, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Complete(ctx, ai.CompletionRequest{UserPrompt: "hi"}); !errors.Is(err, ai.ErrProviderHTTP) {
		t.Fatalf("expected ErrProviderHTTP, got %v", err)
	}

	emptyClient := &fakeHTTPDoer{
		handler: func(_ *http.Request, _ []byte) (*http.Response, error) {
			return jsonResponse(http.StatusOK, `{"choices": []}`), nil
		},
	}
	p2, err := ai.NewHTTPProvider(ctx, ai.ProviderConfig{Kind: ai.ProviderOllama, Model: "llama3"}, emptyClient, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p2.Complete(ctx, ai.CompletionRequest{UserPrompt: "hi"}); !errors.Is(err, ai.ErrEmptyResponse) {
		t.Fatalf("expected ErrEmptyResponse, got %v", err)
	}
}

func TestNewService_FailFast(t *testing.T) {
	clock := testkit.NewFixedClock(time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC))
	fs := testkit.NewInMemoryMindFSWithClock(clock)
	prov := &fakeProvider{}

	if _, err := ai.NewService(ai.Deps{MindFS: fs, Clock: clock}); !errors.Is(err, ai.ErrNilProvider) {
		t.Fatalf("expected ErrNilProvider, got %v", err)
	}
	if _, err := ai.NewService(ai.Deps{Provider: prov, Clock: clock}); !errors.Is(err, ai.ErrNilMindFS) {
		t.Fatalf("expected ErrNilMindFS, got %v", err)
	}
	if _, err := ai.NewService(ai.Deps{Provider: prov, MindFS: fs}); !errors.Is(err, ai.ErrNilClock) {
		t.Fatalf("expected ErrNilClock, got %v", err)
	}
}

func TestService_Rewrite_DiffAndNoFSMutation(t *testing.T) {
	ctx := context.Background()
	clock := testkit.NewFixedClock(time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC))
	fs := testkit.NewInMemoryMindFSWithClock(clock)
	prov := &fakeProvider{
		resp: ai.CompletionResponse{
			Text: "Line 1\nLine 2 updated\nLine 3\nLine 4",
		},
	}

	svc, err := ai.NewService(ai.Deps{Provider: prov, MindFS: fs, Clock: clock})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := svc.Rewrite(ctx, ai.RewriteRequest{Text: "", Instruction: "fix"}); !errors.Is(err, ai.ErrEmptyInput) {
		t.Fatalf("expected ErrEmptyInput for empty text, got %v", err)
	}
	if _, err := svc.Rewrite(ctx, ai.RewriteRequest{Text: "hello", Instruction: "  "}); !errors.Is(err, ai.ErrEmptyInput) {
		t.Fatalf("expected ErrEmptyInput for empty instruction, got %v", err)
	}

	res, err := svc.Rewrite(ctx, ai.RewriteRequest{
		Text:        "Line 1\nLine 2 old\nLine 3",
		Instruction: "Make line 2 updated and add line 4",
	})
	if err != nil {
		t.Fatalf("Rewrite failed: %v", err)
	}

	if res.Original != "Line 1\nLine 2 old\nLine 3" {
		t.Fatalf("unexpected Original: %q", res.Original)
	}
	if res.Rewritten != "Line 1\nLine 2 updated\nLine 3\nLine 4" {
		t.Fatalf("unexpected Rewritten: %q", res.Rewritten)
	}

	wantDiff := []ai.DiffLine{
		{Kind: ai.DiffSame, Text: "Line 1"},
		{Kind: ai.DiffDel, Text: "Line 2 old"},
		{Kind: ai.DiffAdd, Text: "Line 2 updated"},
		{Kind: ai.DiffSame, Text: "Line 3"},
		{Kind: ai.DiffAdd, Text: "Line 4"},
	}
	if len(res.DiffLines) != len(wantDiff) {
		t.Fatalf("diff length mismatch: got %+v, want %+v", res.DiffLines, wantDiff)
	}
	for i := range wantDiff {
		if res.DiffLines[i] != wantDiff[i] {
			t.Fatalf("diff[%d] = %+v, want %+v", i, res.DiffLines[i], wantDiff[i])
		}
	}

	files, err := fs.ListFiles(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 0 {
		t.Fatalf("Rewrite must not mutate MindFS, found files: %+v", files)
	}
}

func TestService_Summarize_WithAndWithoutTodos(t *testing.T) {
	ctx := context.Background()
	clock := testkit.NewFixedClock(time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC))
	fs := testkit.NewInMemoryMindFSWithClock(clock)
	prov := &fakeProvider{
		resp: ai.CompletionResponse{
			Text: "- Discussed Q4 roadmap\n- Agreed on release date\n- [ ] Send spec to Alice\n  - [ ] Schedule review [due:: 2026-12-01]",
		},
	}

	svc, err := ai.NewService(ai.Deps{Provider: prov, MindFS: fs, Clock: clock})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := svc.Summarize(ctx, ai.SummarizeRequest{Text: "  "}); !errors.Is(err, ai.ErrEmptyInput) {
		t.Fatalf("expected ErrEmptyInput, got %v", err)
	}

	resNoTodos, err := svc.Summarize(ctx, ai.SummarizeRequest{
		Text:         "Long meeting transcript...",
		ExtractTodos: false,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(resNoTodos.SuggestedTodos) != 0 {
		t.Fatalf("expected no SuggestedTodos when ExtractTodos=false, got %+v", resNoTodos.SuggestedTodos)
	}

	resWithTodos, err := svc.Summarize(ctx, ai.SummarizeRequest{
		Text:         "Long meeting transcript...",
		ExtractTodos: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	wantTodos := []string{
		"- [ ] Send spec to Alice",
		"- [ ] Schedule review [due:: 2026-12-01]",
	}
	if len(resWithTodos.SuggestedTodos) != len(wantTodos) {
		t.Fatalf("got todos %+v, want %+v", resWithTodos.SuggestedTodos, wantTodos)
	}
	for i := range wantTodos {
		if resWithTodos.SuggestedTodos[i] != wantTodos[i] {
			t.Fatalf("todo[%d] = %q, want %q", i, resWithTodos.SuggestedTodos[i], wantTodos[i])
		}
	}
}

func TestService_Research_LocalAndWebCitations(t *testing.T) {
	ctx := context.Background()
	clock := testkit.NewFixedClock(time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC))
	fs := testkit.NewInMemoryMindFSWithClock(clock)
	prov := &fakeProvider{
		resp: ai.CompletionResponse{
			Text: "# Research: Go Concurrency\n\nLocal notes mention channels [[notes/go.md]].\nExternal docs explain select statements [Source](https://go.dev/doc/effective_go).",
		},
	}
	searcher := &fakeSearcher{
		hits: []ai.SearchHit{
			{Path: "notes/go.md", Title: "Go Notes", Snippet: "Use channels to communicate"},
		},
	}
	fetcher := &fakeWebFetcher{
		pages: map[string]string{
			"https://go.dev/doc/effective_go": "Effective Go concurrency section",
		},
	}

	svc, err := ai.NewService(ai.Deps{
		Provider:   prov,
		MindFS:     fs,
		Clock:      clock,
		Searcher:   searcher,
		WebFetcher: fetcher,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Guarded path rejection.
	_, err = svc.Research(ctx, ai.ResearchRequest{
		Prompt:         "Go concurrency",
		TargetNotePath: "events/2026-11-29T12-00-00.md",
	})
	if !errors.Is(err, ports.ErrProtectedEventsDir) {
		t.Fatalf("expected ErrProtectedEventsDir, got %v", err)
	}

	// Disallowed URL scheme rejection.
	_, err = svc.Research(ctx, ai.ResearchRequest{
		Prompt:         "Go concurrency",
		TargetNotePath: "research/go.md",
		WebURLs:        []string{"file:///etc/passwd"},
	})
	if !errors.Is(err, ports.ErrDisallowedURLScheme) {
		t.Fatalf("expected ErrDisallowedURLScheme, got %v", err)
	}

	// Successful research write.
	res, err := svc.Research(ctx, ai.ResearchRequest{
		Prompt:         "Go concurrency",
		TargetNotePath: "research/go.md",
		WebURLs:        []string{"https://go.dev/doc/effective_go"},
	})
	if err != nil {
		t.Fatalf("Research failed: %v", err)
	}

	if res.TargetNotePath != "research/go.md" {
		t.Fatalf("unexpected TargetNotePath: %q", res.TargetNotePath)
	}
	if len(res.LocalSources) != 1 || res.LocalSources[0] != "notes/go.md" {
		t.Fatalf("unexpected LocalSources: %+v", res.LocalSources)
	}
	if len(res.WebSources) != 1 || res.WebSources[0] != "https://go.dev/doc/effective_go" {
		t.Fatalf("unexpected WebSources: %+v", res.WebSources)
	}

	written, err := fs.ReadFile(ctx, "research/go.md")
	if err != nil {
		t.Fatalf("expected note to be written to MindFS: %v", err)
	}
	if !strings.Contains(string(written), "[Source](https://go.dev/doc/effective_go)") {
		t.Fatalf("expected citation in written note, got:\n%s", string(written))
	}
	if !strings.Contains(prov.requests[0].UserPrompt, "Effective Go concurrency section") {
		t.Fatalf("expected web content in provider prompt, got:\n%s", prov.requests[0].UserPrompt)
	}
	if !strings.Contains(prov.requests[0].UserPrompt, "notes/go.md") {
		t.Fatalf("expected local search hit in provider prompt, got:\n%s", prov.requests[0].UserPrompt)
	}
}

func TestService_Research_MissingWebFetcherFailFast(t *testing.T) {
	ctx := context.Background()
	clock := testkit.NewFixedClock(time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC))
	fs := testkit.NewInMemoryMindFSWithClock(clock)
	prov := &fakeProvider{resp: ai.CompletionResponse{Text: "ok"}}

	svc, err := ai.NewService(ai.Deps{Provider: prov, MindFS: fs, Clock: clock})
	if err != nil {
		t.Fatal(err)
	}

	_, err = svc.Research(ctx, ai.ResearchRequest{
		Prompt:         "Topic",
		TargetNotePath: "research/topic.md",
		WebURLs:        []string{"https://example.com"},
	})
	if !errors.Is(err, ai.ErrNilWebFetcher) {
		t.Fatalf("expected ErrNilWebFetcher, got %v", err)
	}
}

func TestHTTPProvider_EnforcesHTTPSForCloudProviders(t *testing.T) {
	secrets := testkit.NewFakeSecretStore(map[string]string{
		"ai.openai.api_key": "sk-test",
	})
	_, err := ai.NewHTTPProvider(context.Background(), ai.ProviderConfig{
		Kind:     ai.ProviderOpenAI,
		Endpoint: "http://api.openai.com/v1",
		Model:    "gpt-4o-mini",
	}, &fakeHTTPDoer{}, secrets)
	if !errors.Is(err, ai.ErrUnsupportedProvider) {
		t.Fatalf("expected ErrUnsupportedProvider for http:// cloud endpoint, got %v", err)
	}
}

func TestHTTPProvider_BlocksPrivateAndLoopbackEndpointsForCloudProviders(t *testing.T) {
	secrets := testkit.NewFakeSecretStore(map[string]string{
		"ai.openai.api_key":    "sk-test",
		"ai.anthropic.api_key": "sk-ant",
		"ai.gemini.api_key":    "sk-gem",
	})

	ssrfEndpoints := []string{
		"https://127.0.0.1:8443/v1",
		"https://localhost/v1",
		"https://169.254.169.254/latest",
		"https://10.0.0.1/v1",
		"https://192.168.1.10/v1",
	}
	for _, kind := range []string{ai.ProviderOpenAI, ai.ProviderAnthropic, ai.ProviderGemini} {
		for _, ep := range ssrfEndpoints {
			_, err := ai.NewHTTPProvider(context.Background(), ai.ProviderConfig{
				Kind:      kind,
				Endpoint:  ep,
				Model:     "test-model",
				SecretKey: "ai." + kind + ".api_key",
			}, &fakeHTTPDoer{}, secrets)
			if !errors.Is(err, ports.ErrDisallowedURLHost) {
				t.Fatalf("kind=%s endpoint=%s: expected ErrDisallowedURLHost, got %v", kind, ep, err)
			}
		}
	}

	// Ollama is local-first and must continue to allow loopback endpoints.
	if _, err := ai.NewHTTPProvider(context.Background(), ai.ProviderConfig{
		Kind:     ai.ProviderOllama,
		Endpoint: "http://127.0.0.1:11434/v1",
		Model:    "llama3",
	}, &fakeHTTPDoer{}, secrets); err != nil {
		t.Fatalf("expected Ollama loopback endpoint to be allowed, got %v", err)
	}
}

func TestService_Research_AppendsSourcesAndBlocksSSRF(t *testing.T) {
	ctx := context.Background()
	clock := testkit.NewFixedClock(time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC))
	fs := testkit.NewInMemoryMindFSWithClock(clock)
	prov := &fakeProvider{resp: ai.CompletionResponse{
		Text:         "# Summary without explicit link",
		Model:        "gpt-4o-mini",
		InputTokens:  42,
		OutputTokens: 17,
	}}
	fetcher := &fakeWebFetcher{
		pages: map[string]string{"https://example.com/a": "body A"},
	}
	svc, err := ai.NewService(ai.Deps{Provider: prov, MindFS: fs, Clock: clock, WebFetcher: fetcher})
	if err != nil {
		t.Fatal(err)
	}

	res, err := svc.Research(ctx, ai.ResearchRequest{
		Prompt:         "Example",
		TargetNotePath: "research/example.md",
		WebURLs:        []string{"https://example.com/a"},
	})
	if err != nil {
		t.Fatalf("Research() error = %v", err)
	}
	if !strings.Contains(res.Content, "## Sources") || !strings.Contains(res.Content, "https://example.com/a") {
		t.Fatalf("expected ## Sources fallback citation, got:\n%s", res.Content)
	}
	if res.Model != "gpt-4o-mini" || res.InputTokens != 42 || res.OutputTokens != 17 {
		t.Fatalf("expected token/model telemetry preserved, got %+v", res)
	}

	for _, ssrfURL := range []string{"http://127.0.0.1:11434/api/tags", "http://169.254.169.254/latest/meta-data/"} {
		_, err := svc.Research(ctx, ai.ResearchRequest{
			Prompt:         "Probe",
			TargetNotePath: "research/probe.md",
			WebURLs:        []string{ssrfURL},
		})
		if !errors.Is(err, ports.ErrDisallowedURLHost) {
			t.Fatalf("expected ErrDisallowedURLHost for %s, got %v", ssrfURL, err)
		}
	}
}
