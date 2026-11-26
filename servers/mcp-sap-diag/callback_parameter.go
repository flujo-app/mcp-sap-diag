package main

import (
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

// This is an exact, bounded view of one PARAMS descriptor and its referenced
// VARS record. The wire type is reported as a code, not interpreted as a GUI
// value or an executable frontend operation.
type callbackParameterArgs struct {
	ExpectedRevision string `json:"expected_revision" jsonschema:"Revision returned by diag_list_controls"`
	Operation        int    `json:"operation" jsonschema:"Zero-based operation index from diag_read_callback_operations"`
	Parameter        int    `json:"parameter" jsonschema:"Zero-based parameter index within the operation"`
}

type callbackParameterRecord struct {
	Operation       int    `json:"operation"`
	Verb            string `json:"verb"`
	Parameter       int    `json:"parameter"`
	Name            string `json:"name"`
	TypeCode        string `json:"wire_type_code"`
	DescriptorIndex int    `json:"descriptor_index"`
	DescriptorHex   string `json:"descriptor_hex"`
	ValueSlot       int    `json:"value_slot"`
	ValueMarker     string `json:"value_marker,omitempty"`
	ValueRecordHex  string `json:"value_record_hex"`
	ValueText       string `json:"value_text,omitempty"`
	TextEncoding    string `json:"text_encoding,omitempty"`
	Interpretation  string `json:"interpretation"`
}

func printableValueText(payload []byte) (string, bool) {
	payload = []byte(strings.TrimRight(string(payload), " \x00"))
	if len(payload) == 0 {
		return "", true
	}
	for _, b := range payload {
		if b < 0x20 || b > 0x7e {
			return "", false
		}
	}
	return string(payload), true
}

func callbackParameterFromRequest(request controlRequest, operation, parameter int) (callbackParameterRecord, error) {
	if operation < 0 || operation >= len(request.verbs) || parameter < 0 {
		return callbackParameterRecord{}, errors.New("operation or parameter index is outside the pending callback")
	}
	page, err := callbackOperationsFromRequest(request, operation, 1)
	if err != nil {
		return callbackParameterRecord{}, err
	}
	if len(page.Operations) != 1 || parameter >= len(page.Operations[0].Parameters) {
		return callbackParameterRecord{}, errors.New("operation has no parameter at that index")
	}
	selected := page.Operations[0].Parameters[parameter]
	if len(request.valuePool)%controlValueRecordBytes != 0 || selected.Slot > len(request.valuePool)/controlValueRecordBytes {
		return callbackParameterRecord{}, errors.New("parameter references an unavailable VARS record")
	}
	descriptorOffset := selected.DescriptorIndex * controlDescriptorRecordBytes
	valueOffset := (selected.Slot - 1) * controlValueRecordBytes
	descriptor := request.resultDescriptor[descriptorOffset : descriptorOffset+controlDescriptorRecordBytes]
	value := request.valuePool[valueOffset : valueOffset+controlValueRecordBytes]
	answer := callbackParameterRecord{
		Operation: operation, Verb: page.Operations[0].Verb, Parameter: parameter,
		Name: selected.Name, TypeCode: selected.TypeCode,
		DescriptorIndex: selected.DescriptorIndex, DescriptorHex: hex.EncodeToString(descriptor),
		ValueSlot: selected.Slot, ValueRecordHex: hex.EncodeToString(value),
		Interpretation: "Observed PARAMS/VARS bytes only; frontend value and widget semantics are not inferred",
	}
	if marker, ok := printableValueText(value[:32]); ok {
		answer.ValueMarker = marker
	}
	if text, ok := printableValueText(value[32:]); ok && text != "" {
		answer.ValueText = text
		answer.TextEncoding = "printable ASCII"
	}
	return answer, nil
}

func readCallbackParameterFromState(state dialogState, args callbackParameterArgs) (callbackParameterRecord, error) {
	request, err := pendingControlRequestFromState(state, args.ExpectedRevision)
	if err != nil {
		return callbackParameterRecord{}, err
	}
	return callbackParameterFromRequest(request, args.Operation, args.Parameter)
}

func (s *liveSession) readCallbackParameter(args callbackParameterArgs) (callbackParameterRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conn == nil {
		return callbackParameterRecord{}, fmt.Errorf("no DIAG session is open")
	}
	return readCallbackParameterFromState(s.state, args)
}
