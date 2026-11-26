package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
)

type activateReportArgs struct {
	Program        string `json:"program" jsonschema:"Existing local Z or Y executable report to activate"`
	ExpectedSHA256 string `json:"expected_sha256,omitempty" jsonschema:"Optional SHA-256 of current UTF-8 source, to reject concurrent changes"`
}

type activateReportResult struct {
	Program      string `json:"program"`
	SourceSHA256 string `json:"source_sha256"`
	BeforeStatus string `json:"before_status"`
	AfterStatus  string `json:"after_status"`
	Verified     bool   `json:"verified"`
	Status       string `json:"status"`
}

func reportEditorStatus(s screen) string {
	for _, field := range s.Fields {
		if field.Name == "STATUS_TEXT" {
			return strings.TrimSpace(field.Text)
		}
	}
	return ""
}

// openChangeEditor reaches the A4H SE38 Change source editor and returns its
// current buffer. The caller owns the open DIAG session until it closes it.
func (s *liveSession) openChangeEditor(ctx context.Context, address, name string) (screen, reportSource, error) {
	user, password := os.Getenv("SAP_DIAG_USER"), os.Getenv("SAP_DIAG_PASSWORD")
	if user == "" || password == "" {
		return screen{}, reportSource{}, errors.New("set SAP_DIAG_USER and SAP_DIAG_PASSWORD in the MCP server environment")
	}
	if _, err := s.open(ctx, address); err != nil {
		return screen{}, reportSource{}, err
	}
	fields := map[string]string{"RSYST-BNAME": user, "RSYST-BCODE": password}
	if client := os.Getenv("SAP_DIAG_CLIENT"); client != "" {
		fields["RSYST-MANDT"] = client
	}
	if language := os.Getenv("SAP_DIAG_LANGUAGE"); language != "" {
		fields["RSYST-LANGU"] = language
	}
	if _, err := s.submit(ctx, fields, true); err != nil {
		return screen{}, reportSource{}, fmt.Errorf("DIAG logon: %w", err)
	}
	if _, err := s.rebuildFirstControlResearch(ctx); err != nil {
		return screen{}, reportSource{}, fmt.Errorf("logon frontend reply: %w", err)
	}
	if _, err := s.submitWithOK(ctx, nil, false, "/nSE38"); err != nil {
		return screen{}, reportSource{}, fmt.Errorf("opening SE38: %w", err)
	}
	if _, err := s.answerSecondControlResearch(ctx); err != nil {
		return screen{}, reportSource{}, fmt.Errorf("SE38 frontend reply: %w", err)
	}
	if _, err := s.submitWithOK(ctx, map[string]string{"RS38M-PROGRAMM": name}, false, "=CHAP"); err != nil {
		return screen{}, reportSource{}, fmt.Errorf("opening report for change: %w", err)
	}
	if _, err := s.answerThirdControlResearch(ctx); err != nil {
		return screen{}, reportSource{}, fmt.Errorf("editor features reply: %w", err)
	}
	if _, err := s.answerFourthControlResearch(ctx); err != nil {
		return screen{}, reportSource{}, fmt.Errorf("editor setup reply: %w", err)
	}
	if _, err := s.answerNoTableControlResearch(ctx); err != nil {
		return screen{}, reportSource{}, fmt.Errorf("editor no-table reply: %w", err)
	}
	source, err := s.readReportSource(name)
	if err != nil {
		return screen{}, reportSource{}, fmt.Errorf("reading report source: %w", err)
	}
	ready, err := s.answerSixthControlResearch(ctx, name)
	if err != nil {
		return screen{}, reportSource{}, fmt.Errorf("final editor setup reply: %w", err)
	}
	if !screenHasField(ready, "SOURCE_ID") {
		return screen{}, reportSource{}, errors.New("SE38 Change did not open the expected source editor")
	}
	return ready, source, nil
}

// activateLocalReportDirect follows the native menu and inactive-objects
// confirmation events. It closes that session at the redraw-only frontend
// callback and verifies source and active status in a fresh DIAG session.
func (s *liveSession) activateLocalReportDirect(ctx context.Context, address string, args activateReportArgs) (activateReportResult, error) {
	name, err := normalizeReportName(args.Program)
	if err != nil {
		return activateReportResult{}, err
	}
	if !(strings.HasPrefix(name, "Z") || strings.HasPrefix(name, "Y")) || len(name) > 30 {
		return activateReportResult{}, errors.New("direct activation is limited to local Z or Y reports of at most 30 characters")
	}
	before, source, err := s.openChangeEditor(ctx, address, name)
	if err != nil {
		_ = s.close()
		return activateReportResult{}, err
	}
	defer s.close()
	beforeHash := sourceDigest(source.Source)
	if args.ExpectedSHA256 != "" && !strings.EqualFold(args.ExpectedSHA256, beforeHash) {
		return activateReportResult{}, errors.New("current report source does not match expected_sha256")
	}
	beforeStatus := reportEditorStatus(before)
	if beforeStatus != "Inactive" && beforeStatus != "Active" {
		return activateReportResult{}, fmt.Errorf("unexpected report status %q", beforeStatus)
	}
	if beforeStatus == "Inactive" {
		if _, err := s.openActivationListResearch(ctx); err != nil {
			return activateReportResult{}, fmt.Errorf("opening inactive-objects list: %w", err)
		}
		if _, err := s.confirmActivationResearch(ctx, name); err != nil {
			return activateReportResult{}, fmt.Errorf("confirming local report activation: %w", err)
		}
	}
	// The observed A4H flow stores the activation before its final OLE redraw.
	// Close the editor session so the same user can log in for verification.
	if err := s.close(); err != nil {
		return activateReportResult{}, fmt.Errorf("closing activation session: %w", err)
	}
	var verifier liveSession
	after, verifiedSource, err := verifier.openChangeEditor(ctx, address, name)
	if err != nil {
		_ = verifier.close()
		return activateReportResult{}, fmt.Errorf("fresh DIAG activation readback: %w", err)
	}
	defer verifier.close()
	afterStatus := reportEditorStatus(after)
	afterHash := sourceDigest(verifiedSource.Source)
	result := activateReportResult{Program: name, SourceSHA256: afterHash,
		BeforeStatus: beforeStatus, AfterStatus: afterStatus,
		Verified: afterStatus == "Active" && afterHash == beforeHash,
		Status: "activation independently read back"}
	if beforeStatus == "Active" {
		result.Status = "report already active and independently read back"
	}
	if !result.Verified {
		return result, errors.New("fresh DIAG readback did not confirm active status and unchanged source")
	}
	return result, nil
}
