package main

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"strings"
	"testing"
)

func TestCallbackParameterKeepsWireBindingAndUnknownBytes(t *testing.T) {
	first := bytes.Repeat([]byte{' '}, controlValueRecordBytes)
	copy(first[:32], "#1")
	copy(first[32:], "some text")
	second := bytes.Repeat([]byte{' '}, controlValueRecordBytes)
	copy(second[:32], "_RESULT")
	copy(second[32:], []byte{0x00, 0xff, 0x20, 0x41})
	request := controlRequest{
		verbs: []controlVerb{{ObjectID: "O1", Name: "SetDataFromUrl", Flag: 'C'},
			{ObjectID: "O2", Name: "GetTable", Flag: 'C'}},
		resultDescriptor: []byte(fmt.Sprintf("%-44s%-44s", "1 12 #1 1", "2 12 _RESULT_QUEUEONLY 2")),
		valuePool:        append(first, second...),
	}
	printable, err := callbackParameterFromRequest(request, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if printable.Verb != "SetDataFromUrl" || printable.Name != "#1" ||
		printable.TypeCode != "12" || printable.DescriptorIndex != 0 ||
		printable.ValueSlot != 1 || printable.ValueText != "some text" ||
		printable.TextEncoding != "printable ASCII" ||
		printable.ValueRecordHex != hex.EncodeToString(first) {
		t.Fatalf("printable record lost its wire association: %+v", printable)
	}
	unknown, err := callbackParameterFromRequest(request, 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	if unknown.Name != "_RESULT_QUEUEONLY" || unknown.ValueText != "" ||
		unknown.ValueRecordHex != hex.EncodeToString(second) {
		t.Fatalf("unknown bytes were interpreted or lost: %+v", unknown)
	}
	if _, err := callbackParameterFromRequest(request, 1, 1); err == nil {
		t.Fatal("nonexistent parameter was read")
	}
	request.valuePool = first
	if _, err := callbackParameterFromRequest(request, 1, 0); err == nil ||
		!strings.Contains(err.Error(), "invalid verb or value slot") {
		t.Fatalf("missing value record was accepted: %v", err)
	}
}
