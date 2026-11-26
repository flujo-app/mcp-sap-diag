package main

import (
	"errors"
	"fmt"
	"strings"
)

// buildFourthA4HResults executes the observed editor setup calls against the
// continuing frontend handle registry and GUI 7.40 Signature theme profile.
func buildFourthA4HResults(request controlRequest, handles *controlHandleState) ([]byte, []byte, []byte, error) {
	if handles == nil {
		return nil, nil, nil, errors.New("fourth A4H reply needs a frontend handle registry")
	}
	types, err := inferControlResultTypes(request.resultDescriptor, request.verbs)
	if err != nil {
		return nil, nil, nil, err
	}
	params, err := buildControlReplyDescriptor(request.resultDescriptor, types)
	if err != nil {
		return nil, nil, nil, err
	}
	handleResults, err := handles.executeControlHandles(request)
	if err != nil {
		return nil, nil, nil, err
	}
	scalars, err := buildFourthA4HScalarResults(request, types)
	if err != nil {
		return nil, nil, nil, err
	}
	resultRecords := map[int][]byte{}
	for off := 0; off < len(request.valuePool); off += controlValueRecordBytes {
		index := off / controlValueRecordBytes
		record := request.valuePool[off : off+controlValueRecordBytes]
		if !strings.HasPrefix(strings.TrimSpace(string(record[:32])), "_RESULT") {
			continue
		}
		if id, ok := handleResults[index]; ok {
			resultRecords[index], err = buildControlHandleResultRecord(record, id)
			if err != nil {
				return nil, nil, nil, err
			}
		} else if scalar, ok := scalars[index]; ok {
			resultRecords[index] = scalar
		} else {
			return nil, nil, nil, fmt.Errorf("fourth A4H result at VARS slot %d is unmodeled", index+1)
		}
	}
	values, err := buildControlReplyValuePool(request.valuePool, resultRecords)
	if err != nil {
		return nil, nil, nil, err
	}
	xml, err := buildFourthA4HExportXML(request)
	if err != nil {
		return nil, nil, nil, err
	}
	return params, values, xml, nil
}
