package events

import (
	"regexp"
	"strings"

	"github.com/darin/braindump/internal/mdmeta"
)

var (
	transcriptSpeakerLineRe = regexp.MustCompile(`^(\s*-\s+\*\*\[\d{2}:\d{2}\]\s+)(.+?)(:\*\*\s*.*)$`)
	h2HeadingRe             = regexp.MustCompile(`^##\s+(.+?)\s*$`)
	multiBlankLineRe        = regexp.MustCompile(`\n{3,}`)
)

// EventRecordingMetadata summarizes audio attachments and transcript data for an Event note.
type EventRecordingMetadata struct {
	AudioPaths         []string `json:"audioPaths"`
	TranscriptSpeakers []string `json:"transcriptSpeakers"`
	TranscriptText     string   `json:"transcriptText"`
}

// ParseEventAudioPaths extracts unique attached audio asset paths from an Event's YAML frontmatter.
func ParseEventAudioPaths(markdown string) []string {
	res := mdmeta.ParseFrontmatter(markdown)
	rawList := res.Frontmatter.AudioFiles
	if len(rawList) == 0 && res.Frontmatter.Audio != "" {
		rawList = []string{res.Frontmatter.Audio}
	}
	out := make([]string, 0, len(rawList))
	seen := make(map[string]bool, len(rawList))
	for _, raw := range rawList {
		cleaned := stripWikiBrackets(raw)
		if pipeIdx := strings.IndexByte(cleaned, '|'); pipeIdx >= 0 {
			cleaned = strings.TrimSpace(cleaned[:pipeIdx])
		}
		if cleaned != "" && !seen[cleaned] {
			seen[cleaned] = true
			out = append(out, cleaned)
		}
	}
	return out
}

// ExtractTranscriptSpeakers returns unique speaker labels in order of appearance from `## Transcript` lines.
func ExtractTranscriptSpeakers(markdown string) []string {
	speakers := []string{}
	seen := make(map[string]bool)
	norm := strings.ReplaceAll(markdown, "\r\n", "\n")
	for _, line := range strings.Split(norm, "\n") {
		m := transcriptSpeakerLineRe.FindStringSubmatch(line)
		if len(m) != 4 {
			continue
		}
		speaker := strings.TrimSpace(m[2])
		if speaker != "" && !seen[speaker] {
			seen[speaker] = true
			speakers = append(speakers, speaker)
		}
	}
	return speakers
}

// RenameTranscriptSpeaker renames a speaker label across all formatted transcript lines in an Event.
func RenameTranscriptSpeaker(markdown, oldName, newName string) string {
	prev := strings.TrimSpace(oldName)
	next := strings.TrimSpace(newName)
	if prev == "" || next == "" || prev == next || strings.ContainsAny(next, "\r\n") {
		return markdown
	}
	norm := strings.ReplaceAll(markdown, "\r\n", "\n")
	lines := strings.Split(norm, "\n")
	for i, line := range lines {
		m := transcriptSpeakerLineRe.FindStringSubmatch(line)
		if len(m) == 4 && strings.TrimSpace(m[2]) == prev {
			lines[i] = m[1] + next + m[3]
		}
	}
	return strings.Join(lines, "\n")
}

// ExtractEventTranscript extracts the body of the `## Transcript` section from an Event note.
func ExtractEventTranscript(markdown string) string {
	norm := strings.ReplaceAll(markdown, "\r\n", "\n")
	lines := strings.Split(norm, "\n")
	fmEnd := mdmeta.FrontmatterEndLine(norm)
	start, end, ok := findH2SectionRange(lines, fmEnd, "Transcript")
	if !ok {
		return ""
	}
	return strings.TrimSpace(strings.Join(lines[start+1:end], "\n"))
}

// UpsertEventSummary inserts or updates a `## Summary` section in an Event note
// (placed right before `## Transcript` when newly inserted).
func UpsertEventSummary(markdown, summaryText string) string {
	cleanSummary := strings.TrimSpace(strings.ReplaceAll(summaryText, "\r\n", "\n"))
	if cleanSummary == "" {
		return markdown
	}
	norm := strings.ReplaceAll(markdown, "\r\n", "\n")
	lines := strings.Split(norm, "\n")
	fmEnd := mdmeta.FrontmatterEndLine(norm)

	summarySection := make([]string, 0, 4+strings.Count(cleanSummary, "\n"))
	summarySection = append(summarySection, "## Summary", "")
	summarySection = append(summarySection, strings.Split(cleanSummary, "\n")...)
	summarySection = append(summarySection, "")

	if sumStart, sumEnd, ok := findH2SectionRange(lines, fmEnd, "Summary"); ok {
		updated := spliceTrimmedSection(lines[:sumStart], summarySection, lines[sumEnd:])
		return strings.Join(updated, "\n")
	}

	if trStart, _, ok := findH2SectionRange(lines, fmEnd, "Transcript"); ok {
		updated := spliceTrimmedSection(lines[:trStart], summarySection, lines[trStart:])
		return strings.Join(updated, "\n")
	}

	base := strings.TrimRight(norm, " \t\n")
	return base + "\n\n" + strings.TrimRight(strings.Join(summarySection, "\n"), " \t\n") + "\n"
}

// ExtractEventRecordingMetadata extracts audio paths, speakers, and transcript body in one call.
func ExtractEventRecordingMetadata(markdown string) EventRecordingMetadata {
	return EventRecordingMetadata{
		AudioPaths:         ParseEventAudioPaths(markdown),
		TranscriptSpeakers: ExtractTranscriptSpeakers(markdown),
		TranscriptText:     ExtractEventTranscript(markdown),
	}
}

func spliceTrimmedSection(before, section, after []string) []string {
	out := make([]string, 0, len(before)+len(section)+len(after))
	out = append(out, before...)
	for len(out) > 0 && strings.TrimSpace(out[len(out)-1]) == "" && len(out) > 1 && strings.TrimSpace(out[len(out)-2]) == "" {
		out = out[:len(out)-1]
	}
	out = append(out, section...)
	for len(after) > 0 && strings.TrimSpace(after[0]) == "" {
		after = after[1:]
	}
	out = append(out, after...)
	return out
}

func findH2SectionRange(lines []string, startFromLine int, headingText string) (headingLine, bodyEndLine int, ok bool) {
	target := strings.ToLower(strings.TrimSpace(headingText))
	headingLine = -1
	for i := startFromLine; i < len(lines); i++ {
		if m := h2HeadingRe.FindStringSubmatch(lines[i]); len(m) == 2 {
			if strings.ToLower(strings.TrimSpace(m[1])) == target {
				headingLine = i
				break
			}
		}
	}
	if headingLine < 0 {
		return 0, 0, false
	}
	bodyEndLine = len(lines)
	for i := headingLine + 1; i < len(lines); i++ {
		if h2HeadingRe.MatchString(lines[i]) {
			bodyEndLine = i
			break
		}
	}
	return headingLine, bodyEndLine, true
}
