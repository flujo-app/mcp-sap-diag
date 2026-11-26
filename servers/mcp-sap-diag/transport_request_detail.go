package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

type requestIDArgs struct {
	ID string `json:"id" jsonschema:"Transport request ID shown in the current lookup popup"`
}

// confirmRequestLookupResearch presses the observed modal green-check
// function only when the read-only SE09 individual-lookup popup contains the
// requested ID. It uses the modal's live DIAG session token and dynpro.
func (s *liveSession) confirmRequestLookupResearch(ctx context.Context, args requestIDArgs) (screen, error) {
	id := strings.ToUpper(strings.TrimSpace(args.ID))
	if !transportIDPattern.MatchString(id) {
		return screen{}, fmt.Errorf("invalid transport request ID %q", id)
	}
	s.mu.Lock()
	found := false
	for _, field := range s.state.screen.Fields {
		if field.Name == "GV_1200_TRKORR" && field.Text == id && !field.Protected {
			found = true
			break
		}
	}
	s.mu.Unlock()
	if !found {
		return screen{}, errors.New("individual-request lookup popup does not contain that ID")
	}
	return s.submitWithAction(ctx, nil, false, "", -5)
}
