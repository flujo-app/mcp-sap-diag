package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
)

type createReportArgs struct {
	Program string `json:"program" jsonschema:"New local Z or Y report name"`
	Title   string `json:"title" jsonschema:"Short ASCII description for the new report"`
}

type createReportResult struct {
	Program     string `json:"program"`
	Title       string `json:"title"`
	Package     string `json:"package"`
	SourceChars int    `json:"source_chars"`
	Verified    bool   `json:"verified"`
}

func screenHasField(s screen, name string) bool {
	for _, field := range s.Fields {
		if field.Name == name {
			return true
		}
	}
	return false
}

// createLocalReportDirect follows the observed A4H SE38 Create, Program
// Attributes and Object Directory Entry dynpros. It verifies the resulting
// object with a second fresh DIAG session and the generated source reader.
func (s *liveSession) createLocalReportDirect(ctx context.Context, address string, args createReportArgs) (createReportResult, error) {
	name, err := normalizeReportName(args.Program)
	if err != nil {
		return createReportResult{}, err
	}
	if len(name) > 30 || !(strings.HasPrefix(name, "Z") || strings.HasPrefix(name, "Y")) {
		return createReportResult{}, errors.New("new local report must have a Z or Y name of at most 30 characters")
	}
	title := strings.TrimSpace(args.Title)
	if title == "" || len(title) > 60 {
		return createReportResult{}, errors.New("report title must contain 1 to 60 ASCII characters")
	}
	for _, b := range []byte(title) {
		if b < 0x20 || b > 0x7e {
			return createReportResult{}, errors.New("report title contains a character outside the supported ASCII codepage")
		}
	}
	user, password := os.Getenv("SAP_DIAG_USER"), os.Getenv("SAP_DIAG_PASSWORD")
	if user == "" || password == "" {
		return createReportResult{}, errors.New("set SAP_DIAG_USER and SAP_DIAG_PASSWORD in the MCP server environment")
	}
	if _, err := s.open(ctx, address); err != nil {
		return createReportResult{}, err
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
		return createReportResult{}, fmt.Errorf("DIAG logon: %w", err)
	}
	if _, err := s.rebuildFirstControlResearch(ctx); err != nil {
		return createReportResult{}, fmt.Errorf("logon frontend reply: %w", err)
	}
	if _, err := s.submitWithOK(ctx, nil, false, "/nSE38"); err != nil {
		return createReportResult{}, fmt.Errorf("opening SE38: %w", err)
	}
	if _, err := s.answerSecondControlResearch(ctx); err != nil {
		return createReportResult{}, fmt.Errorf("SE38 frontend reply: %w", err)
	}
	if _, err := s.submitWithOK(ctx, map[string]string{"RS38M-PROGRAMM": name}, false, "=CREA"); err != nil {
		return createReportResult{}, fmt.Errorf("selecting new report: %w", err)
	}
	if _, err := s.answerCreateControlResearch(ctx); err != nil {
		return createReportResult{}, fmt.Errorf("report-name frontend reply: %w", err)
	}
	attributes, err := s.submitWithOK(ctx, nil, false, "=NEW")
	if err != nil {
		return createReportResult{}, fmt.Errorf("opening Program Attributes: %w", err)
	}
	if attributes.Diagnostic == "E: "+name {
		return createReportResult{}, fmt.Errorf("report %s already exists", name)
	}
	if !screenHasField(attributes, "TRDIR-SUBC") || !screenHasField(attributes, "RS38M-REPTI") {
		return createReportResult{}, errors.New("SE38 did not open the expected new-report attributes")
	}
	if _, err := s.submitWithOK(ctx, map[string]string{"RS38M-REPTI": title, "TRDIR-SUBC": "1"}, false, "=DROPDOWN_ENTER_SC"); err != nil {
		return createReportResult{}, fmt.Errorf("selecting executable program type: %w", err)
	}
	objectDirectory, err := s.submitWithOK(ctx, map[string]string{"RPY_PATTR-APPL": "A"}, false, "=SAVE")
	if err != nil {
		return createReportResult{}, fmt.Errorf("saving Program Attributes: %w", err)
	}
	if !screenHasField(objectDirectory, "KO007-L_OBJ_NAME") {
		return createReportResult{}, errors.New("report attributes did not reach Object Directory Entry")
	}
	if _, err := s.chooseLocalObjectResearch(ctx); err != nil {
		return createReportResult{}, fmt.Errorf("selecting Local Object: %w", err)
	}
	// A4H presents a second-logon dialog for another DEVELOPER connection
	// while this one remains open, so finish the creator session first.
	if err := s.close(); err != nil {
		return createReportResult{Program: name, Title: title, Package: "$TMP"}, fmt.Errorf("closing creation session before readback: %w", err)
	}
	var reader liveSession
	readback, err := reader.readReportSourceDirect(ctx, address, name)
	if err != nil {
		return createReportResult{Program: name, Title: title, Package: "$TMP"}, fmt.Errorf("Local Object was sent but fresh DIAG source readback failed: %w", err)
	}
	if !strings.Contains(strings.ToUpper(readback.Source), "REPORT "+name) {
		return createReportResult{Program: name, Title: title, Package: "$TMP"}, errors.New("fresh DIAG readback lacks the new REPORT statement")
	}
	return createReportResult{Program: name, Title: title, Package: "$TMP", SourceChars: len(readback.Source), Verified: true}, nil
}
