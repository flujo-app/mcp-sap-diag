package main

import (
	"context"
	"errors"
	"os"
)

// readReportSourceDirect runs the currently modeled A4H GUI 7.40 SE38 display
// sequence as one MCP operation. It uses a fresh DIAG session and closes it
// after the final editor reply. Every Control Framework answer is generated
// from the live request and the explicit frontend profile.
func (s *liveSession) readReportSourceDirect(ctx context.Context, address, program string) (reportSource, error) {
	name, err := normalizeReportName(program)
	if err != nil {
		return reportSource{}, err
	}
	user, password := os.Getenv("SAP_DIAG_USER"), os.Getenv("SAP_DIAG_PASSWORD")
	if user == "" || password == "" {
		return reportSource{}, errors.New("set SAP_DIAG_USER and SAP_DIAG_PASSWORD in the MCP server environment")
	}
	if _, err := s.open(ctx, address); err != nil {
		return reportSource{}, err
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
		return reportSource{}, err
	}
	if _, err := s.rebuildFirstControlResearch(ctx); err != nil {
		return reportSource{}, err
	}
	if _, err := s.submitWithOK(ctx, nil, false, "/nSE38"); err != nil {
		return reportSource{}, err
	}
	if _, err := s.answerSecondControlResearch(ctx); err != nil {
		return reportSource{}, err
	}
	if _, err := s.submitWithOK(ctx, map[string]string{"RS38M-PROGRAMM": name}, false, "=SHOP"); err != nil {
		return reportSource{}, err
	}
	if _, err := s.answerThirdControlResearch(ctx); err != nil {
		return reportSource{}, err
	}
	if _, err := s.answerFourthControlResearch(ctx); err != nil {
		return reportSource{}, err
	}
	if _, err := s.answerNoTableControlResearch(ctx); err != nil {
		return reportSource{}, err
	}
	source, err := s.readReportSource(name)
	if err != nil {
		return reportSource{}, err
	}
	if _, err := s.answerSixthControlResearch(ctx, name); err != nil {
		return reportSource{}, err
	}
	return source, nil
}
