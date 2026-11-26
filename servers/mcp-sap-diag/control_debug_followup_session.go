package main

import (
	"context"
	"errors"

	"github.com/oisee/open-diag-go/pkg/diag"
)

var observedModeOneFollowupVerbs = []string{
	"CreateObject", "formats", "Force", "AssignProperty2",
	"FreeObject", "FreeObject", "SaveDataToUrl",
}

func matchesObservedModeOneFollowupRequest(request controlRequest) bool {
	if len(request.verbs) != len(observedModeOneFollowupVerbs) ||
		len(request.resultDescriptor) != 20*controlDescriptorRecordBytes ||
		len(request.valuePool) != 21*controlValueRecordBytes {
		return false
	}
	for i, want := range observedModeOneFollowupVerbs {
		if request.verbs[i].Name != want {
			return false
		}
	}
	return true
}

// answerObservedModeOneFollowupResearch applies the shared logical callback
// result builder to the next native-validated A4H debugger call. It does not
// interpret or replay the data-provider object carried by the request.
func (s *liveSession) answerObservedModeOneFollowupResearch(ctx context.Context) (screen, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.answerObservedModeOneFollowupLocked(ctx)
}

func (s *liveSession) answerObservedModeOneFollowupLocked(ctx context.Context) (screen, error) {
	if s.conn == nil || !s.state.screen.ControlPending || s.controlHandles == nil {
		return screen{}, errors.New("no Control Framework follow-up request is pending")
	}
	item, ok := s.state.latest(diag.ItemAPPL, 0x08, 0x00)
	if !ok {
		return screen{}, errors.New("pending frame has no RFC_TR.00 request")
	}
	request, err := decodeControlRequest(item.Value)
	if err != nil {
		return screen{}, err
	}
	if !matchesObservedModeOneFollowupRequest(request) {
		return screen{}, errors.New("callback differs from the observed seven-verb A4H layout")
	}
	paramsPlain, valuesPlain, nextHandles, slots, err := buildCallbackLogicalResults(request, s.controlHandles)
	if err != nil {
		return screen{}, err
	}
	if slots != 4 {
		return screen{}, errors.New("callback has an unexpected result slot count")
	}
	return s.sendModeOneCallbackReplyLocked(ctx, request, []byte(observedGuiMetricsOnlyXML),
		paramsPlain, valuesPlain, nextHandles)
}
