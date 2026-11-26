package main

import (
	"bytes"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// observedA4HRegistryResults describes the GUI 7.40 Office association
// profile seen in the protected native A4H trace. This is an explicitly
// emulated frontend profile, not a claim about the host's installed software.
// Unknown lookup keys are rejected; an empty result is only supplied for
// keys whose native answer was observed.
func observedA4HRegistryResults(request controlRequest, resultTypes map[int]int) (map[int][]byte, error) {
	if len(request.verbs) != 5 || request.verbs[0].Name != "SetCurrentCellIDNumeric" ||
		len(request.resultDescriptor)%controlDescriptorRecordBytes != 0 ||
		len(request.valuePool)%controlValueRecordBytes != 0 {
		return nil, errors.New("registry profile requires the observed five-verb callback")
	}
	for _, verb := range request.verbs[1:] {
		if verb.Name != "GetRegValueEx" {
			return nil, errors.New("registry profile callback has an unexpected verb")
		}
	}
	inputKeySlots := map[int]int{}
	resultSlots := map[int]int{}
	for offset := 0; offset < len(request.resultDescriptor); offset += controlDescriptorRecordBytes {
		fields := strings.Fields(string(request.resultDescriptor[offset : offset+controlDescriptorRecordBytes]))
		if len(fields) < 4 {
			continue
		}
		group, groupErr := strconv.Atoi(fields[0])
		slot, slotErr := strconv.Atoi(fields[3])
		if groupErr != nil || slotErr != nil || group < 1 || group > 5 ||
			slot < 1 || slot*controlValueRecordBytes > len(request.valuePool) {
			return nil, fmt.Errorf("registry descriptor %d has invalid group or VARS slot", offset/controlDescriptorRecordBytes)
		}
		if group == 1 {
			continue
		}
		switch fields[2] {
		case "#2":
			inputKeySlots[group] = slot
		case "_RESULT":
			if resultTypes[offset/controlDescriptorRecordBytes] != 8 {
				return nil, fmt.Errorf("registry group %d does not have a type-8 result", group)
			}
			resultSlots[group] = slot
		}
	}
	if len(inputKeySlots) != 4 || len(resultSlots) != 4 {
		return nil, errors.New("registry profile lacks four key/result pairs")
	}
	results := make(map[int][]byte, 4)
	for group := 2; group <= 5; group++ {
		keySlot := inputKeySlots[group]
		resultSlot := resultSlots[group]
		key := request.valuePool[(keySlot-1)*controlValueRecordBytes : keySlot*controlValueRecordBytes]
		record := request.valuePool[(resultSlot-1)*controlValueRecordBytes : resultSlot*controlValueRecordBytes]
		if !bytes.Equal(bytes.TrimSpace(record[32:]), []byte("000000000")) {
			return nil, fmt.Errorf("registry group %d has an unexpected result placeholder", group)
		}
		value := ""
		recognized := true
		keyValue := bytes.TrimSpace(key[32:])
		switch {
		case bytes.Contains(keyValue, []byte("Excel.Application")) && bytes.HasSuffix(keyValue, []byte("\\CurVer")):
			value = "Excel.Application.16"
		case bytes.Contains(keyValue, []byte("Word.Application")) && bytes.HasSuffix(keyValue, []byte("\\CurVer")):
			value = "Word.Application.16"
		case bytes.HasSuffix(keyValue, []byte("\\InprocServer32")), bytes.HasSuffix(keyValue, []byte("\\CLSID")):
			// Both observed native lookups returned an empty value.
		default:
			recognized = false
		}
		if !recognized {
			return nil, fmt.Errorf("registry group %d has an unobserved lookup key", group)
		}
		if value == "" {
			results[resultSlot-1] = append([]byte(nil), record...)
			continue
		}
		answer, err := buildControlScalarResultRecord(record, value)
		if err != nil {
			return nil, err
		}
		results[resultSlot-1] = answer
	}
	return results, nil
}
