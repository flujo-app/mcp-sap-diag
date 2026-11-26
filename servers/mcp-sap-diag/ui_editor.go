package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

type uiReplaceEditorTextArgs struct {
	ID               string `json:"id" jsonschema:"Editor control ID returned by diag_list_controls"`
	ExpectedRevision string `json:"expected_revision" jsonschema:"Revision returned by diag_list_controls for the editor screen"`
	Text             string `json:"text" jsonschema:"Complete replacement ABAP source with LF line endings"`
	ExpectedSHA256   string `json:"expected_sha256,omitempty" jsonschema:"Optional SHA-256 of the source returned by diag_read_control"`
}

// frontendEditorState retains source decoded from the callback SAP accepted
// immediately before rendering an editor screen. Its revision ties the text
// to that exact screen, so later navigation cannot present stale content.
type frontendEditorState struct {
	program          string
	source           string
	renderedRevision string
}

func withholdUnvalidatedFrameworkStatusActions(snapshot *uiSnapshot) {
	for i := range snapshot.Controls {
		control := &snapshot.Controls[i]
		if control.Source != "function" && control.Source != "menu" {
			continue
		}
		kept := control.Actions[:0]
		removed := false
		for _, action := range control.Actions {
			if action == "click" {
				removed = true
				continue
			}
			kept = append(kept, action)
		}
		control.Actions = kept
		if removed {
			control.Limitation = "Control Framework screen function event is not validated through the general click action"
		}
	}
}

func (s *liveSession) appendRenderedEditorLocked(snapshot *uiSnapshot) {
	if s.editorState == nil || s.editorState.renderedRevision == "" ||
		snapshot.Revision != s.editorState.renderedRevision ||
		snapshot.ControlPending || snapshot.DialogLayers > 1 {
		return
	}
	preview := []rune(s.editorState.source)
	truncated := len(preview) > 120
	if truncated {
		preview = preview[:120]
	}
	actions := []string{"read"}
	state := "read_only"
	limitation := "Source read from an A4H-accepted editor callback; text mutation is not validated on this screen"
	hasSave := false
	for _, control := range snapshot.Controls {
		if control.Source == "function" && control.Number == 11 &&
			strings.EqualFold(control.Text, "Save") {
			hasSave = true
			break
		}
	}
	if hasSave && (strings.HasPrefix(s.editorState.program, "Z") ||
		strings.HasPrefix(s.editorState.program, "Y")) {
		actions = append(actions, "replace_text")
		state = "editable"
		limitation = "replace_text uses the observed A4H editor Save exchange and closes the session for an independent DIAG readback"
	}
	snapshot.Controls = append(snapshot.Controls, uiControl{
		ID: "editor:0", Source: "control_framework", Kind: "editor",
		Name: s.editorState.program, Text: string(preview),
		State: state, TextBytes: len(s.editorState.source),
		Truncated: truncated, Layer: snapshot.ActiveLayer,
		Limitation: limitation, Actions: actions,
	})
	withholdUnvalidatedFrameworkStatusActions(snapshot)
	snapshot.Coverage += "; retained editor source after accepted A4H callback"
}

// replaceEditorText uses the open, revision-checked Change editor. SAP's Save
// callbacks carry the new buffer; a separate DIAG session verifies the source
// after closing the editing connection, as required by the observed A4H flow.
func (s *liveSession) replaceEditorText(ctx context.Context, address string,
	args uiReplaceEditorTextArgs) (writeReportResult, error) {
	s.mu.Lock()
	if s.conn == nil {
		s.mu.Unlock()
		return writeReportResult{}, errors.New("no DIAG session is open")
	}
	snapshot, err := s.controlsFromCurrentLocked()
	if err != nil {
		s.mu.Unlock()
		return writeReportResult{}, err
	}
	control, err := lookupUIControl(snapshot, uiControlIDArgs{
		ID: args.ID, ExpectedRevision: args.ExpectedRevision,
	}, "replace_text")
	if err != nil {
		s.mu.Unlock()
		return writeReportResult{}, err
	}
	if control.ID != "editor:0" || s.editorState == nil ||
		s.editorState.renderedRevision != snapshot.Revision {
		s.mu.Unlock()
		return writeReportResult{}, errors.New("editable source is not on the current editor screen")
	}
	program, before := s.editorState.program, s.editorState.source
	s.mu.Unlock()

	desired, normalized, err := normalizeReportReplacement(program, args.Text)
	if err != nil {
		return writeReportResult{}, err
	}
	beforeHash := sourceDigest(before)
	if args.ExpectedSHA256 != "" && !strings.EqualFold(args.ExpectedSHA256, beforeHash) {
		return writeReportResult{}, errors.New("editor source does not match expected_sha256")
	}
	if desired == before {
		return writeReportResult{Program: program, SourceChars: utf8.RuneCountInString(before),
			BeforeSHA256: beforeHash, AfterSHA256: beforeHash, Verified: true,
			NormalizedTrailingNewlines: normalized, Status: "editor source already matches"}, nil
	}
	if _, err := s.submitWithActionExpected(ctx, nil, false, "", -3,
		args.ExpectedRevision); err != nil {
		return writeReportResult{}, fmt.Errorf("opening editor Save exchange: %w", err)
	}
	if _, err := s.answerSaveObjectControl(ctx); err != nil {
		return writeReportResult{}, fmt.Errorf("Save object reply: %w", err)
	}
	if _, err := s.answerSaveURLControl(ctx); err != nil {
		return writeReportResult{}, fmt.Errorf("Save URL reply: %w", err)
	}
	if _, err := s.answerSaveSourceTransfer(ctx, desired); err != nil {
		return writeReportResult{}, fmt.Errorf("source transfer reply: %w", err)
	}
	if err := s.close(); err != nil {
		return writeReportResult{}, fmt.Errorf("closing edited DIAG session: %w", err)
	}
	var verifier liveSession
	verified, err := verifier.readReportSourceDirect(ctx, address, program)
	if err != nil {
		return writeReportResult{}, fmt.Errorf("fresh DIAG readback after editor Save: %w", err)
	}
	afterHash := sourceDigest(verified.Source)
	result := writeReportResult{Program: program,
		SourceChars:  utf8.RuneCountInString(verified.Source),
		BeforeSHA256: beforeHash, AfterSHA256: afterHash,
		Verified:                   verified.Source == desired,
		NormalizedTrailingNewlines: normalized,
		Status:                     "source saved from editor control and independently read back; session closed"}
	if !result.Verified {
		return result, errors.New("fresh DIAG readback differs from requested editor source")
	}
	return result, nil
}
