package main

import (
	"errors"
	"fmt"
	"strings"
)

// isSixthA4HReportDocumentCall recognizes the editor document layouts
// observed after SE38 Display and Change. The Change request has distinct
// line-protection verbs and two additional VARS records; the handle policy
// is shared.
func isSixthA4HReportDocumentCall(request controlRequest) bool {
	if len(request.verbs) == 128 &&
		len(request.resultDescriptor) == 251*controlDescriptorRecordBytes &&
		len(request.valuePool) == 367*controlValueRecordBytes {
		return true
	}
	if len(request.verbs) != 129 ||
		len(request.resultDescriptor) != 252*controlDescriptorRecordBytes ||
		len(request.valuePool) != 369*controlValueRecordBytes {
		return false
	}
	addEmpty, protect, unprotect := 0, 0, 0
	for _, verb := range request.verbs {
		switch verb.Name {
		case "AddEmptyDoc":
			addEmpty++
		case "SetProtectedLines":
			protect++
		case "UnprotectLines":
			unprotect++
		}
	}
	return addEmpty == 1 && protect == 1 && unprotect == 1
}

// buildSixthA4HResults answers the observed editor document setup calls. All
// result slots in the Display call are O-handle outputs; the reported line
// count is handled separately by buildSixthA4HExportXML.
func buildSixthA4HResults(request controlRequest, handles *controlHandleState) ([]byte, []byte, error) {
	if handles == nil || !isSixthA4HReportDocumentCall(request) {
		return nil, nil, errors.New("sixth A4H result policy requires the observed editor document call")
	}
	types, err := inferControlResultTypes(request.resultDescriptor, request.verbs)
	if err != nil {
		return nil, nil, err
	}
	for index, typeID := range types {
		if typeID != 9 {
			return nil, nil, fmt.Errorf("sixth A4H result descriptor %d has an unmodeled scalar type %d", index, typeID)
		}
	}
	params, err := buildControlReplyDescriptor(request.resultDescriptor, types)
	if err != nil {
		return nil, nil, err
	}
	handleResults, err := handles.executeControlHandles(request)
	if err != nil {
		return nil, nil, err
	}
	resultRecords := map[int][]byte{}
	for off := 0; off < len(request.valuePool); off += controlValueRecordBytes {
		index := off / controlValueRecordBytes
		record := request.valuePool[off : off+controlValueRecordBytes]
		if !strings.HasPrefix(strings.TrimSpace(string(record[:32])), "_RESULT") {
			continue
		}
		id, ok := handleResults[index]
		if !ok {
			return nil, nil, fmt.Errorf("sixth A4H handle result at VARS slot %d is unmodeled", index+1)
		}
		resultRecords[index], err = buildControlHandleResultRecord(record, id)
		if err != nil {
			return nil, nil, err
		}
	}
	values, err := buildControlReplyValuePool(request.valuePool, resultRecords)
	return params, values, err
}
