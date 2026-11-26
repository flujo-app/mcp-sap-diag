package main

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// buildCurrentCellRowResults uses the row selected in the current frontend
// grid state. The native A4H follow-up returned these as type-3 scalars.
func buildCurrentCellRowResults(request controlRequest, resultTypes map[int]int, rowNumber int) (map[int][]byte, error) {
	if rowNumber < 1 || len(request.resultDescriptor)%controlDescriptorRecordBytes != 0 ||
		len(request.valuePool)%controlValueRecordBytes != 0 {
		return nil, errors.New("current-cell results need a selected row and complete PARAMS/VARS")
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
			return nil, fmt.Errorf("current-cell descriptor %d has an invalid group or VARS slot", offset/controlDescriptorRecordBytes)
		}
		verb := request.verbs[group-1].Name
		if verb != "CurrentCellRowIDNumeric" && verb != "CurrentCellRowIDSubNumeric" {
			continue
		}
		if resultTypes[offset/controlDescriptorRecordBytes] != 3 {
			return nil, fmt.Errorf("current-cell group %d has an unsupported result type", group)
		}
		value := strconv.Itoa(rowNumber)
		if verb == "CurrentCellRowIDSubNumeric" {
			value = "0"
		}
		record := request.valuePool[(slot-1)*controlValueRecordBytes : slot*controlValueRecordBytes]
		answer, err := buildControlScalarResultRecord(record, value)
		if err != nil {
			return nil, fmt.Errorf("current-cell group %d: %w", group, err)
		}
		results[slot-1] = answer
	}
	return results, nil
}

// buildObservedGridFollowupXML acknowledges the two data-change tables after
// the observed A4H client-table transfer. Handles are derived from the
// active grid profile, rather than copied from a native GUI session.
func buildObservedGridFollowupXML(profile observedGridDataProfile) ([]byte, error) {
	if len(profile.TableHandles) != 3 || profile.TableHandles[1] <= 0 ||
		profile.TableHandles[2] <= 0 || profile.ShellID <= 0 {
		return nil, errors.New("grid follow-up XML needs two table handles and a shell")
	}
	return []byte(fmt.Sprintf(`<?xml version="1.0" encoding="sap*"?><DATAMANAGER><TABLES><DATACHANGES HANDLE="%d"><IT IDX="0" OP="C"/></DATACHANGES><DATACHANGES HANDLE="%d"><IT IDX="0" OP="C"/></DATACHANGES></TABLES><CONTROLS><CONTROL SHELLID="%d"><GENERIC FVCID="1" FVRID="1" FVRIDS="0"/></CONTROL></CONTROLS></DATAMANAGER>`,
		profile.TableHandles[1], profile.TableHandles[2], profile.ShellID)), nil
}

// buildObservedGridNoChangeXML reports the current visible grid position when
// a callback changes no frontend table contents.
func buildObservedGridNoChangeXML(profile observedGridDataProfile) ([]byte, error) {
	if profile.ShellID <= 0 {
		return nil, errors.New("grid XML needs a shell ID")
	}
	return []byte(fmt.Sprintf(`<?xml version="1.0" encoding="sap*"?><DATAMANAGER><CONTROLS><CONTROL SHELLID="%d"><GENERIC FVCID="1" FVRID="1" FVRIDS="0"/></CONTROL></CONTROLS></DATAMANAGER>`, profile.ShellID)), nil
}
