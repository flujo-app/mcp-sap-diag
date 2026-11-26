package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"

	"github.com/oisee/open-diag-go/pkg/diag"
)

// The third observed call asks SAPGUI.InfoCtrl.1 for frontend features. This
// minimal profile advertises no optional components; the server may choose a
// simpler editor path. It needs live validation before use beyond A4H.
const thirdA4HMinimalSVars = `<SVARS><item><VALUE>   &#60;AvailableFeatures/&#62;</VALUE></item></SVARS>`

const thirdA4HEditorFeatures = `<AvailableFeatures><component><abapeditor><exists win='X' plat=' ' web=' '/><ab4 win='X' plat=' ' web=' '/><extended_f1 win='X' plat=' ' web=' '/><backend_rfc_prop win='X' plat=' ' web=' '/><language_spec win='X' plat=' ' web=' '/></abapeditor></component><component><sapguiresources><getthemename win='X' plat='' web=''/></sapguiresources></component></AvailableFeatures>`

func buildThirdA4HSVars(inner string) []byte {
	escaped := strings.ReplaceAll(strings.ReplaceAll(inner, "<", "&#60;"), ">", "&#62;")
	return []byte("<SVARS><item><VALUE>   " + escaped + "</VALUE></item></SVARS>")
}

func buildThirdA4HResults(request controlRequest, handles *controlHandleState) ([]byte, []byte, error) {
	if handles == nil {
		return nil, nil, errors.New("GUI features reply requires established frontend handles")
	}
	featureResultIndex := -1
	switch {
	case len(request.verbs) == 3 && len(request.resultDescriptor) == 7*controlDescriptorRecordBytes &&
		len(request.valuePool) == 9*controlValueRecordBytes &&
		request.verbs[0].Name == "CreateObject" && request.verbs[1].Name == "CreateObject" &&
		request.verbs[2].Name == "GetGuiFeatures":
		featureResultIndex = 8
	case len(request.verbs) == 2 && len(request.resultDescriptor) == 4*controlDescriptorRecordBytes &&
		len(request.valuePool) == 5*controlValueRecordBytes &&
		request.verbs[0].Name == "CreateObject" && request.verbs[1].Name == "GetGuiFeatures" &&
		strings.TrimSpace(string(request.valuePool[controlValueRecordBytes+32:2*controlValueRecordBytes])) ==
			"000000000 SAPGUI.InfoCtrl.1" &&
		strings.TrimSpace(string(request.valuePool[2*controlValueRecordBytes+32:3*controlValueRecordBytes])) ==
			"000000000 1033":
		featureResultIndex = 4
	default:
		return nil, nil, errors.New("GUI features call differs from the observed A4H layouts")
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
	for off := 0; off < len(request.valuePool); off += controlValueRecordBytes {
		index := off / controlValueRecordBytes
		record := request.valuePool[off : off+controlValueRecordBytes]
		if !strings.HasPrefix(strings.TrimSpace(string(record[:32])), "_RESULT") {
			continue
		}
		if id, ok := handleResults[index]; ok {
			resultRecords[index], err = buildControlHandleResultRecord(record, id)
		} else if index == featureResultIndex {
			resultRecords[index], err = buildControlStringResultRecord(record, "1")
		} else {
			return nil, nil, fmt.Errorf("third A4H call has an unmodeled result at VARS slot %d", index+1)
		}
		if err != nil {
			return nil, nil, err
		}
	}
	values, err := buildControlReplyValuePool(request.valuePool, resultRecords)
	return params, values, err
}

func buildThirdA4HReply(address string, svars, params, values []byte,
	requestHeaders map[string]controlTableHeader) ([]byte, error) {
	if len(svars) == 0 || len(svars) > 0xffff || !bytes.HasPrefix(svars, []byte("<SVARS>")) ||
		!bytes.HasSuffix(svars, []byte("</SVARS>")) {
		return nil, errors.New("third A4H reply needs a valid-size SVARS XML value")
	}
	lead, err := buildControlReplyLeadIn(address)
	if err != nil {
		return nil, err
	}
	paramsHeader, ok := requestHeaders["PARAMS"]
	if !ok {
		return nil, errors.New("third A4H request has no PARAMS table")
	}
	paramsTable, err := buildControlReplyTable(paramsHeader, params)
	if err != nil {
		return nil, err
	}
	valuesHeader, ok := requestHeaders["VARS"]
	if !ok {
		return nil, errors.New("third A4H request has no VARS table")
	}
	valuesTable, err := buildControlReplyTable(valuesHeader, values)
	if err != nil {
		return nil, err
	}
	out := make([]byte, 0, len(lead)+len(svars)+10+12+283+len(paramsTable)+6+len(valuesTable)+57)
	out = append(out, lead...)
	out = append(out, 0x3c, 0x02, 0x00, 0x00, 0x3c, 0x02, 0x3c, 0x05, 0, 0)
	binary.BigEndian.PutUint16(out[len(out)-2:], uint16(len(svars)))
	out = append(out, svars...)
	out = append(out, 0x3c, 0x05, 0x3c, 0x02, 0x00, 0x00, 0x3c, 0x02, 0x02, 0x01, 0x00, 0x0f)
	out = append(out, buildControlExceptionSegment(false)...)
	out = append(out, paramsTable...)
	out = append(out, 3, 6, 3, 1, 0, 4)
	out = append(out, valuesTable...)
	out = append(out, buildControlReplyFooter(true)...)
	return out, nil
}

func buildThirdA4HReplyFrame(counter diag.Item, address string, svars, params, values []byte,
	requestHeaders map[string]controlTableHeader) ([]byte, error) {
	if counter.Type != diag.ItemAPPL || counter.ID != 0x04 || counter.SID != 0x26 || len(counter.Value) != 4 {
		return nil, errors.New("third A4H control reply needs a 4-byte ST_USER counter")
	}
	value, err := buildThirdA4HReply(address, svars, params, values, requestHeaders)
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
