package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"strings"
	"unicode/utf8"
)

type writeReportArgs struct {
	Program        string `json:"program" jsonschema:"Existing Z or Y executable report to change"`
	Source         string `json:"source" jsonschema:"Complete replacement ABAP source, with LF line endings"`
	ExpectedSHA256 string `json:"expected_sha256,omitempty" jsonschema:"Optional SHA-256 of the current UTF-8 source, to reject concurrent changes"`
}

type writeReportResult struct {
	Program                    string `json:"program"`
	SourceChars                int    `json:"source_chars"`
	BeforeSHA256               string `json:"before_sha256"`
	AfterSHA256                string `json:"after_sha256"`
	Verified                   bool   `json:"verified"`
	NormalizedTrailingNewlines bool   `json:"normalized_trailing_newlines,omitempty"`
	Status                     string `json:"status,omitempty"`
}

func sourceDigest(source string) string {
	sum := sha256.Sum256([]byte(source))
	return fmt.Sprintf("%x", sum[:])
}

func normalizeReportReplacement(name, source string) (string, bool, error) {
	if source == "" || len(source) > maxSourceStream || strings.ContainsAny(source, "\x00\r") {
		return "", false, errors.New("source must be nonempty LF-delimited text without NUL or CR")
	}
	desired := strings.TrimRight(source, "\n")
	if desired == "" || !strings.Contains(strings.ToUpper(desired), "REPORT "+name+".") {
		return "", false, fmt.Errorf("replacement source must include REPORT %s.", name)
	}
	return desired, desired != source, nil
}

// writeReportSourceDirect follows the observed A4H SE38 Change and editor
// Save flow. It reads the current buffer, sends the complete replacement only
// on SAPLCNDP's source transfer request, then verifies a fresh DIAG readback.
func (s *liveSession) writeReportSourceDirect(ctx context.Context, address string, args writeReportArgs) (writeReportResult, error) {
	name, err := normalizeReportName(args.Program)
	if err != nil {
		return writeReportResult{}, err
	}
	if !(strings.HasPrefix(name, "Z") || strings.HasPrefix(name, "Y")) || len(name) > 30 {
		return writeReportResult{}, errors.New("direct source write is limited to existing Z or Y reports of at most 30 characters")
	}
	desiredSource, normalized, err := normalizeReportReplacement(name, args.Source)
	if err != nil {
		return writeReportResult{}, err
	}
	user, password := os.Getenv("SAP_DIAG_USER"), os.Getenv("SAP_DIAG_PASSWORD")
	if user == "" || password == "" {
		return writeReportResult{}, errors.New("set SAP_DIAG_USER and SAP_DIAG_PASSWORD in the MCP server environment")
	}
	if _, err := s.open(ctx, address); err != nil {
		return writeReportResult{}, err
	}
	defer s.close()
	fields := map[string]string{"RSYST-BNAME": user, "RSYST-BCODE": password}
	if client := os.Getenv("SAP_DIAG_CLIENT"); client != "" {
		fields["RSYST-MANDT"] = client
	}
	if language := os.Getenv("SAP_DIAG_LANGUAGE"); language != "" {
		fields["RSYST-LANGU"] = language
	}
	if _, err := s.submit(ctx, fields, true); err != nil {
		return writeReportResult{}, fmt.Errorf("DIAG logon: %w", err)
	}
	if _, err := s.rebuildFirstControlResearch(ctx); err != nil {
		return writeReportResult{}, fmt.Errorf("logon frontend reply: %w", err)
	}
	if _, err := s.submitWithOK(ctx, nil, false, "/nSE38"); err != nil {
		return writeReportResult{}, fmt.Errorf("opening SE38: %w", err)
	}
	if _, err := s.answerSecondControlResearch(ctx); err != nil {
		return writeReportResult{}, fmt.Errorf("SE38 frontend reply: %w", err)
	}
	if _, err := s.submitWithOK(ctx, map[string]string{"RS38M-PROGRAMM": name}, false, "=CHAP"); err != nil {
		return writeReportResult{}, fmt.Errorf("opening report for change: %w", err)
	}
	if _, err := s.answerThirdControlResearch(ctx); err != nil {
		return writeReportResult{}, fmt.Errorf("editor features reply: %w", err)
	}
	if _, err := s.answerFourthControlResearch(ctx); err != nil {
		return writeReportResult{}, fmt.Errorf("editor setup reply: %w", err)
	}
	if _, err := s.answerNoTableControlResearch(ctx); err != nil {
		return writeReportResult{}, fmt.Errorf("editor no-table reply: %w", err)
	}
	before, err := s.readReportSource(name)
	if err != nil {
		return writeReportResult{}, fmt.Errorf("reading current report source: %w", err)
	}
	beforeHash := sourceDigest(before.Source)
	if args.ExpectedSHA256 != "" && !strings.EqualFold(args.ExpectedSHA256, beforeHash) {
		return writeReportResult{}, errors.New("current report source does not match expected_sha256")
	}
	if desiredSource == before.Source {
		return writeReportResult{Program: name, SourceChars: utf8.RuneCountInString(desiredSource), BeforeSHA256: beforeHash,
			AfterSHA256: beforeHash, Verified: true, NormalizedTrailingNewlines: normalized,
			Status: "source already matches"}, nil
	}
	ready, err := s.answerSixthControlResearch(ctx, name)
	if err != nil {
		return writeReportResult{}, fmt.Errorf("final editor setup reply: %w", err)
	}
	if !screenHasField(ready, "SOURCE_ID") {
		return writeReportResult{}, errors.New("SE38 Change did not open the expected source editor")
	}
	if _, err := s.saveEditor(ctx); err != nil {
		return writeReportResult{}, fmt.Errorf("opening editor Save exchange: %w", err)
	}
	if _, err := s.answerSaveObjectControl(ctx); err != nil {
		return writeReportResult{}, fmt.Errorf("Save object reply: %w", err)
	}
	if _, err := s.answerSaveURLControl(ctx); err != nil {
		return writeReportResult{}, fmt.Errorf("Save URL reply: %w", err)
	}
	if _, err := s.answerSaveSourceTransfer(ctx, desiredSource); err != nil {
		return writeReportResult{}, fmt.Errorf("source transfer reply: %w", err)
	}
	// A4H rejects a second logon by the same user while the editing session is
	// open. Close it before the independent verification read.
	if err := s.close(); err != nil {
		return writeReportResult{}, fmt.Errorf("closing changed report session: %w", err)
	}
	verified, err := s.readReportSourceDirect(ctx, address, name)
	if err != nil {
		return writeReportResult{}, fmt.Errorf("fresh DIAG source readback after Save: %w", err)
	}
	afterHash := sourceDigest(verified.Source)
	result := writeReportResult{Program: name, SourceChars: utf8.RuneCountInString(verified.Source), BeforeSHA256: beforeHash,
		AfterSHA256: afterHash, Verified: verified.Source == desiredSource,
		NormalizedTrailingNewlines: normalized, Status: "source saved and independently read back"}
	if !result.Verified {
		return result, errors.New("fresh DIAG readback differs from the requested source")
	}
	return result, nil
}
