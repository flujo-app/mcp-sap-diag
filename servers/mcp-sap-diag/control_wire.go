package main

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"

	"github.com/oisee/open-diag-go/pkg/alv"
	"github.com/oisee/open-diag-go/pkg/diag"
)

const controlDescriptorRecordBytes = 44
const controlValueRecordBytes = 337

// buildControlReplyLeadIn emits the observed GUI-RFC frontend identity block.
// The two IPv4 fields are supplied for the current socket rather than copied
// from a captured GUI session. Other fixed fields identify the emulated
// SAPGUI 7.40 frontend observed on A4H; releases need separate validation.
func buildControlReplyLeadIn(address string) ([]byte, error) {
	ip := net.ParseIP(address)
	if ip == nil || ip.To4() == nil || ip.String() != address {
		return nil, errors.New("Control Framework frontend address must be a canonical IPv4 address")
	}
	first, err := hex.DecodeString("0101000801010101040101000101010300040000060b01030106000b040101000105010000002301060007000f")
	if err != nil {
		return nil, err
	}
	middle, err := hex.DecodeString("00070018000f")
	if err != nil {
		return nil, err
	}
	last, err := hex.DecodeString("0018000800014d0008001100014500110013000437343020001300120004373430200012000600065341504755490006001700000017050000000500")
	if err != nil {
		return nil, err
	}
	binary.BigEndian.PutUint16(first[len(first)-2:], uint16(len(address)))
	binary.BigEndian.PutUint16(middle[len(middle)-2:], uint16(len(address)))
	out := make([]byte, 0, len(first)+len(middle)+len(last)+2*len(address))
	out = append(out, first...)
	out = append(out, address...)
	out = append(out, middle...)
	out = append(out, address...)
	out = append(out, last...)
	return out, nil
}

// buildControlExceptionSegment emits EXCEPT_DESCRIPT and the marker that
// introduces PARAMS. Four observed replies filled its 256-byte value with
// spaces; the final no-table reply filled it with zeroes.
func buildControlExceptionSegment(zeroValue bool) []byte {
	out := make([]byte, 0, 283)
	out = append(out, "EXCEPT_DESCRIPT"...)
	out = append(out, 0x02, 0x01, 0x02, 0x03, 0x01, 0x00)
	fill := byte(' ')
	if zeroValue {
		fill = 0
	}
	out = append(out, bytes.Repeat([]byte{fill}, 256)...)
	out = append(out, 0x02, 0x03, 0x03, 0x01, 0x00, 0x06)
	return out
}

// buildControlExportXML serializes the scalar EXPORT_XML reply parameter. Its
// two-byte length includes the XML's trailing NUL. The suffix introduces the
// following EXCEPT_DESCRIPT parameter.
func buildControlExportXML(xml []byte) ([]byte, error) {
	if len(xml) == 0 || len(xml) >= 0xffff || bytes.IndexByte(xml, 0) >= 0 {
		return nil, errors.New("EXPORT_XML must be a nonempty NUL-free value under 65535 bytes")
	}
	out := make([]byte, 0, len(xml)+23)
	out = append(out, "EXPORT_XML"...)
	out = append(out, 0x02, 0x01, 0x02, 0x03, 0x00, 0x00)
	binary.BigEndian.PutUint16(out[len(out)-2:], uint16(len(xml)+1))
	out = append(out, xml...)
	out = append(out, 0x00, 0x02, 0x03, 0x02, 0x01, 0x00, 0x0f)
	return out, nil
}

// extractControlExportXML reads the observed scalar reply parameter without
// returning any of its contents through the MCP research summary.
func extractControlExportXML(value []byte) ([]byte, error) {
	at := bytes.Index(value, []byte("EXPORT_XML"))
	if at < 0 || at+16 > len(value) {
		return nil, errors.New("Control Framework reply has no EXPORT_XML parameter")
	}
	length := int(binary.BigEndian.Uint16(value[at+14 : at+16]))
	start := at + 16
	if length < 2 || start+length > len(value) || value[start+length-1] != 0 {
		return nil, errors.New("Control Framework EXPORT_XML length is invalid")
	}
	return append([]byte(nil), value[start:start+length-1]...), nil
}

// extractControlCompressedTable is used only by the differential research
// probe to retain a captured table stream while rebuilding the reply envelope.
func extractControlCompressedTable(value []byte, name string) ([]byte, error) {
	for pos := 0; pos < len(value); {
		j := bytes.Index(value[pos:], []byte(name))
		if j < 0 {
			break
		}
		at := pos + j
		start := at + len(name) + 28
		if start+8 <= len(value) && bytes.Equal(value[start+4:start+7], []byte{0x12, 0x1f, 0x9d}) {
			declared := int(binary.BigEndian.Uint32(value[start-4:start])) - 5
			streams := alv.ExtractLZHStreams(value[start:])
			if len(streams) == 0 || declared < 8 || declared > len(streams[0]) {
				return nil, fmt.Errorf("captured %s compressed table length is invalid", name)
			}
			return append([]byte(nil), streams[0][:declared]...), nil
		}
		pos = at + len(name)
	}
	return nil, fmt.Errorf("captured reply has no %s table", name)
}

// buildControlReplyWithExportXML assembles the full RFC_TR.01 value for the
// observed A4H reply shape that starts with EXPORT_XML and has compressed
// PARAMS/VARS tables. The caller still has to execute frontend verbs and
// produce SAP-compatible compressed result tables and XML.
func buildControlReplyWithExportXML(address string, xml, params, values []byte,
	requestHeaders map[string]controlTableHeader) ([]byte, error) {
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
		return nil, errors.New("Control Framework request has no PARAMS table header")
	}
	paramsTable, err := buildControlReplyTable(paramsHeader, params)
	if err != nil {
		return nil, err
	}
	valuesHeader, ok := requestHeaders["VARS"]
	if !ok {
		return nil, errors.New("Control Framework request has no VARS table header")
	}
	valuesTable, err := buildControlReplyTable(valuesHeader, values)
	if err != nil {
		return nil, err
	}
	out := make([]byte, 0, len(lead)+4+len(export)+283+len(paramsTable)+6+len(valuesTable)+57)
	out = append(out, lead...)
	out = append(out, 0x02, 0x01, 0x00, 0x0a)
	out = append(out, export...)
	out = append(out, buildControlExceptionSegment(false)...)
	out = append(out, paramsTable...)
	out = append(out, 0x03, 0x06, 0x03, 0x01, 0x00, 0x04)
	out = append(out, valuesTable...)
	out = append(out, buildControlReplyFooter(true)...)
	return out, nil
}

func buildControlReplyFrameWithExportXML(counter diag.Item, address string, xml, params, values []byte,
	requestHeaders map[string]controlTableHeader) ([]byte, error) {
	if counter.Type != diag.ItemAPPL || counter.ID != 0x04 || counter.SID != 0x26 || len(counter.Value) != 4 {
		return nil, errors.New("Control Framework reply needs a 4-byte ST_USER counter")
	}
	value, err := buildControlReplyWithExportXML(address, xml, params, values, requestHeaders)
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

// buildControlReplyWithTables is the observed no-XML reply envelope for a
// request with compressed PARAMS and VARS result tables.
func buildControlReplyWithTables(address string, params, values []byte,
	requestHeaders map[string]controlTableHeader) ([]byte, error) {
	lead, err := buildControlReplyLeadIn(address)
	if err != nil {
		return nil, err
	}
	paramsHeader, ok := requestHeaders["PARAMS"]
	if !ok {
		return nil, errors.New("Control Framework request has no PARAMS table")
	}
	paramsTable, err := buildControlReplyTable(paramsHeader, params)
	if err != nil {
		return nil, err
	}
	valuesHeader, ok := requestHeaders["VARS"]
	if !ok {
		return nil, errors.New("Control Framework request has no VARS table")
	}
	valuesTable, err := buildControlReplyTable(valuesHeader, values)
	if err != nil {
		return nil, err
	}
	out := make([]byte, 0, len(lead)+4+283+len(paramsTable)+6+len(valuesTable)+57)
	out = append(out, lead...)
	out = append(out, 0x02, 0x01, 0x00, 0x0f)
	out = append(out, buildControlExceptionSegment(false)...)
	out = append(out, paramsTable...)
	out = append(out, 0x03, 0x06, 0x03, 0x01, 0x00, 0x04)
	out = append(out, valuesTable...)
	out = append(out, buildControlReplyFooter(true)...)
	return out, nil
}

func buildControlReplyFrameWithTables(counter diag.Item, address string, params, values []byte,
	requestHeaders map[string]controlTableHeader) ([]byte, error) {
	if counter.Type != diag.ItemAPPL || counter.ID != 0x04 || counter.SID != 0x26 || len(counter.Value) != 4 {
		return nil, errors.New("control reply needs a 4-byte ST_USER counter")
	}
	value, err := buildControlReplyWithTables(address, params, values, requestHeaders)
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

// buildControlNoTableReply emits the fifth A4H answer shape observed after
// SE38 editor setup. It contains no result table rows. The caller must only
// select it for a Control Framework call known to need this no-table reply.
func buildControlNoTableReply(address string) ([]byte, error) {
	lead, err := buildControlReplyLeadIn(address)
	if err != nil {
		return nil, err
	}
	out := make([]byte, 0, len(lead)+388)
	out = append(out, lead...)
	out = append(out, 0x02, 0x01, 0x00, 0x0f)
	out = append(out, buildControlExceptionSegment(true)...)
	out = append(out, "PARAMS"...)
	out = append(out, 0x03, 0x01, 0x03, 0x02, 0x00, 0x08, 0x00, 0x00, 0x00, 0x2c,
		0x00, 0x00, 0x00, 0x00, 0x03, 0x02, 0x03, 0x01, 0x00, 0x04)
	out = append(out, "VARS"...)
	out = append(out, 0x03, 0x01, 0x03, 0x02, 0x00, 0x08, 0x00, 0x00, 0x01, 0x51,
		0x00, 0x00, 0x00, 0x00)
	out = append(out, buildControlReplyFooter(false)...)
	return out, nil
}

func buildControlNoTableFrame(counter diag.Item, address string) ([]byte, error) {
	if counter.Type != diag.ItemAPPL || counter.ID != 0x04 || counter.SID != 0x26 || len(counter.Value) != 4 {
		return nil, errors.New("no-table control reply needs a 4-byte ST_USER counter")
	}
	value, err := buildControlNoTableReply(address)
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

// buildControlHandleResultRecord writes the A4H type-9 VARS result shape for
// an OLE handle selected by the frontend object manager. The caller must
// allocate or reuse that handle according to the executed verb sequence.
func buildControlHandleResultRecord(request []byte, handleID uint64) ([]byte, error) {
	if len(request) != controlValueRecordBytes || handleID == 0 ||
		!strings.HasPrefix(strings.TrimSpace(string(request[:32])), "_RESULT") {
		return nil, errors.New("handle result needs a 337-byte result record and a positive handle ID")
	}
	out := bytes.Repeat([]byte{' '}, controlValueRecordBytes)
	copy(out[:32], request[:32])
	copy(out[32:], "000000000O"+strconv.FormatUint(handleID, 10))
	return out, nil
}

// isControlHandleRecord recognizes the frontend object handles that A4H kept
// unchanged when clearing input values. The request uses an optional trailing
// dash on some handles. The exact handle token is never returned by MCP.
func isControlHandleRecord(record []byte) bool {
	if len(record) != controlValueRecordBytes || !bytes.Equal(record[:32], bytes.Repeat([]byte{' '}, 32)) {
		return false
	}
	v := bytes.TrimSpace(record[32:])
	if !bytes.HasPrefix(v, []byte("000000000O")) {
		return false
	}
	v = v[10:]
	if len(v) == 0 {
		return false
	}
	if v[len(v)-1] == '-' {
		v = v[:len(v)-1]
	}
	if len(v) == 0 {
		return false
	}
	for _, c := range v {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// buildControlReplyValuePool clears input records, preserves already-known
// frontend handles, and installs the result records produced by verb execution.
// This is only the observed A4H record layout; it does not compute results.
func buildControlReplyValuePool(request []byte, resultRecords map[int][]byte) ([]byte, error) {
	if len(request) == 0 || len(request)%controlValueRecordBytes != 0 {
		return nil, errors.New("Control Framework value pool is not a nonempty sequence of 337-byte records")
	}
	out := bytes.Repeat([]byte{' '}, len(request))
	results := 0
	for off := 0; off < len(request); off += controlValueRecordBytes {
		index := off / controlValueRecordBytes
		record := request[off : off+controlValueRecordBytes]
		marker := strings.TrimSpace(string(record[:32]))
		if strings.HasPrefix(marker, "_RESULT") {
			answer, exists := resultRecords[index]
			if !exists || len(answer) != controlValueRecordBytes {
				return nil, fmt.Errorf("value record %d needs a matching frontend result", index)
			}
			answerMarker := strings.TrimSpace(string(answer[:32]))
			if answerMarker != marker && !(marker == "_RESULT" && answerMarker == "_SRESULT") {
				return nil, fmt.Errorf("value record %d has an unexpected frontend result marker", index)
			}
			copy(out[off:off+controlValueRecordBytes], answer)
			results++
			continue
		}
		if _, exists := resultRecords[index]; exists {
			return nil, fmt.Errorf("value record %d is not a result slot", index)
		}
		if isControlHandleRecord(record) {
			copy(out[off:off+controlValueRecordBytes], record)
		}
	}
	if len(resultRecords) != results {
		return nil, errors.New("result record map contains an unknown value slot")
	}
	return out, nil
}

// These frontend result types were consistent for the named verbs in native
// A4H calls. The ALV entries below were independently observed in both the
// 262-verb direct-execution and 311-verb Display-route GUI replies. An unknown
// verb must be interpreted before its descriptor
// can be emitted; guessing a type can corrupt the server's OLE call state.
var observedControlResultTypes = map[string]int{
	"automationObject":           9,
	"CreateObject":               9,
	"CreateControl":              9,
	"CreateControl2":             9,
	"GetGuiServices":             9,
	"GetServiceByName":           9,
	"GetDataAsFormat":            9,
	"GetTable":                   9,
	"r3TableAutoObj":             9,
	"formats":                    9,
	"Force":                      9,
	"SaveDataToUrl":              8,
	"Fonts":                      9,
	"Colors":                     9,
	"Structures":                 9,
	"Level":                      9,
	"Image":                      9,
	"SetGrid":                    2,
	"AddControl":                 2,
	"SetRowMode":                 2,
	"SetRowSash":                 2,
	"SetRowHeight":               2,
	"SetColumnWidth":             2,
	"GetContainer":               3,
	"FontSize":                   3,
	"CurrentCellRowIDNumeric":    3,
	"CurrentCellRowIDSubNumeric": 3,
	"GetRegValueEx":              8,
	"GetGuiFeatures":             8,
	"GetGuiVersion":              3,
	"ThemeName":                  8,
	"FontName":                   8,
	"Color":                      19,
	"BackColor":                  19,
	"ForeColor":                  19,
}

// inferControlResultTypes uses each descriptor's one-based verb group to
// choose the observed frontend return type. It deliberately has no fallback
// for new control methods or properties.
func inferControlResultTypes(descriptor []byte, verbs []controlVerb) (map[int]int, error) {
	if len(descriptor) == 0 || len(descriptor)%controlDescriptorRecordBytes != 0 {
		return nil, errors.New("Control Framework descriptor is not a nonempty sequence of 44-byte records")
	}
	resultTypes := map[int]int{}
	for off := 0; off < len(descriptor); off += controlDescriptorRecordBytes {
		record := descriptor[off : off+controlDescriptorRecordBytes]
		fields := strings.Fields(string(record))
		if len(fields) < 3 || !strings.HasPrefix(fields[2], "_RESULT") {
			continue
		}
		if len(fields) < 4 {
			return nil, fmt.Errorf("record %d has a malformed result descriptor", off/controlDescriptorRecordBytes)
		}
		group, err := strconv.Atoi(fields[0])
		if err != nil || group < 1 || group > len(verbs) {
			return nil, fmt.Errorf("record %d references an unknown verb group", off/controlDescriptorRecordBytes)
		}
		resultType, known := observedControlResultTypes[verbs[group-1].Name]
		if !known {
			return nil, fmt.Errorf("frontend result type for verb %q is not known", verbs[group-1].Name)
		}
		resultTypes[off/controlDescriptorRecordBytes] = resultType
	}
	return resultTypes, nil
}

// buildControlReplyDescriptor forms the frontend's PARAMS result table from
// the server's fixed-width descriptor. A4H keeps each _RESULT record in its
// original position, replaces its three-byte type field, and writes spaces
// over every other record. Result types must come from frontend execution;
// this function only serializes known results.
func buildControlReplyDescriptor(request []byte, resultTypes map[int]int) ([]byte, error) {
	if len(request) == 0 || len(request)%controlDescriptorRecordBytes != 0 {
		return nil, errors.New("Control Framework descriptor is not a nonempty sequence of 44-byte records")
	}
	out := bytes.Repeat([]byte{' '}, len(request))
	results := 0
	for off := 0; off < len(request); off += controlDescriptorRecordBytes {
		record := request[off : off+controlDescriptorRecordBytes]
		index := off / controlDescriptorRecordBytes
		fields := strings.Fields(string(record))
		if len(fields) < 3 || !strings.HasPrefix(fields[2], "_RESULT") {
			if _, exists := resultTypes[index]; exists {
				return nil, fmt.Errorf("record %d is not a result descriptor", index)
			}
			continue
		}
		typeID, exists := resultTypes[index]
		if !exists || typeID < 0 || typeID > 999 {
			return nil, fmt.Errorf("record %d needs a frontend result type", index)
		}
		if strings.TrimSpace(string(record[4:7])) != "12" {
			return nil, fmt.Errorf("record %d has an unexpected request type", index)
		}
		copy(out[off:off+controlDescriptorRecordBytes], record)
		formatted := strconv.Itoa(typeID)
		copy(out[off+4:off+7], []byte{' ', ' ', ' '})
		copy(out[off+4:off+4+len(formatted)], formatted)
		results++
	}
	if len(resultTypes) != results {
		return nil, errors.New("result type map contains an unknown descriptor record")
	}
	return out, nil
}

// frameControlTableStream writes the RFC rows observed around an SAP-LZH
// stream in A4H's RFC_TR tables. The first row holds the eight-byte SAP header
// and 234 bytes of data. Subsequent rows hold 250 bytes behind a six-byte
// marker. Zero padding fills the last row.
func frameControlTableStream(compressed []byte) ([]byte, error) {
	if len(compressed) < 8 || len(compressed) > maxFrame ||
		compressed[4] != 0x12 || compressed[5] != 0x1f || compressed[6] != 0x9d {
		return nil, errors.New("invalid SAP-LZH table stream")
	}
	rows := 1
	if len(compressed) > 242 {
		rows += (len(compressed) - 242 + 249) / 250
	}
	capacity := 242 + (rows-1)*250
	wireLength := capacity + rows*6
	if wireLength > maxFrame {
		return nil, errors.New("framed Control Framework stream exceeds 16 MiB")
	}
	padded := make([]byte, capacity)
	copy(padded, compressed)
	out := make([]byte, 0, wireLength)
	out = append(out, padded[:242]...)
	for off := 242; off < capacity; off += 250 {
		out = append(out, 0x03, 0x05, 0x03, 0x05, 0x00, 0xfa)
		out = append(out, padded[off:off+250]...)
	}
	out = append(out, 0x03, 0x05, 0x03, 0x06, 0x00, 0x00)
	return out, nil
}

// buildControlReplyTable converts a live request's table header into the A4H
// reply form and frames new compressed bytes. The compressed argument may
// include additional zero slack required by a particular encoder; this
// function appends the five zero trailer bytes counted by table metadata.
// It builds one PARAMS or VARS segment, not frontend result values.
func buildControlReplyTable(request controlTableHeader, compressed []byte) ([]byte, error) {
	if request.name != "PARAMS" && request.name != "VARS" {
		return nil, fmt.Errorf("%s is not an observed Control Framework reply table", request.name)
	}
	// Native A4H tables count five zero trailer bytes in the metadata length.
	// Include them before row framing so the row count also covers this trailer.
	stream := make([]byte, 0, len(compressed)+5)
	stream = append(stream, compressed...)
	stream = append(stream, 0, 0, 0, 0, 0)
	framed, err := frameControlTableStream(stream)
	if err != nil {
		return nil, err
	}
	header := request.wire
	header[22] = 0x82 // frontend-to-server table flag in all observed A4H replies
	binary.BigEndian.PutUint32(header[24:], uint32(len(stream)))
	out := make([]byte, 0, len(request.name)+len(header)+len(framed))
	out = append(out, request.name...)
	out = append(out, header[:]...)
	out = append(out, framed...)
	return out, nil
}

// buildControlReplyTableFromPlain compresses a generated result table and
// frames it with the live request's table metadata. countedSlack is the number
// of extra zero bytes counted between the compressed stream and the five-byte
// RFC_TR trailer. The observed fourth A4H VARS reply required two; other calls
// and releases still need their own live validation.
func buildControlReplyTableFromPlain(request controlTableHeader, plain []byte, countedSlack int) ([]byte, error) {
	if countedSlack < 0 || countedSlack > 1024 {
		return nil, errors.New("Control Framework table slack must be between 0 and 1024 bytes")
	}
	compressed, err := compressControlLZH(plain)
	if err != nil {
		return nil, err
	}
	withSlack := make([]byte, 0, len(compressed)+countedSlack)
	withSlack = append(withSlack, compressed...)
	withSlack = append(withSlack, make([]byte, countedSlack)...)
	return buildControlReplyTable(request, withSlack)
}

// buildControlReplyFooter emits the trailing XML_DATA_STREAM parameter with an
// empty table and zero frontend elapsed time. All five observed A4H replies
// shared these bytes apart from the elapsed-time float and the marker after a
// reply with no preceding table. A4H completed the source-read flow when each
// elapsed-time field was set to zero.
func buildControlReplyFooter(afterTable bool) []byte {
	marker := byte(0x06)
	if !afterTable {
		marker = 0x02
	}
	out := []byte{0x03, marker, 0x03, 0x01, 0x00, 0x0f}
	out = append(out, "XML_DATA_STREAM"...)
	out = append(out,
		0x03, 0x01, 0x03, 0x02, 0x00, 0x08, 0x00, 0x00,
		0x00, 0xff, 0x00, 0x00, 0x00, 0x00, 0x03, 0x02,
		0x06, 0x67, 0x00, 0x08, 0x00, 0x00, 0x00, 0x00,
		0x00, 0x00, 0x00, 0x00,
	)
	out = append(out, 0x06, 0x67, 0xff, 0xff, 0x00, 0x00, 0xff, 0xff)
	return out
}
