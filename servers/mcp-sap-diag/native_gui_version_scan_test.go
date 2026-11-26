package main

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"io"
	"os"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/oisee/open-diag-go/pkg/diag"
)

// Optional native trace audit. The caller decrypts an external capture only
// in memory and pipes its JSONL to stdin. The test logs structure, not frames.
func TestNativeGetGuiVersionRequestsFromStdin(t *testing.T) {
	if os.Getenv("SAP_DIAG_NATIVE_GUI_VERSION_SCAN") != "1" {
		t.Skip("set SAP_DIAG_NATIVE_GUI_VERSION_SCAN and pipe a local native capture")
	}
	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 1<<16), 64<<20)
	frames, found, wantReply := 0, 0, 0
	var pending controlRequest
	var pendingFollowup controlRequest
	var pendingFormatRow []byte
	var afterVersionHandles *controlHandleState
	var pendingCounter diag.Item
	for scanner.Scan() {
		var record struct {
			Direction string `json:"direction"`
			Dir       string `json:"dir"`
			Hex       string `json:"hex"`
		}
		if err := json.Unmarshal(scanner.Bytes(), &record); err != nil {
			t.Fatal(err)
		}
		frames++
		if wantReply > 0 && frames >= wantReply+5 && frames <= wantReply+7 && record.Hex != "" {
			wire, err := hex.DecodeString(record.Hex)
			if err != nil {
				t.Fatal(err)
			}
			message, err := diag.ParseMessage(wire, false)
			if err == nil {
				var items []string
				parsedItems := diag.ParseItems(message.Body)
				for _, item := range parsedItems {
					items = append(items, strconv.Itoa(int(item.Type))+"/"+
						strconv.Itoa(int(item.ID))+"/"+strconv.Itoa(int(item.SID))+":"+strconv.Itoa(len(item.Value)))
				}
				t.Logf("native after version table: frame=%d direction=%s items=%v classic_list_runs=%d has_debugger_text=%t has_disposable_report_text=%t",
					frames, record.Direction, items,
					len(classicListSegments(parsedItems)),
					bytes.Contains(bytes.ToUpper(message.Body), []byte("DEBUGGER")),
					bytes.Contains(message.Body, []byte("Disposable DIAG source smoke")))
				decodedScreen, final, err := decodeScreen(parsedItems)
				if err == nil {
					var visible []string
					for _, field := range decodedScreen.Fields {
						if field.Text != "" && len(visible) < 12 {
							visible = append(visible, field.Text)
						}
					}
					t.Logf("native post-version screen: frame=%d final=%t title=%q field_count=%d visible=%v",
						frames, final, decodedScreen.Title, len(decodedScreen.Fields), visible)
				}
			}
		}
		if (frames == wantReply+3 || frames == wantReply+4) && record.Hex != "" {
			wire, err := hex.DecodeString(record.Hex)
			if err != nil {
				t.Fatal(err)
			}
			message, err := diag.ParseMessage(wire, false)
			if err != nil {
				t.Fatal(err)
			}
			for _, item := range diag.ParseItems(message.Body) {
				if item.Type != diag.ItemAPPL || item.ID != 0x08 ||
					(item.SID != 0x00 && item.SID != 0x01) {
					continue
				}
				t.Logf("native data-provider frame=%d direction=%s sid=%d item_bytes=%d sha256=%x mode=%d compression=%d markers: DP_GET_CLIENT_TABLE45A=%t FORMAT=%t DATABIN=%t",
					frames, record.Direction, item.SID, len(item.Value), sha256.Sum256(item.Value),
					message.Header.Mode, message.Header.Compress,
					bytes.Contains(item.Value, []byte("DP_GET_CLIENT_TABLE45A")),
					bytes.Contains(item.Value, []byte("FORMAT")),
					bytes.Contains(item.Value, []byte("DATABIN")))
				var named []string
				for _, name := range []string{
					"TYPE", "SUBTYPE", "DATE", "TIME", "DESCRIPTION", "TOTALSIZE",
					"PLATTFORM", "DATAASC", "DATABIN", "FORMAT", "PROPS", "PARAMS", "VARS", "RFC_QUEUE",
				} {
					at := bytes.Index(item.Value, []byte(name))
					if at < 0 {
						continue
					}
					end := at + len(name)
					if end+16 <= len(item.Value) && bytes.Equal(item.Value[end:end+6], []byte{3, 1, 3, 2, 0, 8}) {
						width := binary.BigEndian.Uint32(item.Value[end+6 : end+10])
						count := binary.BigEndian.Uint32(item.Value[end+10 : end+14])
						named = append(named, name+"("+strconv.Itoa(int(width))+"x"+strconv.Itoa(int(count))+")")
					} else {
						named = append(named, name)
					}
				}
				t.Logf("native data-provider named fields: %v", named)
				fieldInventory := inventoryDataProviderFields(item.Value)
				t.Logf("generic DataProvider inventory: %+v", fieldInventory.Fields)
				if frames == wantReply+4 {
					for _, field := range fieldInventory.Fields {
						if field.Name == "DATAASC" && !reflect.DeepEqual(field.Actions, []string{"read_wire_region"}) {
							t.Fatal("compressed native DATAASC row incorrectly advertises a decoded read action")
						}
					}
				}
				if frames == wantReply+3 {
					for _, field := range fieldInventory.Fields {
						if field.Name == "FORMAT" && field.Kind == "table" {
							rows, err := readSimpleDataProviderRows(item.Value, field)
							if err != nil || len(rows) != 1 {
								t.Fatalf("reading native FORMAT row: count=%d err=%v", len(rows), err)
							}
							pendingFormatRow = rows[0]
						}
					}
				}
				if frames == wantReply+4 {
					addressLength := int(binary.BigEndian.Uint16(item.Value[43:45]))
					if addressLength < 7 || addressLength > 15 || 45+addressLength > len(item.Value) {
						t.Fatal("native DataProvider frontend address length is invalid")
					}
					generated, err := buildObservedVersionDataProviderReply(
						string(item.Value[45:45+addressLength]), pendingFormatRow)
					if err != nil {
						t.Fatal(err)
					}
					firstDifference := 0
					for firstDifference < len(item.Value) && firstDifference < len(generated) &&
						item.Value[firstDifference] == generated[firstDifference] {
						firstDifference++
					}
					t.Logf("generated DataProvider reply: native_bytes=%d generated_bytes=%d first_difference=%d",
						len(item.Value), len(generated), firstDifference)
				}
				formatAt := bytes.Index(item.Value, []byte("FORMAT"))
				dataAt := bytes.Index(item.Value, []byte("DATAASC"))
				propsAt := bytes.Index(item.Value, []byte("PROPS"))
				if dataAt >= 0 && formatAt > dataAt+23 {
					rowAt := dataAt + len("DATAASC") + 16
					previewEnd := rowAt + 12
					if previewEnd > formatAt {
						previewEnd = formatAt
					}
					t.Logf("native DataProvider DATAASC segment: row_prefix=%x segment_bytes=%d",
						item.Value[rowAt:previewEnd], formatAt-rowAt)
					if frames == wantReply+4 && formatAt-rowAt >= 266 {
						t.Logf("native DataProvider DATAASC row trailer=%x", item.Value[formatAt-12:formatAt])
						generatedStream, err := compressControlLZH(buildObservedGuiVersionDataRows())
						if err != nil {
							t.Fatal(err)
						}
						t.Logf("native DATAASC declared stream bytes=%d first block final=%t; generated bytes=%d first block final=%t",
							binary.BigEndian.Uint32(item.Value[rowAt+8:rowAt+12]),
							item.Value[rowAt+20]&0x20 != 0,
							len(generatedStream), generatedStream[8]&0x20 != 0)
					}
				}
				if formatAt >= 0 && propsAt > formatAt+22 {
					rowAt := formatAt + len("FORMAT") + 16
					previewEnd := rowAt + 8
					if previewEnd > propsAt {
						previewEnd = propsAt
					}
					t.Logf("native DataProvider FORMAT segment: row_prefix=%x segment_bytes=%d sha256=%x",
						item.Value[rowAt:previewEnd], propsAt-rowAt, sha256.Sum256(item.Value[rowAt:propsAt]))
					if frames == wantReply+4 && propsAt-rowAt >= 88 {
						t.Logf("native DataProvider FORMAT row trailer=%x", item.Value[propsAt-6:propsAt])
					}
					if rowAt+4 <= propsAt && bytes.Equal(item.Value[rowAt:rowAt+2], []byte{3, 4}) {
						rowLength := int(binary.BigEndian.Uint16(item.Value[rowAt+2 : rowAt+4]))
						if rowAt+4+rowLength <= propsAt {
							t.Logf("native DataProvider FORMAT row: bytes=%d sha256=%x",
								rowLength, sha256.Sum256(item.Value[rowAt+4:rowAt+4+rowLength]))
						}
					}
				}
				if frames == wantReply+4 && propsAt >= 0 {
					footerAt := propsAt + len("PROPS") + 16
					if footerAt < len(item.Value) {
						t.Logf("native DataProvider PROPS footer=%x", item.Value[footerAt:])
					}
				}
				decoded, err := decodeControlRequest(item.Value)
				if err != nil {
					t.Logf("native data-provider stream decode limitation: %v", err)
				} else {
					t.Logf("native data-provider decoded streams: %v", decoded.streams)
					if frames == wantReply+4 && len(decoded.plainStreams) == 1 && len(decoded.plainStreams[0]) == 4096 {
						if !bytes.Equal(decoded.plainStreams[0], buildObservedGuiVersionDataRows()) {
							t.Fatal("declared GUI version DataProvider rows differ from native GUI")
						}
						for row := 0; row < 4; row++ {
							data := decoded.plainStreams[0][row*1024 : (row+1)*1024]
							var printable []byte
							for _, ch := range data {
								if ch >= 0x20 && ch <= 0x7e {
									printable = append(printable, ch)
								} else {
									printable = append(printable, ' ')
								}
							}
							tokens := strings.Fields(string(printable))
							var safe []string
							for _, token := range tokens {
								if len(token) >= 2 && len(token) <= 50 &&
									!strings.ContainsAny(token, "/\\:") {
									safe = append(safe, token)
								}
								if len(safe) == 12 {
									break
								}
							}
							t.Logf("native DataProvider DATAASC row %d printable tokens=%v", row+1, safe)
							var runs []string
							for at := 0; at < len(data); {
								if data[at] == ' ' {
									at++
									continue
								}
								end := at + 1
								for end < len(data) && data[end] != ' ' {
									end++
								}
								previewEnd := end
								if previewEnd > at+12 {
									previewEnd = at + 12
								}
								runs = append(runs, strconv.Itoa(at)+":"+strconv.Itoa(end-at)+":"+hex.EncodeToString(data[at:previewEnd]))
								at = end
								if len(runs) == 8 {
									break
								}
							}
							t.Logf("native DataProvider DATAASC row %d non-space runs=%v", row+1, runs)
						}
					}
				}
			}
		}
		if frames == wantReply+2 && record.Hex != "" {
			wire, err := hex.DecodeString(record.Hex)
			if err != nil {
				t.Fatal(err)
			}
			message, err := diag.ParseMessage(wire, false)
			if err != nil {
				t.Fatal(err)
			}
			for _, item := range diag.ParseItems(message.Body) {
				if item.Type != diag.ItemAPPL || item.ID != 0x08 || item.SID != 0x01 {
					continue
				}
				reply, err := decodeControlRequest(item.Value)
				if err != nil {
					t.Fatal(err)
				}
				t.Logf("native follow-up reply: frame=%d mode=%d compression=%d params=%d vars=%d export_xml=%t",
					frames, message.Header.Mode, message.Header.Compress,
					len(reply.resultDescriptor)/controlDescriptorRecordBytes,
					len(reply.valuePool)/controlValueRecordBytes,
					bytes.Contains(item.Value, []byte("EXPORT_XML")))
				logicalParams, logicalValues, _, slots, err := buildCallbackLogicalResults(pendingFollowup, afterVersionHandles)
				if err != nil {
					t.Logf("follow-up logical pool limitation: %v", err)
				} else {
					var differentSlots []int
					for slot := 0; slot < len(reply.valuePool)/controlValueRecordBytes; slot++ {
						start := slot * controlValueRecordBytes
						end := start + controlValueRecordBytes
						if !bytes.Equal(logicalValues[start:end], reply.valuePool[start:end]) {
							differentSlots = append(differentSlots, slot+1)
						}
					}
					t.Logf("follow-up generated logical slots=%d params_match=%t differing_vars=%v",
						slots, bytes.Equal(logicalParams, reply.resultDescriptor), differentSlots)
				}
				export, err := extractControlExportXML(item.Value)
				if err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(export, []byte(observedGuiMetricsOnlyXML)) {
					t.Fatal("declared metrics-only frontend profile differs from native follow-up reply")
				}
				decoder := xml.NewDecoder(bytes.NewReader(export))
				decoder.CharsetReader = func(_ string, input io.Reader) (io.Reader, error) { return input, nil }
				var elements []string
				for {
					token, err := decoder.Token()
					if err == io.EOF {
						break
					}
					if err != nil {
						t.Fatal(err)
					}
					if start, ok := token.(xml.StartElement); ok {
						elements = append(elements, start.Name.Local)
					}
				}
				t.Logf("native follow-up EXPORT_XML bytes=%d elements=%v", len(export), elements)
			}
		}
		if frames == wantReply && record.Hex != "" {
			wire, err := hex.DecodeString(record.Hex)
			if err != nil {
				t.Fatal(err)
			}
			message, err := diag.ParseMessage(wire, false)
			if err != nil {
				t.Fatalf("native version reply frame %d: %v", frames, err)
			}
			var nativeItems []string
			var nativeCounter diag.Item
			for _, parsed := range diag.ParseItems(message.Body) {
				if parsed.Type == diag.ItemAPPL && parsed.ID == 0x04 && parsed.SID == 0x26 {
					nativeCounter = parsed
				}
				nativeItems = append(nativeItems, strconv.Itoa(int(parsed.Type))+"/"+
					strconv.Itoa(int(parsed.ID))+"/"+strconv.Itoa(int(parsed.SID))+":"+strconv.Itoa(len(parsed.Value)))
			}
			t.Logf("native reply DIAG items: %v", nativeItems)
			for _, item := range diag.ParseItems(message.Body) {
				if (item.Type != diag.ItemAPPL && item.Type != diag.ItemAPPL4) ||
					item.ID != 0x08 || item.SID != 0x01 {
					continue
				}
				reply, err := decodeControlRequest(item.Value)
				if err != nil {
					t.Fatalf("decoding native version reply frame %d: %v", frames, err)
				}
				t.Logf("native version reply frame %d: direction=%s item_bytes=%d params=%d vars=%d export_xml=%t",
					frames, record.Direction, len(item.Value), len(reply.resultDescriptor)/controlDescriptorRecordBytes,
					len(reply.valuePool)/controlValueRecordBytes, bytes.Contains(item.Value, []byte("EXPORT_XML")))
				export, err := extractControlExportXML(item.Value)
				if err != nil {
					t.Fatal(err)
				}
				decoder := xml.NewDecoder(bytes.NewReader(export))
				decoder.CharsetReader = func(_ string, input io.Reader) (io.Reader, error) { return input, nil }
				elements := []string{}
				for {
					token, err := decoder.Token()
					if err == io.EOF {
						break
					}
					if err != nil {
						t.Fatalf("parsing native version EXPORT_XML: %v", err)
					}
					if start, ok := token.(xml.StartElement); ok {
						elements = append(elements, start.Name.Local)
					}
				}
				t.Logf("native version EXPORT_XML: bytes=%d elements=%v contains_R3TABLE=%t",
					len(export), elements, bytes.Contains(bytes.ToUpper(export), []byte("R3TABLE")))
				if !bytes.Equal(export, []byte(observedGuiVersionXML)) {
					t.Fatal("declared GUI version frontend profile differs from the native reply")
				}
				types, err := inferControlResultTypes(pending.resultDescriptor, pending.verbs)
				if err != nil {
					t.Fatal(err)
				}
				generatedParams, err := buildControlReplyDescriptor(pending.resultDescriptor, types)
				if err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(generatedParams, reply.resultDescriptor) {
					t.Fatal("generated GUI version result descriptor differs from the native reply")
				}
				versionResults, err := buildGuiVersionStatusResults(pending, types)
				if err != nil || len(versionResults) != 1 {
					t.Fatalf("generated GUI version status is invalid: count=%d err=%v", len(versionResults), err)
				}
				for slot, generated := range versionResults {
					if !bytes.Equal(generated, reply.valuePool[slot*controlValueRecordBytes:(slot+1)*controlValueRecordBytes]) {
						t.Fatal("generated GUI version return status differs from the native reply")
					}
				}
				logicalParams, logicalValues, nextHandles, logicalSlots, err := buildCallbackLogicalResults(pending, newControlHandleState())
				if err != nil {
					t.Fatalf("building complete GUI version logical results: %v", err)
				}
				afterVersionHandles = nextHandles
				if !bytes.Equal(logicalParams, reply.resultDescriptor) {
					t.Fatal("complete logical result descriptor differs from native GUI")
				}
				var differentSlots []int
				for slot := 0; slot < len(reply.valuePool)/controlValueRecordBytes; slot++ {
					start := slot * controlValueRecordBytes
					end := start + controlValueRecordBytes
					if !bytes.Equal(logicalValues[start:end], reply.valuePool[start:end]) {
						differentSlots = append(differentSlots, slot+1)
					}
				}
				t.Logf("generated logical slots=%d; VARS records differing from native=%v", logicalSlots, differentSlots)
				paramsCompressed, err := compressControlLZH(logicalParams)
				if err != nil {
					t.Fatal(err)
				}
				valuesCompressed, err := compressControlLZH(logicalValues)
				if err != nil {
					t.Fatal(err)
				}
				generatedValue, err := buildControlReplyWithExportXML("127.0.0.1", []byte(observedGuiVersionXML),
					append(paramsCompressed, 0, 0), append(valuesCompressed, 0, 0), pending.tables)
				if err != nil {
					t.Fatal(err)
				}
				t.Logf("native and generated reply item sizes: %d and %d", len(item.Value), len(generatedValue))
				for _, name := range []string{"EXPORT_XML", "PARAMS", "VARS"} {
					t.Logf("%s offsets: native=%d generated=%d", name,
						bytes.Index(item.Value, []byte(name)), bytes.Index(generatedValue, []byte(name)))
				}
				for _, table := range []struct {
					name      string
					generated []byte
				}{{"PARAMS", paramsCompressed}, {"VARS", valuesCompressed}} {
					nativeStream, err := extractControlCompressedTable(item.Value, table.name)
					if err != nil {
						t.Fatal(err)
					}
					t.Logf("%s compressed stream bytes: native=%d generated=%d equal=%t", table.name,
						len(nativeStream), len(table.generated), bytes.Equal(nativeStream, table.generated))
				}
				firstDifference := 0
				for firstDifference < len(item.Value) && firstDifference < len(generatedValue) &&
					item.Value[firstDifference] == generatedValue[firstDifference] {
					firstDifference++
				}
				t.Logf("first reply item byte difference at offset %d", firstDifference)
				if pendingCounter.Type == diag.ItemAPPL {
					generatedFrame, err := buildControlReplyFrameWithExportXML(pendingCounter, "127.0.0.1",
						[]byte(observedGuiVersionXML), append(paramsCompressed, 0, 0),
						append(valuesCompressed, 0, 0), pending.tables)
					if err != nil {
						t.Fatal(err)
					}
					generatedMessage, err := diag.ParseMessage(generatedFrame, false)
					if err != nil {
						t.Fatal(err)
					}
					var generatedItems []string
					for _, parsed := range diag.ParseItems(generatedMessage.Body) {
						generatedItems = append(generatedItems, strconv.Itoa(int(parsed.Type))+"/"+
							strconv.Itoa(int(parsed.ID))+"/"+strconv.Itoa(int(parsed.SID))+":"+strconv.Itoa(len(parsed.Value)))
					}
					t.Logf("generated reply DIAG items: %v", generatedItems)
					t.Logf("native reply counter matches request=%t; DIAG header matches generated=%t",
						bytes.Equal(nativeCounter.Value, pendingCounter.Value),
						reflect.DeepEqual(message.Header, generatedMessage.Header))
					t.Logf("native DIAG header: %s; generated DIAG header: %s",
						message.Header.String(), generatedMessage.Header.String())
					addressLength := int(binary.BigEndian.Uint16(item.Value[43:45]))
					if addressLength < 7 || addressLength > 15 || 45+addressLength > len(item.Value) {
						t.Fatal("native frontend identity address has an invalid length")
					}
					generatedWithNativeLength, err := buildControlReplyWithExportXML(
						string(item.Value[45:45+addressLength]), []byte(observedGuiVersionXML),
						append(paramsCompressed, 0, 0), append(valuesCompressed, 0, 0), pending.tables)
					if err != nil {
						t.Fatal(err)
					}
					firstWithNativeAddress := 0
					for firstWithNativeAddress < len(item.Value) &&
						firstWithNativeAddress < len(generatedWithNativeLength) &&
						item.Value[firstWithNativeAddress] == generatedWithNativeLength[firstWithNativeAddress] {
						firstWithNativeAddress++
					}
					t.Logf("native-address generated item: length=%d first difference=%d",
						len(generatedWithNativeLength), firstWithNativeAddress)
				}
				t.Log("declared EXPORT_XML, result descriptor, and GetGuiVersion status match native GUI")
				for off := 0; off+controlDescriptorRecordBytes <= len(reply.resultDescriptor); off += controlDescriptorRecordBytes {
					fields := strings.Fields(string(reply.resultDescriptor[off : off+controlDescriptorRecordBytes]))
					if len(fields) < 4 || fields[0] != "9" || fields[2] != "_RESULT" {
						continue
					}
					slot, err := strconv.Atoi(fields[3])
					if err != nil || slot < 1 || slot*controlValueRecordBytes > len(reply.valuePool) {
						t.Fatal("native GetGuiVersion result slot is invalid")
					}
					record := reply.valuePool[(slot-1)*controlValueRecordBytes : slot*controlValueRecordBytes]
					value := strings.TrimSpace(string(record[32:]))
					if len(value) > 40 {
						value = "<long value omitted>"
					}
					t.Logf("native GetGuiVersion result: wire_type=%s value=%q marker=%q",
						fields[1], value, strings.TrimSpace(string(record[:32])))
				}
			}
		}
		if record.Hex == "" || (record.Direction != "sap_to_gui" && record.Dir != "S->C") {
			continue
		}
		wire, err := hex.DecodeString(record.Hex)
		if err != nil {
			t.Fatal(err)
		}
		message, err := diag.ParseMessage(wire, false)
		if err != nil {
			continue // NI control or unsupported frame, not native result evidence
		}
		var requestCounter diag.Item
		for _, parsed := range diag.ParseItems(message.Body) {
			if parsed.Type == diag.ItemAPPL && parsed.ID == 0x04 && parsed.SID == 0x26 {
				requestCounter = parsed
			}
		}
		for _, item := range diag.ParseItems(message.Body) {
			if (item.Type != diag.ItemAPPL && item.Type != diag.ItemAPPL4) ||
				item.ID != 0x08 || item.SID != 0x00 {
				continue
			}
			request, err := decodeControlRequest(item.Value)
			if err != nil {
				continue
			}
			if frames == wantReply+1 {
				pendingFollowup = request
				var nextVerbs []string
				for _, verb := range request.verbs {
					nextVerbs = append(nextVerbs, verb.Name)
				}
				t.Logf("native callback after GetGuiVersion: frame=%d verbs=%v", frames, nextVerbs)
			}
			for i, verb := range request.verbs {
				if verb.Name == "GetGuiVersion" {
					found++
					wantReply = frames + 1
					pending = request
					pendingCounter = requestCounter
					t.Logf("native frame %d has GetGuiVersion at verb %d of %d", frames, i+1, len(request.verbs))
				}
			}
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	if found == 0 {
		t.Skipf("no GetGuiVersion request in %d native frames", frames)
	}
}
