package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

type createWorkbenchRequestArgs struct {
	Description string `json:"description" jsonschema:"Unique short ASCII description for a new Workbench request"`
}

type createWorkbenchRequestResult struct {
	ID                  string `json:"id"`
	Description         string `json:"description"`
	Owner               string `json:"owner"`
	Created             bool   `json:"created"`
	Verified            bool   `json:"verified"`
	ListPartial         bool   `json:"list_partial"`
	SaveResponseMissing bool   `json:"save_response_missing"`
}

func transportDescriptionOnScreen(s screen, description string) bool {
	for _, field := range s.Fields {
		if field.Name == "KO013-AS4TEXT" && field.Text == description && !field.Protected {
			return true
		}
	}
	return false
}

// createWorkbenchRequestResearch follows the observed A4H SE09 Workbench
// dialog. Save may commit without a final dynpro response, so a fresh SE09
// list read verifies the new ID. It sends Save once and never retries it.
func createWorkbenchRequestResearch(ctx context.Context, address string, args createWorkbenchRequestArgs) (createWorkbenchRequestResult, error) {
	description := strings.TrimSpace(args.Description)
	if len(description) < 8 || len(description) > 60 {
		return createWorkbenchRequestResult{}, errors.New("request description must contain 8 to 60 ASCII characters")
	}
	for _, b := range []byte(description) {
		if b < 0x20 || b > 0x7e {
			return createWorkbenchRequestResult{}, errors.New("request description must contain printable ASCII only")
		}
	}
	var before liveSession
	baseline, err := before.listTransportRequestsResearch(ctx, address)
	if err != nil {
		return createWorkbenchRequestResult{}, fmt.Errorf("preflight SE09 list: %w", err)
	}
	for _, request := range baseline.Requests {
		if request.Description == description {
			return createWorkbenchRequestResult{}, fmt.Errorf("request description already exists as %s; no new request created", request.ID)
		}
	}
	var session liveSession
	if _, err := session.openTransportOrganizer(ctx, address); err != nil {
		session.close()
		return createWorkbenchRequestResult{}, err
	}
	defer session.close()
	if _, err := session.selectMenuItemResearch(ctx, menuItemArgs{Menu: "Request/Task", Item: "Create..."}); err != nil {
		return createWorkbenchRequestResult{}, fmt.Errorf("opening SE09 Create: %w", err)
	}
	if _, err := session.selectRadioResearch(ctx, radioArgs{Name: "KO042-REQ_CONS_K"}); err != nil {
		return createWorkbenchRequestResult{}, fmt.Errorf("selecting Workbench Request: %w", err)
	}
	details, err := session.answerCompactObjectResearch(ctx)
	if err != nil {
		return createWorkbenchRequestResult{}, fmt.Errorf("Workbench details frontend reply: %w", err)
	}
	if !screenHasField(details, "KO013-AS4TEXT") || !screenHasField(details, "KO013-TRKORR") ||
		!screenHasField(details, "KO013-TRFUNCTN_L") {
		return createWorkbenchRequestResult{}, errors.New("SE09 did not open the expected Workbench Request details")
	}
	workbench := false
	for _, field := range details.Fields {
		if field.Name == "KO013-TRFUNCTN_L" && field.Text == "Workbench Request" {
			workbench = true
		}
	}
	if !workbench {
		return createWorkbenchRequestResult{}, errors.New("SE09 request type is not Workbench Request")
	}
	details, err = session.submit(ctx, map[string]string{"KO013-AS4TEXT": description}, false)
	if err != nil {
		return createWorkbenchRequestResult{}, fmt.Errorf("entering request description: %w", err)
	}
	if !transportDescriptionOnScreen(details, description) {
		return createWorkbenchRequestResult{}, errors.New("SE09 did not retain the requested description")
	}
	_, saveErr := session.submitWithOK(ctx, nil, false, "=SAVE")
	session.close()
	var verifier liveSession
	after, verifyErr := verifier.listTransportRequestsResearch(ctx, address)
	if verifyErr != nil {
		if saveErr != nil {
			return createWorkbenchRequestResult{}, fmt.Errorf("Save outcome uncertain (%v); fresh SE09 verification failed: %w", saveErr, verifyErr)
		}
		return createWorkbenchRequestResult{}, fmt.Errorf("fresh SE09 verification failed; Save outcome uncertain: %w", verifyErr)
	}
	var found *transportRequest
	for i := range after.Requests {
		if after.Requests[i].Description != description {
			continue
		}
		if found != nil {
			return createWorkbenchRequestResult{}, errors.New("multiple requests have the same description; Save outcome is ambiguous")
		}
		found = &after.Requests[i]
	}
	if found == nil {
		if saveErr != nil {
			return createWorkbenchRequestResult{}, fmt.Errorf("Save outcome uncertain: %w; request absent from preliminary SE09 list; inspect before retrying", saveErr)
		}
		return createWorkbenchRequestResult{}, errors.New("Save outcome uncertain: request absent from preliminary SE09 list; inspect before retrying")
	}
	return createWorkbenchRequestResult{ID: found.ID, Description: description, Owner: found.Owner,
		Created: true, Verified: true, ListPartial: after.Partial, SaveResponseMissing: saveErr != nil}, nil
}
