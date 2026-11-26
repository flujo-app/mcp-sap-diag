package main

import (
	"fmt"
	"strings"
	"testing"
)

func TestCallbackOperationsPagePreservesWireOrderAndSlots(t *testing.T) {
	request := controlRequest{
		verbs: []controlVerb{
			{ObjectID: "O1", Name: "CreateControl", Flag: 'C'},
			{ObjectID: "O2", Name: "SetGrid", Flag: 'S'},
			{ObjectID: "O3", Name: "GetGuiFeatures", Flag: 'G'},
		},
		resultDescriptor: []byte(fmt.Sprintf("%-44s%-44s%-44s%-44s",
			"1 12 #1 2", "1 12 _RESULT 3", "2 12 _RESULT 4", "3 12 _RESULT 5")),
		valuePool: make([]byte, 5*controlValueRecordBytes),
	}
	page, err := callbackOperationsFromRequest(request, 1, 2)
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 3 || page.Start != 1 || page.HasMore || len(page.Operations) != 2 ||
		page.Operations[0].Verb != "SetGrid" || page.Operations[0].Flag != "S" ||
		len(page.Operations[0].Parameters) != 1 || page.Operations[0].Parameters[0].Slot != 4 ||
		page.Operations[1].Parameters[0].Name != "_RESULT" {
		t.Fatalf("callback page lost wire order or parameter references: %+v", page)
	}
	if _, err := callbackOperationsFromRequest(request, 0, 51); err == nil {
		t.Fatal("unbounded callback page was accepted")
	}
	request.resultDescriptor = []byte(fmt.Sprintf("%-44s", "1 12 #1 9"))
	if _, err := callbackOperationsFromRequest(request, 0, 1); err == nil || !strings.Contains(err.Error(), "invalid") {
		t.Fatalf("out-of-range callback slot was accepted: %v", err)
	}
}
