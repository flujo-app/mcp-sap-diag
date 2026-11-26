package main

import (
	"fmt"
	"strconv"
	"strings"
)

// buildSaveDataToURLResults derives the frontend string result from the
// corresponding #3 input in each SaveDataToUrl verb. Both native A4H ALV
// replies returned that exact SAPR3 URL. Repeated writes to a VARS result
// slot retain the last verb's value, as elsewhere in the Control Framework.
func buildSaveDataToURLResults(request controlRequest, resultTypes map[int]int) (map[int][]byte, error) {
	if len(request.resultDescriptor) == 0 || len(request.resultDescriptor)%controlDescriptorRecordBytes != 0 ||
		len(request.valuePool) == 0 || len(request.valuePool)%controlValueRecordBytes != 0 {
		return nil, fmt.Errorf("SaveDataToUrl needs complete PARAMS and VARS tables")
	}
	type operation struct {
		inputSlot  int
		resultSlot int
		hasInput   bool
		hasResult  bool
	}
	operations := make(map[int]*operation)
	valueCount := len(request.valuePool) / controlValueRecordBytes
	for offset := 0; offset < len(request.resultDescriptor); offset += controlDescriptorRecordBytes {
		fields := strings.Fields(string(request.resultDescriptor[offset : offset+controlDescriptorRecordBytes]))
		if len(fields) < 4 {
			continue
		}
		group, groupErr := strconv.Atoi(fields[0])
		valueSlot, slotErr := strconv.Atoi(fields[3])
		if groupErr != nil || slotErr != nil || group < 1 || group > len(request.verbs) ||
			valueSlot < 1 || valueSlot > valueCount {
			return nil, fmt.Errorf("SaveDataToUrl descriptor %d has an invalid group or VARS slot", offset/controlDescriptorRecordBytes)
		}
		if request.verbs[group-1].Name != "SaveDataToUrl" {
			continue
		}
		entry := operations[group]
		if entry == nil {
			entry = &operation{}
			operations[group] = entry
		}
		switch {
		case fields[2] == "#3":
			if entry.hasInput {
				return nil, fmt.Errorf("SaveDataToUrl group %d has duplicate #3 inputs", group)
			}
			entry.inputSlot, entry.hasInput = valueSlot-1, true
		case strings.HasPrefix(fields[2], "_RESULT"):
			if entry.hasResult || resultTypes[offset/controlDescriptorRecordBytes] != 8 {
				return nil, fmt.Errorf("SaveDataToUrl group %d has an unsupported result descriptor", group)
			}
			entry.resultSlot, entry.hasResult = valueSlot-1, true
		}
	}
	results := map[int][]byte{}
	for group := 1; group <= len(request.verbs); group++ {
		entry := operations[group]
		if entry == nil || !entry.hasResult {
			continue
		}
		if !entry.hasInput {
			return nil, fmt.Errorf("SaveDataToUrl group %d lacks its #3 URL input", group)
		}
		input := request.valuePool[entry.inputSlot*controlValueRecordBytes : (entry.inputSlot+1)*controlValueRecordBytes]
		matches := callbackSAPR3Reference.FindAll(input[32:], -1)
		if len(matches) != 1 {
			return nil, fmt.Errorf("SaveDataToUrl group %d has %d SAPR3 URLs, expected one", group, len(matches))
		}
		output := request.valuePool[entry.resultSlot*controlValueRecordBytes : (entry.resultSlot+1)*controlValueRecordBytes]
		// Native ALV replies retained the _RESULT VARS marker for this
		// type-8 verb, unlike other observed type-8 frontend strings.
		record, err := buildControlScalarResultRecord(output, string(matches[0]))
		if err != nil {
			return nil, fmt.Errorf("SaveDataToUrl group %d: %w", group, err)
		}
		results[entry.resultSlot] = record
	}
	return results, nil
}
