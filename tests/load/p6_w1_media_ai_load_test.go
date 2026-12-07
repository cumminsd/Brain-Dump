//go:build load

package load_test

import (
	"context"
	"fmt"
	stdsync "sync"
	"testing"
	"time"

	"github.com/darin/braindump/internal/ai"
	"github.com/darin/braindump/internal/ports"
	"github.com/darin/braindump/internal/semantic"
	"github.com/darin/braindump/internal/testkit"
	"github.com/darin/braindump/internal/transcriber"
)

type loadTranscriber struct{}

func (loadTranscriber) Transcribe(_ context.Context, name string, _ []byte) (transcriber.TranscriptResult, error) {
	return transcriber.TranscriptResult{
		Text:     "Transcript for " + name,
		Provider: transcriber.ProviderLocalWhisper,
		Model:    "base",
		Segments: []transcriber.Segment{{StartSec: 0, EndSec: 2, Text: "Transcript for " + name}},
	}, nil
}

type loadAIProvider struct{}

func (loadAIProvider) Complete(_ context.Context, req ai.CompletionRequest) (ai.CompletionResponse, error) {
	return ai.CompletionResponse{Text: "Summary: " + req.UserPrompt, Model: "fake"}, nil
}

func TestPhase6_Load_ConcurrentTranscriptionAIAndRRF(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	clock := testkit.NewFixedClock(time.Date(2026, 12, 1, 14, 0, 0, 0, time.UTC))
	fs := testkit.NewInMemoryMindFSWithClock(clock)
	bus := testkit.NewInMemoryEventBus()

	trSvc, err := transcriber.NewService(fs, loadTranscriber{}, clock, bus)
	if err != nil {
		t.Fatal(err)
	}
	aiSvc, err := ai.NewService(ai.Deps{Provider: loadAIProvider{}, MindFS: fs, Clock: clock})
	if err != nil {
		t.Fatal(err)
	}

	const workers = 16
	for i := 0; i < workers; i++ {
		audioPath := fmt.Sprintf("assets/audio/rec-%02d.wav", i)
		eventPath := fmt.Sprintf("events/2026-12-01T14-%02d-00.md", i)
		if err := fs.WriteFileAtomic(ctx, audioPath, []byte("RIFF-WAV"), ports.WriteScopeUser); err != nil {
			t.Fatal(err)
		}
		if err := fs.WriteFileAtomic(ctx, eventPath, []byte(fmt.Sprintf("# Event %02d\n", i)), ports.WriteScopeEventEngine); err != nil {
			t.Fatal(err)
		}
	}

	var wg stdsync.WaitGroup
	errs := make(chan error, workers*2)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			audioPath := fmt.Sprintf("assets/audio/rec-%02d.wav", idx)
			eventPath := fmt.Sprintf("events/2026-12-01T14-%02d-00.md", idx)
			if _, err := trSvc.TranscribeAndAppend(ctx, audioPath, eventPath); err != nil {
				errs <- err
				return
			}
			if _, err := aiSvc.Summarize(ctx, ai.SummarizeRequest{Text: fmt.Sprintf("Event %02d text", idx)}); err != nil {
				errs <- err
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent media/ai error: %v", err)
	}

	lex := make([]semantic.LexicalHit, 100)
	sem := make([]semantic.SemanticHit, 100)
	for i := 0; i < 100; i++ {
		p := fmt.Sprintf("Notes/doc-%03d.md", i)
		lex[i] = semantic.LexicalHit{Path: p, Title: p, Snippet: "s"}
		sem[i] = semantic.SemanticHit{Path: p, Title: p, Snippet: "s", Score: 0.8}
	}
	fused := semantic.ReciprocalRankFusion(lex, sem, 20)
	if len(fused) != 20 {
		t.Fatalf("expected 20 fused results, got %d", len(fused))
	}
}
