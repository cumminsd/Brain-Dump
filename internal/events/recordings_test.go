package events_test

import (
	"reflect"
	"testing"

	"github.com/darin/braindump/internal/events"
)

func TestEventRecordingsHelpers(t *testing.T) {
	t.Parallel()

	md := "---\ntype: event\naudio:\n  - \"[[assets/audio/a.wav]]\"\n  - \"[[assets/audio/b.wav|Clip B]]\"\n  - \"[[assets/audio/a.wav]]\"\n---\n# Meeting\n\n## Transcript\n\n- **[00:01] Speaker 1:** Hello\n- **[00:03] Speaker 10:** Checking prefix\n- **[00:05] Me:** Hi\n\n## Notes\n\nFollow-up\n"

	t.Run("audio paths", func(t *testing.T) {
		audio := events.ParseEventAudioPaths(md)
		if !reflect.DeepEqual(audio, []string{"assets/audio/a.wav", "assets/audio/b.wav"}) {
			t.Fatalf("unexpected audio paths: %+v", audio)
		}
		scalar := "---\naudio: assets/audio/single.wav\n---\n"
		if got := events.ParseEventAudioPaths(scalar); !reflect.DeepEqual(got, []string{"assets/audio/single.wav"}) {
			t.Fatalf("unexpected scalar audio path: %+v", got)
		}
	})

	t.Run("speakers and rename", func(t *testing.T) {
		speakers := events.ExtractTranscriptSpeakers(md)
		if !reflect.DeepEqual(speakers, []string{"Speaker 1", "Speaker 10", "Me"}) {
			t.Fatalf("unexpected speakers: %+v", speakers)
		}

		// Prefix-similar speaker names must not collide.
		renamed := events.RenameTranscriptSpeaker(md, "Speaker 1", "Alice")
		if got := events.ExtractTranscriptSpeakers(renamed); !reflect.DeepEqual(got, []string{"Alice", "Speaker 10", "Me"}) {
			t.Fatalf("unexpected speakers after rename: %+v", got)
		}

		// Newline injection and empty no-ops must return input unchanged.
		if got := events.RenameTranscriptSpeaker(renamed, "Alice", "Bob\n- [ ] Injected"); got != renamed {
			t.Fatal("expected newline in newName to be rejected as no-op")
		}
		if got := events.RenameTranscriptSpeaker(renamed, "Alice", "   "); got != renamed {
			t.Fatal("expected blank newName to be a no-op")
		}
	})

	t.Run("extract transcript and upsert summary", func(t *testing.T) {
		transcript := events.ExtractEventTranscript(md)
		wantTranscript := "- **[00:01] Speaker 1:** Hello\n- **[00:03] Speaker 10:** Checking prefix\n- **[00:05] Me:** Hi"
		if transcript != wantTranscript {
			t.Fatalf("unexpected extracted transcript:\n%q", transcript)
		}

		meta := events.ExtractEventRecordingMetadata(md)
		if len(meta.AudioPaths) != 2 || len(meta.TranscriptSpeakers) != 3 || meta.TranscriptText != wantTranscript {
			t.Fatalf("unexpected ExtractEventRecordingMetadata: %+v", meta)
		}

		withSummary := events.UpsertEventSummary(md, "- Discussed kickoff.\n- [ ] Send notes")
		if events.ExtractEventTranscript(withSummary) != wantTranscript {
			t.Fatalf("expected UpsertEventSummary to preserve transcript:\n%s", withSummary)
		}

		updated := events.UpsertEventSummary(withSummary, "- Updated summary bullet.")
		if updated == withSummary {
			t.Fatal("expected existing summary to be replaced")
		}

		// Event without ## Transcript or ## Summary appends ## Summary at end.
		noSections := "---\ntype: event\n---\n# Plain Event\n\nSome notes.\n"
		appended := events.UpsertEventSummary(noSections, "Key takeaway.")
		if appended != "---\ntype: event\n---\n# Plain Event\n\nSome notes.\n\n## Summary\n\nKey takeaway.\n" {
			t.Fatalf("unexpected append-to-end summary:\n%q", appended)
		}

		if got := events.UpsertEventSummary(noSections, "  \n "); got != noSections {
			t.Fatal("expected blank summaryText to be a no-op")
		}
	})
}
