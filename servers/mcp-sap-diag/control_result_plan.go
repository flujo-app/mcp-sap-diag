package main

import (
	"fmt"
	"strconv"
	"strings"
)

// buildSetRowHeightResults models the zero success value returned by the
// native A4H GUI for each observed SetRowHeight result. The requested row
// height is an input; this value is the method result, not a measured height.
func buildSetRowHeightResults(request controlRequest, resultTypes map[int]int) (map[int][]byte, error) {
	if len(request.resultDescriptor)%controlDescriptorRecordBytes != 0 ||
		len(request.valuePool)%controlValueRecordBytes != 0 {
		return nil, fmt.Errorf("SetRowHeight needs complete PARAMS and VARS tables")
	}
	results := map[int][]byte{}
	for offset := 0; offset < len(request.resultDescriptor); offset += controlDescriptorRecordBytes {
		fields := strings.Fields(string(request.resultDescriptor[offset : offset+controlDescriptorRecordBytes]))
		if len(fields) < 4 || !strings.HasPrefix(fields[2], "_RESULT") {
			continue
		}
		group, groupErr := strconv.Atoi(fields[0])
		slot, slotErr := strconv.Atoi(fields[3])
		if groupErr != nil || slotErr != nil || group < 1 || group > len(request.verbs) ||
			slot < 1 || slot*controlValueRecordBytes > len(request.valuePool) {
			return nil, fmt.Errorf("SetRowHeight result descriptor %d has an invalid group or VARS slot", offset/controlDescriptorRecordBytes)
		}
		if request.verbs[group-1].Name != "SetRowHeight" {
			continue
		}
		if resultTypes[offset/controlDescriptorRecordBytes] != 2 {
			return nil, fmt.Errorf("SetRowHeight group %d has an unsupported result type", group)
		}
		record := request.valuePool[(slot-1)*controlValueRecordBytes : slot*controlValueRecordBytes]
		answer, err := buildControlScalarResultRecord(record, "0")
		if err != nil {
			return nil, fmt.Errorf("SetRowHeight group %d: %w", group, err)
		}
		results[slot-1] = answer
	}
	return results, nil
}

// buildCallbackLogicalResults prepares a Control Framework PARAMS/VARS answer
// on a copy of frontend handle state. It covers handle outputs and the
// native-validated SaveDataToUrl string rule. It never executes queued
// frontend objects, produces EXPORT_XML, or sends a DIAG frame.
func buildCallbackLogicalResults(request controlRequest, current *controlHandleState, additional ...map[int][]byte) ([]byte, []byte, *controlHandleState, int, error) {
	if current == nil {
		return nil, nil, nil, 0, fmt.Errorf("frontend handle state is unavailable")
	}
	types, err := inferControlResultTypes(request.resultDescriptor, request.verbs)
	if err != nil {
		return nil, nil, nil, 0, err
	}
	params, err := buildControlReplyDescriptor(request.resultDescriptor, types)
	if err != nil {
		return nil, nil, nil, 0, err
	}
	next := current.clone()
	handles, err := next.executeControlHandles(request)
	if err != nil {
		return nil, nil, nil, 0, err
	}
	urlResults, err := buildSaveDataToURLResults(request, types)
	if err != nil {
		return nil, nil, nil, 0, err
	}
	rowHeightResults, err := buildSetRowHeightResults(request, types)
	if err != nil {
		return nil, nil, nil, 0, err
	}
	guiVersionResults, err := buildGuiVersionStatusResults(request, types)
	if err != nil {
		return nil, nil, nil, 0, err
	}
	results := make(map[int][]byte, len(handles)+len(urlResults)+len(rowHeightResults)+len(guiVersionResults))
	for slot, id := range handles {
		if slot < 0 || (slot+1)*controlValueRecordBytes > len(request.valuePool) {
			return nil, nil, nil, 0, fmt.Errorf("handle result slot %d is outside VARS", slot+1)
		}
		record := request.valuePool[slot*controlValueRecordBytes : (slot+1)*controlValueRecordBytes]
		results[slot], err = buildControlHandleResultRecord(record, id)
		if err != nil {
			return nil, nil, nil, 0, err
		}
	}
	for slot, record := range urlResults {
		if _, exists := results[slot]; exists {
			return nil, nil, nil, 0, fmt.Errorf("SaveDataToUrl result overlaps handle slot %d", slot+1)
		}
		results[slot] = record
	}
	for slot, record := range rowHeightResults {
		if _, exists := results[slot]; exists {
			return nil, nil, nil, 0, fmt.Errorf("SetRowHeight result overlaps another slot %d", slot+1)
		}
		results[slot] = record
	}
	for slot, record := range guiVersionResults {
		if _, exists := results[slot]; exists {
			return nil, nil, nil, 0, fmt.Errorf("GetGuiVersion result overlaps another slot %d", slot+1)
		}
		results[slot] = record
	}
	for _, group := range additional {
		for slot, record := range group {
			if _, exists := results[slot]; exists {
				return nil, nil, nil, 0, fmt.Errorf("additional frontend result overlaps slot %d", slot+1)
			}
			results[slot] = record
		}
	}
	values, err := buildControlReplyValuePool(request.valuePool, results)
	if err != nil {
		return nil, nil, nil, 0, err
	}
	return params, values, next, len(results), nil
}
