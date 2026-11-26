package main

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/oisee/open-diag-go/pkg/diag"
)

// These are server-to-frontend operations from the current RFC_TR.00 call.
// Parameter names and one-based value slots are structural metadata; the
// corresponding VARS record is read separately through the bounded parameter tool.
type callbackParameter struct {
	Name            string `json:"name"`
	TypeCode        string `json:"wire_type_code"`
	DescriptorIndex int    `json:"descriptor_index"`
	Slot            int    `json:"value_slot"`
}

type callbackOperation struct {
	Index      int                 `json:"index"`
	ObjectID   string              `json:"object_id"`
	Verb       string              `json:"verb"`
	Flag       string              `json:"flag"`
	Parameters []callbackParameter `json:"parameters"`
}

type callbackOperationsArgs struct {
	ExpectedRevision string `json:"expected_revision" jsonschema:"Revision returned by diag_list_controls"`
	Start            int    `json:"start" jsonschema:"Zero-based first operation"`
	Limit            int    `json:"limit" jsonschema:"Number of operations, 1 through 50"`
}

type callbackOperationsPage struct {
	Start       int                 `json:"start"`
	Total       int                 `json:"total"`
	Operations  []callbackOperation `json:"operations"`
	HasMore     bool                `json:"has_more"`
	Description string              `json:"description"`
}

func callbackOperationsFromRequest(request controlRequest, start, limit int) (callbackOperationsPage, error) {
	if start < 0 || limit < 1 || limit > 50 {
		return callbackOperationsPage{}, errors.New("start must be nonnegative and limit must be 1 through 50")
	}
	if len(request.verbs) == 0 {
		return callbackOperationsPage{}, errors.New("pending callback has no decoded verb table")
	}
	if len(request.resultDescriptor)%controlDescriptorRecordBytes != 0 {
		return callbackOperationsPage{}, errors.New("pending callback has no complete PARAMS descriptor table")
	}
	if start > len(request.verbs) {
		return callbackOperationsPage{}, fmt.Errorf("start %d exceeds %d operations", start, len(request.verbs))
	}
	end := start + limit
	if end > len(request.verbs) {
		end = len(request.verbs)
	}
	page := callbackOperationsPage{Start: start, Total: len(request.verbs),
		Operations: make([]callbackOperation, end-start), HasMore: end < len(request.verbs),
		Description: "Observed server-to-frontend verbs and PARAMS slot references; no widget semantics or frontend execution is inferred"}
	for i := start; i < end; i++ {
		verb := request.verbs[i]
		page.Operations[i-start] = callbackOperation{Index: i, ObjectID: verb.ObjectID,
			Verb: verb.Name, Flag: string(verb.Flag), Parameters: []callbackParameter{}}
	}
	for off := 0; off < len(request.resultDescriptor); off += controlDescriptorRecordBytes {
		fields := strings.Fields(string(request.resultDescriptor[off : off+controlDescriptorRecordBytes]))
		if len(fields) < 4 {
			continue // blank or undocumented descriptor; preserve it in the wire region
		}
		group, groupErr := strconv.Atoi(fields[0])
		slot, slotErr := strconv.Atoi(fields[3])
		if groupErr != nil || slotErr != nil || group < 1 || group > len(request.verbs) || slot < 1 ||
			(len(request.valuePool) > 0 && slot > len(request.valuePool)/controlValueRecordBytes) {
			return callbackOperationsPage{}, fmt.Errorf("PARAMS record %d has an invalid verb or value slot", off/controlDescriptorRecordBytes)
		}
		if group-1 < start || group-1 >= end {
			continue
		}
		page.Operations[group-1-start].Parameters = append(page.Operations[group-1-start].Parameters,
			callbackParameter{Name: fields[2], TypeCode: fields[1],
				DescriptorIndex: off / controlDescriptorRecordBytes, Slot: slot})
	}
	return page, nil
}

func readCallbackOperationsFromState(state dialogState, args callbackOperationsArgs) (callbackOperationsPage, error) {
	request, err := pendingControlRequestFromState(state, args.ExpectedRevision)
	if err != nil {
		return callbackOperationsPage{}, err
	}
	return callbackOperationsFromRequest(request, args.Start, args.Limit)
}

func pendingControlRequestFromState(state dialogState, expectedRevision string) (controlRequest, error) {
	if expectedRevision == "" || expectedRevision != revisionForItems(
		state.screenItems, state.bulkItems, state.recentItems, state.screen.ControlPending) {
		return controlRequest{}, errors.New("screen revision changed; call diag_list_controls again")
	}
	if !state.screen.ControlPending {
		return controlRequest{}, errors.New("no Control Framework callback is pending")
	}
	for _, item := range state.recentItems {
		if (item.Type != diag.ItemAPPL && item.Type != diag.ItemAPPL4) || item.ID != 0x08 || item.SID != 0x00 {
			continue
		}
		request, err := decodeControlRequest(item.Value)
		if err != nil {
			return controlRequest{}, err
		}
		return request, nil
	}
	return controlRequest{}, errors.New("pending frame has no RFC_TR.00 item")
}

func (s *liveSession) readCallbackOperations(args callbackOperationsArgs) (callbackOperationsPage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conn == nil {
		return callbackOperationsPage{}, errors.New("no DIAG session is open")
	}
	return readCallbackOperationsFromState(s.state, args)
}
