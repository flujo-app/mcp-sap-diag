package main

import (
	"bytes"
	"fmt"
	"testing"
)

func TestControlPlanDoesNotConsumeLiveHandleState(t *testing.T) {
	valuePool := bytes.Repeat([]byte{' '}, 2*controlValueRecordBytes)
	copy(valuePool[:32], "_RESULT")
	copy(valuePool[controlValueRecordBytes:controlValueRecordBytes+32], "_RESULT")
	request := controlRequest{
		verbs: []controlVerb{
			{ObjectID: "O1", Name: "CreateObject", Flag: 'C'},
			{ObjectID: "O1", Name: "CreateObject", Flag: 'C'},
			{ObjectID: "O1", Name: "FreeObject", Flag: 'C'},
		},
		resultDescriptor: []byte(fmt.Sprintf("%-44s%-44s%-44s",
			"1 12 _RESULT 1", "2 12 _RESULT 2", "3 12 #1 1")),
		valuePool: valuePool,
	}
	current := newControlHandleState()
	plan, err := controlPlanFromRequest(request, current)
	if err != nil {
		t.Fatal(err)
	}
	if plan.ResultDescriptors != 2 || plan.HandleResults != 2 ||
		plan.ResultTypeCounts["9"] != 2 || current.next != 1 || len(current.released) != 0 {
		t.Fatalf("probe changed handle state or lost result types: %+v, state=%+v", plan, current)
	}
}
