package main

import (
	"bytes"
	"testing"
)

func TestObservedEditorNoTableRequiresInlineMarkersAndSequence(t *testing.T) {
	value := bytes.Repeat([]byte{' '}, 22731)
	copy(value[10:], "VERBS")
	copy(value[100:], "VARS")
	request := controlRequest{}
	if !isObservedEditorNoTableRequest(request, value) {
		t.Fatal("later editor no-table variant was rejected")
	}
	session := &liveSession{lastReplyProfile: "a4h_editor_setup", controlReplayCount: 12}
	if got := session.observedFrontendReplyProfileLocked(request, value); got != "a4h_editor_no_table" {
		t.Fatalf("later no-table profile = %q", got)
	}
	session.lastReplyProfile = ""
	if got := session.observedFrontendReplyProfileLocked(request, value); got != "" {
		t.Fatalf("unattributed no-table profile = %q", got)
	}
	copy(value[10:], "XXXXX")
	if isObservedEditorNoTableRequest(request, value) {
		t.Fatal("missing inline VERBS marker was accepted")
	}
}
