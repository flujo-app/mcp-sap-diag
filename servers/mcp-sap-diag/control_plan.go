package main

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

type controlPlanArgs struct {
	ExpectedRevision string `json:"expected_revision" jsonschema:"Revision returned by diag_list_controls"`
}

type controlPlanUnmodeledReference struct {
	Slot      int    `json:"slot"`
	Operation int    `json:"operation"`
	Verb      string `json:"verb"`
	Parameter string `json:"parameter"`
}

type controlPlanProbe struct {
	ResultDescriptors         int                             `json:"result_descriptors"`
	ResultTypeCounts          map[string]int                  `json:"native_a4h_result_type_counts"`
	DistinctType9Slots        int                             `json:"distinct_type_9_value_slots"`
	HandleResults             int                             `json:"predicted_handle_results"`
	PredictedHandleValues     map[string]string               `json:"predicted_handle_values,omitempty"`
	DerivedSaveDataURLResults int                             `json:"derived_save_data_url_results"`
	DerivedRowHeightResults   int                             `json:"derived_row_height_results"`
	DerivedGuiVersionResults  int                             `json:"derived_gui_version_results"`
	DerivedCurrentCellResults int                             `json:"derived_current_cell_results"`
	LogicalResultPoolReady    bool                            `json:"logical_result_pool_ready"`
	LogicalResultSlots        int                             `json:"logical_result_slots"`
	LogicalResultLimitation   string                          `json:"logical_result_limitation,omitempty"`
	UnmodeledResultSlots      []int                           `json:"unmodeled_result_slots,omitempty"`
	UnmodeledReferences       []controlPlanUnmodeledReference `json:"unmodeled_result_references,omitempty"`
	Description               string                          `json:"description"`
}

// This probe copies the frontend handle registry and simulates handle
// allocation only. It does not run frontend operations, send a DIAG reply,
// or claim that an ALV grid can be rendered.
func controlPlanFromRequest(request controlRequest, current *controlHandleState, selectedRow ...int) (controlPlanProbe, error) {
	if current == nil {
		return controlPlanProbe{}, errors.New("frontend handle state is unavailable")
	}
	types, err := inferControlResultTypes(request.resultDescriptor, request.verbs)
	if err != nil {
		return controlPlanProbe{}, err
	}
	clone := current.clone()
	handles, err := clone.executeControlHandles(request)
	if err != nil {
		return controlPlanProbe{}, err
	}
	counts := map[string]int{}
	type9Slots := map[int]bool{}
	for descriptorIndex, typeCode := range types {
		counts[fmt.Sprint(typeCode)]++
		if typeCode != 9 {
			continue
		}
		offset := descriptorIndex * controlDescriptorRecordBytes
		fields := strings.Fields(string(request.resultDescriptor[offset : offset+controlDescriptorRecordBytes]))
		if len(fields) < 4 {
			return controlPlanProbe{}, fmt.Errorf("type-9 descriptor %d lacks a value slot", descriptorIndex)
		}
		slot, err := strconv.Atoi(fields[3])
		if err != nil || slot < 1 || slot > len(request.valuePool)/controlValueRecordBytes {
			return controlPlanProbe{}, fmt.Errorf("type-9 descriptor %d has an invalid value slot", descriptorIndex)
		}
		type9Slots[slot] = true
	}
	if len(type9Slots) != len(handles) {
		return controlPlanProbe{}, fmt.Errorf("distinct type-9 value slots (%d) differ from predicted handles (%d)", len(type9Slots), len(handles))
	}
	predictedHandleValues := make(map[string]string, len(handles))
	for slot, id := range handles {
		predictedHandleValues[strconv.Itoa(slot+1)] = fmt.Sprintf("O%d", id)
	}
	urlResults, err := buildSaveDataToURLResults(request, types)
	if err != nil {
		return controlPlanProbe{}, err
	}
	rowHeightResults, err := buildSetRowHeightResults(request, types)
	if err != nil {
		return controlPlanProbe{}, err
	}
	guiVersionResults, err := buildGuiVersionStatusResults(request, types)
	if err != nil {
		return controlPlanProbe{}, err
	}
	currentCellResults := map[int][]byte{}
	if len(selectedRow) > 0 && selectedRow[0] > 0 {
		currentCellResults, err = buildCurrentCellRowResults(request, types, selectedRow[0])
		if err != nil {
			return controlPlanProbe{}, err
		}
	}
	_, _, _, logicalSlots, logicalErr := buildCallbackLogicalResults(request, current, currentCellResults)
	limitation := ""
	if logicalErr != nil {
		limitation = logicalErr.Error()
	}
	var unmodeled []int
	unmodeledSet := map[int]bool{}
	for offset := 0; offset < len(request.valuePool); offset += controlValueRecordBytes {
		index := offset / controlValueRecordBytes
		if !strings.HasPrefix(strings.TrimSpace(string(request.valuePool[offset:offset+32])), "_RESULT") {
			continue
		}
		if _, known := handles[index]; known {
			continue
		}
		if _, known := urlResults[index]; known {
			continue
		}
		if _, known := rowHeightResults[index]; known {
			continue
		}
		if _, known := guiVersionResults[index]; known {
			continue
		}
		if _, known := currentCellResults[index]; known {
			continue
		}
		unmodeled = append(unmodeled, index+1)
		unmodeledSet[index+1] = true
	}
	var unmodeledRefs []controlPlanUnmodeledReference
	for offset := 0; offset < len(request.resultDescriptor); offset += controlDescriptorRecordBytes {
		fields := strings.Fields(string(request.resultDescriptor[offset : offset+controlDescriptorRecordBytes]))
		if len(fields) < 4 {
			continue
		}
		group, groupErr := strconv.Atoi(fields[0])
		slot, slotErr := strconv.Atoi(fields[3])
		if groupErr != nil || slotErr != nil || group < 1 || group > len(request.verbs) || !unmodeledSet[slot] {
			continue
		}
		unmodeledRefs = append(unmodeledRefs, controlPlanUnmodeledReference{
			Slot: slot, Operation: group - 1, Verb: request.verbs[group-1].Name, Parameter: fields[2],
		})
	}
	return controlPlanProbe{
		ResultDescriptors: len(types), ResultTypeCounts: counts,
		DistinctType9Slots:        len(type9Slots),
		HandleResults:             len(handles),
		PredictedHandleValues:     predictedHandleValues,
		DerivedSaveDataURLResults: len(urlResults),
		DerivedRowHeightResults:   len(rowHeightResults),
		DerivedGuiVersionResults:  len(guiVersionResults),
		DerivedCurrentCellResults: len(currentCellResults),
		LogicalResultPoolReady:    logicalErr == nil,
		LogicalResultSlots:        logicalSlots,
		LogicalResultLimitation:   limitation,
		UnmodeledResultSlots:      unmodeled,
		UnmodeledReferences:       unmodeledRefs,
		Description:               "Read-only A4H logical result probe; queue execution, EXPORT_XML, and reply acceptance are unverified",
	}, nil
}

func (s *liveSession) probeControlPlan(args controlPlanArgs) (controlPlanProbe, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conn == nil {
		return controlPlanProbe{}, errors.New("no DIAG session is open")
	}
	request, err := pendingControlRequestFromState(s.state, args.ExpectedRevision)
	if err != nil {
		return controlPlanProbe{}, err
	}
	if s.gridState != nil && len(s.gridState.grid.rows) > 0 {
		return controlPlanFromRequest(request, s.controlHandles, s.gridState.grid.rows[0].RowNumber)
	}
	return controlPlanFromRequest(request, s.controlHandles)
}
