package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"

	"github.com/oisee/open-diag-go/pkg/diag"
)

// A4H's 50-verb grid setup followed direct execution of RSPARAM from SE38.
// This XML is the observed GUI 7.40 profile: two shell property snapshots and
// frontend geometry. It is a virtual frontend choice, not SAP business data.
const observedGridSetupXML = `<?xml version="1.0" encoding="sap*"?><DATAMANAGER> <CONTROLS>  <CONTROL SHELLID ="115">   <PROPERTY VALUE ="0" NAME ="120"/>   <PROPERTY VALUE ="0" NAME ="300"/>  </CONTROL>  <CONTROL SHELLID ="119">   <PROPERTY VALUE ="0" NAME ="RowsMoved"/>   <PROPERTY VALUE ="0" NAME ="CurrentCellCol"/>   <PROPERTY VALUE ="0" NAME ="CurrentCellRow"/>   <PROPERTY VALUE ="1" NAME ="FirstVisibleColID"/>   <PROPERTY VALUE ="" NAME ="CurrentCellText"/>   <PROPERTY VALUE ="1" NAME ="FirstVisibleRow"/>   <PROPERTY VALUE ="0" NAME ="GridModified"/>   <PROPERTY VALUE ="" NAME ="FirstVisibleRowID"/>   <PROPERTY VALUE ="" NAME ="CurrentCellColID"/>   <PROPERTY VALUE ="" NAME ="CurrentCellRowID"/>   <PROPERTY VALUE ="0" NAME ="CurrentCellRowIDNumeric"/>   <PROPERTY VALUE ="0" NAME ="CurrentCellRowIDSubNumeric"/>   <GENERIC FVCID ="0" FVRID ="0" FVRIDS ="0"/>  </CONTROL> </CONTROLS> <COPY id="copy">  <GUI id="gui">   <METRICS id="metrics" X1 ="7" X0 ="377" X3 ="1809" X2 ="7" Y2 ="22" Y3 ="1080" Y0 ="377" Y1 ="15"/>  </GUI> </COPY></DATAMANAGER>`

func buildObservedGridSetupResults(request controlRequest, handles *controlHandleState) ([]byte, []byte, error) {
	if handles == nil || len(request.verbs) != 50 ||
		len(request.resultDescriptor) != 144*controlDescriptorRecordBytes ||
		len(request.valuePool) != 134*controlValueRecordBytes ||
		request.verbs[len(request.verbs)-1].Name != "GetGuiFeatures" {
		return nil, nil, errors.New("grid setup reply requires the observed 50-verb live request layout")
	}
	types, err := inferControlResultTypes(request.resultDescriptor, request.verbs)
	if err != nil {
		return nil, nil, err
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
	for off := 0; off < len(request.resultDescriptor); off += controlDescriptorRecordBytes {
		index := off / controlDescriptorRecordBytes
		typeID, ok := types[index]
		if !ok {
			continue
		}
		fields := strings.Fields(string(request.resultDescriptor[off : off+controlDescriptorRecordBytes]))
		if len(fields) < 4 {
			return nil, nil, fmt.Errorf("grid setup result descriptor %d is malformed", index)
		}
		var slot int
		if _, err := fmt.Sscanf(fields[3], "%d", &slot); err != nil || slot < 1 || slot > 134 {
			return nil, nil, fmt.Errorf("grid setup result descriptor %d has an invalid value slot", index)
		}
		record := request.valuePool[(slot-1)*controlValueRecordBytes : slot*controlValueRecordBytes]
		switch typeID {
		case 9:
			id, found := handleResults[slot-1]
			if !found {
				return nil, nil, fmt.Errorf("grid setup handle at slot %d is unmodeled", slot)
			}
			resultRecords[slot-1], err = buildControlHandleResultRecord(record, id)
		case 2:
			resultRecords[slot-1], err = buildControlScalarResultRecord(record, "0")
		case 3:
			resultRecords[slot-1], err = buildControlScalarResultRecord(record, "265492")
		case 8:
			resultRecords[slot-1], err = buildControlStringResultRecord(record, "1")
		default:
			return nil, nil, fmt.Errorf("grid setup result type %d is unmodeled", typeID)
		}
		if err != nil {
			return nil, nil, err
		}
	}
	if len(resultRecords) != 10 || len(handleResults) != 7 {
		return nil, nil, fmt.Errorf("grid setup produced %d result slots and %d handles, expected 10 and 7", len(resultRecords), len(handleResults))
	}
	values, err := buildControlReplyValuePool(request.valuePool, resultRecords)
	return params, values, err
}

// The native 50-verb reply places a GUI-features SVARS value before EXPORT_XML,
// followed by result PARAMS and VARS tables. Each component is generated from
// the live request or the declared virtual frontend profile.
func buildControlReplyWithSVarsAndExportXML(address string, svars, xml, params, values []byte,
	requestHeaders map[string]controlTableHeader) ([]byte, error) {
	if len(svars) == 0 || len(svars) > 0xffff || !bytes.HasPrefix(svars, []byte("<SVARS>")) ||
		!bytes.HasSuffix(svars, []byte("</SVARS>")) {
		return nil, errors.New("grid setup reply needs a bounded SVARS XML value")
	}
	lead, err := buildControlReplyLeadIn(address)
	if err != nil {
		return nil, err
	}
	export, err := buildControlExportXML(xml)
	if err != nil {
		return nil, err
	}
	paramsHeader, ok := requestHeaders["PARAMS"]
	if !ok {
		return nil, errors.New("grid setup request has no PARAMS table")
	}
	paramsTable, err := buildControlReplyTable(paramsHeader, params)
	if err != nil {
		return nil, err
	}
	valuesHeader, ok := requestHeaders["VARS"]
	if !ok {
		return nil, errors.New("grid setup request has no VARS table")
	}
	valuesTable, err := buildControlReplyTable(valuesHeader, values)
	if err != nil {
		return nil, err
	}
	out := make([]byte, 0, len(lead)+len(svars)+len(export)+len(paramsTable)+len(valuesTable)+400)
	out = append(out, lead...)
	out = append(out, 0x3c, 0x02, 0x00, 0x00, 0x3c, 0x02, 0x3c, 0x05, 0, 0)
	binary.BigEndian.PutUint16(out[len(out)-2:], uint16(len(svars)))
	out = append(out, svars...)
	out = append(out, 0x3c, 0x05, 0x3c, 0x02, 0x00, 0x00, 0x3c, 0x02, 0x02, 0x01, 0x00, 0x0a)
	out = append(out, export...)
	out = append(out, buildControlExceptionSegment(false)...)
	out = append(out, paramsTable...)
	out = append(out, 3, 6, 3, 1, 0, 4)
	out = append(out, valuesTable...)
	out = append(out, buildControlReplyFooter(true)...)
	return out, nil
}

func buildControlReplyFrameWithSVarsAndExportXML(counter diag.Item, address string,
	svars, xml, params, values []byte, requestHeaders map[string]controlTableHeader) ([]byte, error) {
	if counter.Type != diag.ItemAPPL || counter.ID != 0x04 || counter.SID != 0x26 || len(counter.Value) != 4 {
		return nil, errors.New("grid setup reply needs a 4-byte ST_USER counter")
	}
	value, err := buildControlReplyWithSVarsAndExportXML(address, svars, xml, params, values, requestHeaders)
	if err != nil {
		return nil, err
	}
	return diag.EncodeMessage(diag.Header{ModeStat: 0}, []diag.Item{
		counter,
		{Type: diag.ItemAPPL, ID: 0x08, SID: 0x01, Value: value},
		{Type: diag.ItemEOM},
		{Type: diag.ItemEOM},
	}, false)
}
