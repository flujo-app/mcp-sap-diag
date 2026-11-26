package main

import (
	"bytes"
	"testing"
)

func TestEditorRevisitFeaturesMatchDecodedCallAtLaterCount(t *testing.T) {
	request := controlRequest{
		resultDescriptor: bytes.Repeat([]byte{' '}, 4*controlDescriptorRecordBytes),
		valuePool:        bytes.Repeat([]byte{' '}, 5*controlValueRecordBytes),
		verbs: []controlVerb{
			{ObjectID: "1", Name: "CreateObject", Flag: 'C'},
			{ObjectID: "4", Name: "GetGuiFeatures", Flag: 'G'},
		},
	}
	for i, row := range []string{
		"1   12 #1 2", "1   3 #2 3", "1   12 _RESULT 4", "2   12 _RESULT 5",
	} {
		copy(request.resultDescriptor[i*controlDescriptorRecordBytes:], row)
	}
	copy(request.valuePool[32:], "000000000O1")
	copy(request.valuePool[controlValueRecordBytes+32:], "000000000 SAPGUI.InfoCtrl.1")
	copy(request.valuePool[2*controlValueRecordBytes+32:], "000000000 1033")
	copy(request.valuePool[3*controlValueRecordBytes:], "_RESULT")
	copy(request.valuePool[4*controlValueRecordBytes:], "_RESULT")
	handles := newControlHandleState()
	handles.next = 2
	if _, _, err := buildThirdA4HResults(request, handles.clone()); err != nil {
		t.Fatal(err)
	}
	session := &liveSession{
		controlHandles: handles, controlReplayCount: 12,
		pendingOrigin: pendingActionOrigin{Kind: "pai", OKCode: "=SHOP"},
	}
	if got := session.observedFrontendReplyProfileLocked(request, nil); got != "a4h_editor_features" {
		t.Fatalf("later editor features profile = %q", got)
	}
	session.pendingOrigin = pendingActionOrigin{}
	if got := session.observedFrontendReplyProfileLocked(request, nil); got != "" {
		t.Fatalf("unattributed features call advertised %q", got)
	}
}
