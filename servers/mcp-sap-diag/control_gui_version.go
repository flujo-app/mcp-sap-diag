package main

import (
	"fmt"
	"strconv"
	"strings"
)

// A native A4H SAP GUI reply returned OLE type 3 and integer zero for
// SAPGUI.InfoCtrl.1 GetGuiVersion. The version table is a later data-provider
// exchange, so this result covers only the method's return code.
func buildGuiVersionStatusResults(request controlRequest, resultTypes map[int]int) (map[int][]byte, error) {
	if len(request.resultDescriptor)%controlDescriptorRecordBytes != 0 ||
		len(request.valuePool)%controlValueRecordBytes != 0 {
		return nil, fmt.Errorf("GetGuiVersion needs complete PARAMS and VARS tables")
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
			return nil, fmt.Errorf("GetGuiVersion result descriptor %d has an invalid group or VARS slot", offset/controlDescriptorRecordBytes)
		}
		if request.verbs[group-1].Name != "GetGuiVersion" {
			continue
		}
		if resultTypes[offset/controlDescriptorRecordBytes] != 3 {
			return nil, fmt.Errorf("GetGuiVersion group %d has an unsupported result type", group)
		}
		record := request.valuePool[(slot-1)*controlValueRecordBytes : slot*controlValueRecordBytes]
		answer, err := buildControlScalarResultRecord(record, "0")
		if err != nil {
			return nil, fmt.Errorf("GetGuiVersion group %d: %w", group, err)
		}
		results[slot-1] = answer
	}
	return results, nil
}
