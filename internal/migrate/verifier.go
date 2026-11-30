package migrate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"strings"

	"github.com/darin/braindump/internal/index"
	"github.com/darin/braindump/internal/ports"
)

func verifyMigration(
	ctx context.Context,
	dstFS ports.MindFS,
	writtenEvents []string,
	writtenNotes []string,
	assetSHAByTarget map[string]string,
	expectedTodos int,
) (VerificationReport, error) {
	report := VerificationReport{
		Passed:             true,
		ExpectedTodos:      expectedTodos,
		BrokenLinks:        []string{},
		ChecksumMismatches: []string{},
		FailureReasons:     []string{},
	}

	// 1. Stream asset verification via OpenReader so memory stays O(1) per asset.
	for targetPath, expectedSHA := range assetSHAByTarget {
		if ctx.Err() != nil {
			return VerificationReport{}, ctx.Err()
		}
		rc, err := dstFS.OpenReader(ctx, targetPath)
		if err != nil {
			if ctx.Err() != nil {
				return VerificationReport{}, ctx.Err()
			}
			report.Passed = false
			msg := fmt.Sprintf("%s: read error: %v", targetPath, err)
			report.ChecksumMismatches = append(report.ChecksumMismatches, msg)
			report.FailureReasons = append(report.FailureReasons, msg)
			continue
		}
		h := sha256.New()
		_, copyErr := io.Copy(h, rc)
		closeErr := rc.Close()
		if copyErr != nil {
			report.Passed = false
			msg := fmt.Sprintf("%s: stream error: %v", targetPath, copyErr)
			report.ChecksumMismatches = append(report.ChecksumMismatches, msg)
			report.FailureReasons = append(report.FailureReasons, msg)
			continue
		}
		if closeErr != nil {
			report.Passed = false
			msg := fmt.Sprintf("%s: close error: %v", targetPath, closeErr)
			report.ChecksumMismatches = append(report.ChecksumMismatches, msg)
			report.FailureReasons = append(report.FailureReasons, msg)
			continue
		}
		actualSHA := hex.EncodeToString(h.Sum(nil))
		if actualSHA != expectedSHA {
			report.Passed = false
			msg := fmt.Sprintf("%s: expected %s got %s", targetPath, expectedSHA, actualSHA)
			report.ChecksumMismatches = append(report.ChecksumMismatches, msg)
			report.FailureReasons = append(report.FailureReasons, msg)
			continue
		}
		report.VerifiedAssets++
	}

	entries, listErr := dstFS.ListFiles(ctx)
	if listErr != nil {
		return VerificationReport{}, fmt.Errorf("list destination files: %w", listErr)
	}
	existingFiles := make(map[string]struct{}, len(entries))
	for _, entry := range entries {
		existingFiles[entry.RelPath] = struct{}{}
	}

	// 2. Verify all written Markdown files exist, count preserved todos, and check asset/event links.
	allMD := make([]string, 0, len(writtenEvents)+len(writtenNotes))
	allMD = append(allMD, writtenEvents...)
	allMD = append(allMD, writtenNotes...)

	for _, relPath := range allMD {
		if ctx.Err() != nil {
			return VerificationReport{}, ctx.Err()
		}
		raw, err := dstFS.ReadFile(ctx, relPath)
		if err != nil {
			if ctx.Err() != nil {
				return VerificationReport{}, ctx.Err()
			}
			report.Passed = false
			msg := fmt.Sprintf("%s: missing output file: %v", relPath, err)
			report.BrokenLinks = append(report.BrokenLinks, msg)
			report.FailureReasons = append(report.FailureReasons, msg)
			continue
		}
		report.CheckedFiles++
		parsed, parseErr := index.ParseMarkdown(relPath, raw)
		if parseErr != nil {
			report.Passed = false
			msg := fmt.Sprintf("%s: parse error: %v", relPath, parseErr)
			report.BrokenLinks = append(report.BrokenLinks, msg)
			report.FailureReasons = append(report.FailureReasons, msg)
			continue
		}
		report.PreservedTodos += len(parsed.Todos)

		for _, link := range parsed.Links {
			target := strings.TrimSpace(link.TargetPath)
			if strings.HasPrefix(target, "assets/") {
				if _, ok := assetSHAByTarget[target]; !ok {
					if _, exists := existingFiles[target]; !exists {
						report.Passed = false
						msg := fmt.Sprintf("%s -> %s", relPath, target)
						report.BrokenLinks = append(report.BrokenLinks, msg)
						report.FailureReasons = append(report.FailureReasons, "broken asset link: "+msg)
					}
				}
			}
			if strings.HasPrefix(target, "events/") {
				evFile := ensureMDExt(target)
				if _, exists := existingFiles[evFile]; !exists {
					report.Passed = false
					msg := fmt.Sprintf("%s -> %s", relPath, evFile)
					report.BrokenLinks = append(report.BrokenLinks, msg)
					report.FailureReasons = append(report.FailureReasons, "broken event link: "+msg)
				}
			}
		}
	}

	if report.PreservedTodos < expectedTodos {
		report.Passed = false
		report.FailureReasons = append(report.FailureReasons, fmt.Sprintf("todo count mismatch: preserved %d of %d expected", report.PreservedTodos, expectedTodos))
	}
	return report, nil
}
