//go:build integration

package integration_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/darin/braindump/internal/ai"
	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/recorder"
	"github.com/darin/braindump/internal/semantic"
	"github.com/darin/braindump/internal/testkit"
	"github.com/darin/braindump/internal/transcriber"
)

type integCaptureSession struct {
	mic     []int16
	speaker []int16
}

func (s *integCaptureSession) Stop() ([]int16, []int16, error) {
	return s.mic, s.speaker, nil
}

type integCaptureDriver struct {
	session *integCaptureSession
}

func (d *integCaptureDriver) StartCapture(_ context.Context, _ int) (recorder.CaptureSession, error) {
	return d.session, nil
}

type integTranscriber struct{}

func (integTranscriber) Transcribe(_ context.Context, _ string, audio []byte) (transcriber.TranscriptResult, error) {
	if len(audio) == 0 {
		return transcriber.TranscriptResult{}, transcriber.ErrEmptyAudio
	}
	return transcriber.TranscriptResult{
		Text:     "We agreed to ship the hybrid search index by Friday.",
		Provider: transcriber.ProviderLocalWhisper,
		Model:    "ggml-base.en",
		Segments: []transcriber.Segment{
			{StartSec: 0, EndSec: 4, Text: "We agreed to ship the hybrid search index by Friday."},
		},
	}, nil
}

type integAIProvider struct{}

func (integAIProvider) Complete(_ context.Context, req ai.CompletionRequest) (ai.CompletionResponse, error) {
	return ai.CompletionResponse{
		Text:         "- Ship hybrid search index by Friday\n- [ ] Verify semantic vector scores [category:: Engineering]",
		Model:        "fake-llm",
		InputTokens:  len(req.UserPrompt) / 4,
		OutputTokens: 24,
	}, nil
}

type integAISearcher struct{}

func (integAISearcher) SearchFTS(_ context.Context, _ string, _ int) ([]ai.SearchHit, error) {
	return []ai.SearchHit{
		{Path: "Notes/Search.md", Title: "Search Architecture", Snippet: "RRF combines lexical and semantic ranks."},
	}, nil
}

type integWebFetcher struct{}

func (integWebFetcher) Fetch(_ context.Context, rawURL string) (string, error) {
	return "Fetched summary from " + rawURL, nil
}

func TestPhase6_RecordTranscribeSummarizeAndSemanticFusion(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	clock := testkit.NewFixedClock(time.Date(2026, 12, 1, 14, 0, 0, 0, time.UTC))
	fs := testkit.NewInMemoryMindFSWithClock(clock)
	bus := testkit.NewInMemoryEventBus()

	eventPath := "events/2026-12-01T14-00-00.md"
	if err := fs.WriteFileAtomic(ctx, eventPath, []byte("# Design Sync\n"), ports.WriteScopeEventEngine); err != nil {
		t.Fatal(err)
	}

	// 1. Record dual-channel audio and persist WAV linked to the Event.
	recSvc, err := recorder.NewService(recorder.Deps{
		MindFS: fs,
		CaptureDriver: &integCaptureDriver{
			session: &integCaptureSession{
				mic:     []int16{100, -100, 250, -250},
				speaker: []int16{50, -50, 125, -125},
			},
		},
		Clock:    clock,
		EventBus: bus,
	})
	if err != nil {
		t.Fatalf("recorder.NewService: %v", err)
	}
	if _, err := recSvc.StartRecording(ctx, eventPath); err != nil {
		t.Fatalf("StartRecording: %v", err)
	}
	clock.Advance(5 * time.Second)
	recRes, err := recSvc.StopRecording(ctx)
	if err != nil {
		t.Fatalf("StopRecording: %v", err)
	}
	if !strings.HasPrefix(recRes.AssetPath, "assets/audio/") {
		t.Fatalf("unexpected audio asset path: %q", recRes.AssetPath)
	}

	// 2. Transcribe recorded WAV and append to Event.
	trSvc, err := transcriber.NewService(fs, integTranscriber{}, clock, bus)
	if err != nil {
		t.Fatalf("transcriber.NewService: %v", err)
	}
	if _, err := trSvc.TranscribeAndAppend(ctx, recRes.AssetPath, eventPath); err != nil {
		t.Fatalf("TranscribeAndAppend: %v", err)
	}

	eventBytes, err := fs.ReadFile(ctx, eventPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(eventBytes), "## Transcript") {
		t.Fatalf("expected ## Transcript in Event, got:\n%s", string(eventBytes))
	}

	// 3. Summarize transcript + extract todo via AI service.
	aiSvc, err := ai.NewService(ai.Deps{
		Provider:   integAIProvider{},
		MindFS:     fs,
		Clock:      clock,
		Searcher:   integAISearcher{},
		WebFetcher: integWebFetcher{},
	})
	if err != nil {
		t.Fatalf("ai.NewService: %v", err)
	}
	sumRes, err := aiSvc.Summarize(ctx, ai.SummarizeRequest{
		Text:         string(eventBytes),
		ExtractTodos: true,
	})
	if err != nil {
		t.Fatalf("Summarize: %v", err)
	}
	if len(sumRes.SuggestedTodos) != 1 {
		t.Fatalf("expected 1 suggested todo, got %+v", sumRes.SuggestedTodos)
	}

	// 4. Chunk Markdown and fuse lexical + semantic search hits.
	chunks := semantic.ChunkMarkdown(eventPath, string(eventBytes), 200)
	if len(chunks) == 0 {
		t.Fatal("expected non-empty semantic chunks")
	}
	fused := semantic.ReciprocalRankFusion(
		[]semantic.LexicalHit{{Path: eventPath, Title: "Design Sync", Snippet: "hybrid search"}},
		[]semantic.SemanticHit{{Path: eventPath, Title: "Design Sync", Snippet: "hybrid search", Score: 0.92}},
		5,
	)
	if len(fused) != 1 || fused[0].MatchType != "hybrid" {
		t.Fatalf("expected 1 hybrid fused result, got %+v", fused)
	}
}
