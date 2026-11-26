package main

import (
	"bytes"
	"testing"
)

func TestClassicListBackCompactProfileAfterEarlierCallbacks(t *testing.T) {
	request := controlRequest{
		resultDescriptor: bytes.Repeat([]byte{' '}, 3*controlDescriptorRecordBytes),
		valuePool:        bytes.Repeat([]byte{' '}, 4*controlValueRecordBytes),
	}
	for i, row := range []string{"1   12 #1 2", "1   3 #2 3", "1   12 _RESULT 4"} {
		copy(request.resultDescriptor[i*controlDescriptorRecordBytes:], row)
	}
	copy(request.valuePool[32:], "000000000O1")
	copy(request.valuePool[controlValueRecordBytes+32:], "000000000 {83658045-6571-3232-7082-797884697868}")
	copy(request.valuePool[2*controlValueRecordBytes+32:], "000000000 1033")
	copy(request.valuePool[3*controlValueRecordBytes:], "_RESULT")
	session := &liveSession{
		controlReplayCount: 7,
		controlHandles:     newControlHandleState(),
		pendingOrigin:      pendingActionOrigin{Kind: "pai", ClassicListBack: true},
	}
	if _, _, err := buildCreateA4HResults(request, session.controlHandles.clone()); err != nil {
		t.Fatal(err)
	}
	if got := session.observedFrontendReplyProfileLocked(request, nil); got != "a4h_classic_list_back_object" {
		t.Fatalf("later compact callback profile = %q", got)
	}
	session.pendingOrigin = pendingActionOrigin{}
	if got := session.observedFrontendReplyProfileLocked(request, nil); got != "" {
		t.Fatalf("unattributed compact callback advertised %q", got)
	}
}

func TestStatusHelpObjectNeedsObservedOriginAndFullReplyShape(t *testing.T) {
	request := controlRequest{
		resultDescriptor: bytes.Repeat([]byte{' '}, 3*controlDescriptorRecordBytes),
		valuePool:        bytes.Repeat([]byte{' '}, 4*controlValueRecordBytes),
	}
	for i, row := range []string{"1   12 #1 2", "1   3 #2 3", "1   12 _RESULT 4"} {
		copy(request.resultDescriptor[i*controlDescriptorRecordBytes:], row)
	}
	copy(request.valuePool[32:], "000000000O1")
	copy(request.valuePool[controlValueRecordBytes+32:], "000000000 {83658045-6571-3232-7082-797884697868}")
	copy(request.valuePool[2*controlValueRecordBytes+32:], "000000000 1033")
	copy(request.valuePool[3*controlValueRecordBytes:], "_RESULT")
	request.verbs = []controlVerb{{Name: "CreateObject"}}
	session := &liveSession{controlReplayCount: 2, controlHandles: newControlHandleState(),
		pendingOrigin: pendingActionOrigin{Kind: "pai", Function: 1}}
	if _, _, err := buildCreateA4HResults(request, session.controlHandles.clone()); err != nil {
		t.Fatal(err)
	}
	if got := session.observedFrontendReplyProfileLocked(request, nil); got != "a4h_status_help_object" {
		t.Fatalf("observed Help callback profile = %q", got)
	}
	session.pendingOrigin.Function = 2
	if got := session.observedFrontendReplyProfileLocked(request, nil); got != "" {
		t.Fatalf("unrelated function advertised Help reply profile %q", got)
	}
}
