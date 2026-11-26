package main

import (
	"bufio"
	"bytes"
	"compress/flate"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/oisee/open-diag-go/pkg/diag"
)

func callbackXMLTokens(value []byte) ([]string, error) {
	at := bytes.Index(value, []byte("<DATAMANAGER"))
	if at < 0 {
		return nil, fmt.Errorf("EXPORT_XML lacks DATAMANAGER")
	}
	decoder := xml.NewDecoder(bytes.NewReader(value[at:]))
	var tokens []string
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			return tokens, nil
		}
		if err != nil {
			return nil, err
		}
		switch node := token.(type) {
		case xml.StartElement:
			attrs := make([]string, 0, len(node.Attr))
			for _, attr := range node.Attr {
				digest := sha256.Sum256([]byte(attr.Value))
				attrs = append(attrs, fmt.Sprintf("%s:%d:%x", attr.Name.Local, len(attr.Value), digest[:4]))
			}
			sort.Strings(attrs)
			tokens = append(tokens, "<"+node.Name.Local+" "+strings.Join(attrs, " ")+">")
		case xml.EndElement:
			tokens = append(tokens, "</"+node.Name.Local+">")
		case xml.CharData:
			if len(bytes.TrimSpace(node)) > 0 {
				return nil, fmt.Errorf("EXPORT_XML has non-whitespace character data")
			}
		}
	}
}

func clientFormatCompressionShape(stream []byte) (int, int, int, error) {
	if len(stream) < 9 {
		return 0, 0, 0, fmt.Errorf("short client-table compressed stream")
	}
	body := stream[8:]
	shift := uint(2 + body[0]&3)
	shifted := make([]byte, len(body))
	for i := range body {
		shifted[i] = body[i] >> shift
		if i+1 < len(body) {
			shifted[i] |= body[i+1] << (8 - shift)
		}
	}
	reader := bytes.NewReader(shifted)
	zr := flate.NewReader(reader)
	_, err := io.Copy(io.Discard, zr)
	_ = zr.Close()
	return len(stream), len(shifted) - reader.Len(), len(bytes.TrimRight(body, "\x00")), err
}

// The optional local gate consumes a DPAPI-decrypted native capture through
// stdin. No native frame is checked into the repository or written by the test.
func TestNativeA4HCallbackGridFromStdin(t *testing.T) {
	if os.Getenv("SAP_DIAG_NATIVE_STDIN") != "1" {
		t.Skip("set SAP_DIAG_NATIVE_STDIN and pipe a protected native capture through the local trace checker")
	}
	target, err := strconv.Atoi(os.Getenv("SAP_DIAG_NATIVE_FRAME"))
	if err != nil || target < 1 {
		t.Fatal("SAP_DIAG_NATIVE_FRAME must be a positive hex-frame index")
	}
	if target == 28 || target == 30 || target == 32 {
		t.Skip("later grid callbacks are checked by their own native trace tests")
	}
	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 1<<16), 64<<20)
	frame := 0
	clientRequestFrame, clientReplyFrame := 0, 0
	switch target {
	case 24:
		clientRequestFrame, clientReplyFrame = 26, 27
	case 184:
		clientRequestFrame, clientReplyFrame = 194, 195
	}
	var pendingRequest *controlRequest
	var nativeGrid *decodedCallbackGrid
	var clientFormat []byte
	var nativeGridReplySeen bool
	for scanner.Scan() {
		var record struct {
			Direction string `json:"direction"`
			Hex       string `json:"hex"`
		}
		if err := json.Unmarshal(scanner.Bytes(), &record); err != nil {
			t.Fatal(err)
		}
		if record.Hex == "" {
			continue
		}
		frame++
		if frame == clientRequestFrame {
			if record.Direction != "sap_to_gui" {
				t.Fatal("native client-table request is not server-to-GUI")
			}
			wire, err := hex.DecodeString(record.Hex)
			if err != nil {
				t.Fatal(err)
			}
			message, err := diag.ParseMessage(wire, false)
			if err != nil {
				t.Fatal(err)
			}
			for _, item := range diag.ParseItems(message.Body) {
				if item.ID != 0x08 || item.SID != 0x00 {
					continue
				}
				request, err := decodeControlRequest(item.Value)
				if err != nil || len(request.plainStreams) != 1 || len(request.plainStreams[0]) != 320 {
					t.Fatal("native client-table request has no 320-byte FORMAT source")
				}
				clientFormat = request.plainStreams[0]
				break
			}
			if clientFormat == nil {
				t.Fatal("native frame has no client-table RFC_TR.00")
			}
			continue
		}
		if frame == clientReplyFrame {
			if record.Direction != "gui_to_sap" || nativeGrid == nil || clientFormat == nil {
				t.Fatal("native client-table reply lacks its request or grid")
			}
			wire, err := hex.DecodeString(record.Hex)
			if err != nil {
				t.Fatal(err)
			}
			message, err := diag.ParseMessage(wire, false)
			if err != nil {
				t.Fatal(err)
			}
			for _, item := range diag.ParseItems(message.Body) {
				if item.ID != 0x08 || item.SID != 0x01 {
					continue
				}
				address := regexp.MustCompile(`[0-9]{1,3}(?:\.[0-9]{1,3}){3}`).Find(item.Value)
				if len(address) == 0 {
					t.Fatal("native client-table reply has no frontend address")
				}
				profile := directA4HGridDataProfile
				if target == 184 {
					profile.ColumnC2 = []int{10, 18, 30, 26, 45}
					profile.ClientTableFooterCode = 0x5440
				}
				generated, err := buildClientTableReply(string(address), clientFormat,
					*nativeGrid, profile)
				if err != nil {
					t.Fatal(err)
				}
				marker := []byte{0x03, 0x05, 0x00, 0xfa, 0x7b, 0x02, 0x9c, 0xea}
				generatedAt := bytes.Index(generated, marker)
				observedAt := bytes.Index(item.Value, marker)
				observedDecoded, observedDecodeErr := decodeControlRequest(item.Value)
				if observedDecodeErr != nil || len(observedDecoded.plainStreams) != 1 {
					t.Fatalf("native client-table FORMAT cannot be decoded: %v", observedDecodeErr)
				}
				if !bytes.Equal(observedDecoded.plainStreams[0], clientFormat) {
					t.Fatalf("native client-table FORMAT differs from request: request length %d, reply length %d, request sha256 %x, reply sha256 %x", len(clientFormat), len(observedDecoded.plainStreams[0]), sha256.Sum256(clientFormat), sha256.Sum256(observedDecoded.plainStreams[0]))
				}
				if generatedAt >= 0 && observedAt >= 0 {
					for _, candidate := range [][]byte{item.Value[observedAt+4:], generated[generatedAt+4:]} {
						body := candidate[16]
						shift := 2 + body&3
						if body>>shift&1 != 1 {
							t.Fatal("client-table FORMAT does not start with a final DEFLATE block")
						}
					}
					for label, candidate := range map[string][]byte{"native": item.Value[observedAt+12 : observedAt+12+int(binary.BigEndian.Uint32(item.Value[observedAt+8:observedAt+12]))], "generated": generated[generatedAt+12 : generatedAt+12+int(binary.BigEndian.Uint32(generated[generatedAt+8:generatedAt+12]))]} {
						length, consumed, nonzero, shapeErr := clientFormatCompressionShape(candidate)
						if shapeErr != nil || length-8-nonzero != 10 {
							t.Fatalf("client-table %s FORMAT has unsupported compression padding: length=%d nonzero body=%d error=%v", label, length, nonzero, shapeErr)
						}
						t.Logf("client-table %s FORMAT compressed length=%d deflate consumed=%d nonzero body=%d shape error=%v", label, length, consumed, nonzero, shapeErr)
					}
				}
				if len(generated) != len(item.Value) || generatedAt < 0 || generatedAt != observedAt ||
					!bytes.Equal(generated[:generatedAt], item.Value[:observedAt]) ||
					!bytes.Equal(generated[generatedAt+254:], item.Value[observedAt+254:]) {
					first := 0
					for first < len(generated) && first < len(item.Value) && generated[first] == item.Value[first] {
						first++
					}
					prefixEqual := generatedAt >= 0 && observedAt >= 0 && bytes.Equal(generated[:generatedAt], item.Value[:observedAt])
					suffixEqual := generatedAt >= 0 && observedAt >= 0 && bytes.Equal(generated[generatedAt+254:], item.Value[observedAt+254:])
					t.Fatalf("native client-table reply framing differs outside FORMAT: lengths %d/%d, row starts %d/%d, prefix=%t suffix=%t first byte %d (generated %02x, observed %02x)",
						len(generated), len(item.Value), generatedAt, observedAt, prefixEqual, suffixEqual, first,
						generated[min(first, len(generated)-1)], item.Value[min(first, len(item.Value)-1)])
				}
				decoded, err := decodeControlRequest(generated)
				if err != nil || len(decoded.plainStreams) != 1 || !bytes.Equal(decoded.plainStreams[0], clientFormat) {
					t.Fatal("generated client-table FORMAT stream does not round-trip to the native request data")
				}
				t.Logf("native frame %d: client-table scalar, catalog, and footer framing match; FORMAT data round-trips", frame)
				return
			}
			t.Fatal("native frame has no client-table RFC_TR.01")
		}
		if frame == target+1 {
			if pendingRequest == nil || record.Direction != "gui_to_sap" {
				t.Fatalf("native frame %d is not the matching frontend reply", frame)
			}
			payload, err := hex.DecodeString(record.Hex)
			if err != nil {
				t.Fatal(err)
			}
			message, err := diag.ParseMessage(payload, false)
			if err != nil {
				t.Fatal(err)
			}
			for _, item := range diag.ParseItems(message.Body) {
				if (item.Type != diag.ItemAPPL && item.Type != diag.ItemAPPL4) ||
					item.ID != 0x08 || item.SID != 0x01 {
					continue
				}
				reply, err := decodeControlRequest(item.Value)
				if err != nil {
					t.Fatal(err)
				}
				resultTypes, err := inferControlResultTypes(pendingRequest.resultDescriptor, pendingRequest.verbs)
				if err != nil {
					t.Fatal(err)
				}
				derived, err := buildSaveDataToURLResults(*pendingRequest, resultTypes)
				if err != nil {
					t.Fatal(err)
				}
				if len(derived) == 0 || len(reply.valuePool) != len(pendingRequest.valuePool) {
					t.Fatalf("native frame %d has no comparable SaveDataToUrl result pool", frame)
				}
				for slot, expected := range derived {
					actual := reply.valuePool[slot*controlValueRecordBytes : (slot+1)*controlValueRecordBytes]
					if !bytes.Equal(expected, actual) {
						first := 0
						for first < len(expected) && expected[first] == actual[first] {
							first++
						}
						t.Fatalf("native frame %d SaveDataToUrl result slot %d differs from its #3 URL at byte %d (expected marker %q, actual marker %q, value lengths %d/%d)",
							frame, slot+1, first, strings.TrimSpace(string(expected[:32])), strings.TrimSpace(string(actual[:32])),
							len(bytes.TrimSpace(expected[32:])), len(bytes.TrimSpace(actual[32:])))
					}
				}
				rowHeight, err := buildSetRowHeightResults(*pendingRequest, resultTypes)
				if err != nil {
					t.Fatal(err)
				}
				if len(rowHeight) == 0 {
					t.Fatalf("native frame %d has no SetRowHeight result to compare", frame)
				}
				for slot, expected := range rowHeight {
					actual := reply.valuePool[slot*controlValueRecordBytes : (slot+1)*controlValueRecordBytes]
					if !bytes.Equal(expected, actual) {
						t.Fatalf("native frame %d SetRowHeight result slot %d differs from observed zero", frame, slot+1)
					}
				}
				if target == 24 {
					grids, err := decodeCallbackGrids(*pendingRequest)
					if err != nil || len(grids) != 1 {
						t.Fatal("native direct request has no decoded grid for XML comparison")
					}
					generatedXML, err := buildObservedGridDataXML(grids[0], directA4HGridDataProfile)
					if err != nil {
						t.Fatal(err)
					}
					observedXML, err := extractControlExportXML(item.Value)
					if err != nil {
						t.Fatal(err)
					}
					generatedTokens, err := callbackXMLTokens(generatedXML)
					if err != nil {
						t.Fatal(err)
					}
					observedTokens, err := callbackXMLTokens(observedXML)
					if err != nil {
						t.Fatal(err)
					}
					mismatch := -1
					for index := 0; index < len(generatedTokens) && index < len(observedTokens); index++ {
						if generatedTokens[index] != observedTokens[index] {
							mismatch = index
							break
						}
					}
					if mismatch < 0 && len(generatedTokens) != len(observedTokens) {
						mismatch = min(len(generatedTokens), len(observedTokens))
					}
					if mismatch >= 0 {
						var generated, observed string
						if mismatch < len(generatedTokens) {
							generated = generatedTokens[mismatch]
						}
						if mismatch < len(observedTokens) {
							observed = observedTokens[mismatch]
						}
						t.Fatalf("native direct XML mismatch at token %d/%d: generated %s, observed %s", mismatch, len(generatedTokens), generated, observed)
					} else {
						t.Logf("native direct XML matches generated XML semantically (%d tokens)", len(generatedTokens))
					}
				}
				t.Logf("native frame %d: %d SaveDataToUrl result slots match the #3 URLs byte for byte", frame, len(derived))
				t.Logf("native frame %d: %d SetRowHeight result slots match zero byte for byte", frame, len(rowHeight))
				if clientReplyFrame > 0 {
					nativeGridReplySeen = true
					continue
				}
				return
			}
			if nativeGridReplySeen {
				continue
			}
			t.Fatalf("native frame %d has no RFC_TR.01 reply", frame)
		}
		if frame != target {
			continue
		}
		if record.Direction != "sap_to_gui" {
			t.Fatalf("native frame %d is not server-to-GUI traffic", target)
		}
		payload, err := hex.DecodeString(record.Hex)
		if err != nil {
			t.Fatal(err)
		}
		message, err := diag.ParseMessage(payload, false)
		if err != nil {
			t.Fatal(err)
		}
		for _, item := range diag.ParseItems(message.Body) {
			if (item.Type != diag.ItemAPPL && item.Type != diag.ItemAPPL4) ||
				item.ID != 0x08 || item.SID != 0x00 {
				continue
			}
			request, err := decodeControlRequest(item.Value)
			if err != nil {
				t.Fatal(err)
			}
			objects, err := parseCallbackQueueObjects(request)
			if err != nil {
				t.Fatal(err)
			}
			rows := 0
			if len(objects) != 12 {
				t.Fatalf("native frame %d has %d queue objects, expected twelve", target, len(objects))
			}
			for _, object := range objects {
				rows += object.info.RowCount
				if object.info.SAPR3ReferenceCount != 1 || len(object.info.ReferencedBy) != 1 ||
					object.info.ReferencedBy[0].Verb != "SetDataFromUrl" ||
					object.info.ReferencedBy[0].Parameter != "#3" {
					t.Fatalf("native frame %d has an unlinked or ambiguous queue object", target)
				}
			}
			if rows != 34 {
				t.Fatalf("native frame %d has %d queue rows, expected 34", target, rows)
			}
			grids, err := decodeCallbackGrids(request)
			if err != nil {
				t.Fatal(err)
			}
			if len(grids) != 1 {
				t.Fatalf("native frame %d decoded %d grids, expected one", target, len(grids))
			}
			grid := grids[0]
			if grid.summary.CatalogRecordBytes != 904 || grid.summary.CellSlotBytes != 448 ||
				grid.summary.CompleteRows != 136 || grid.summary.TotalRows != 137 ||
				grid.summary.PartialTrailingCells != 2 || len(grid.summary.Columns) != 5 ||
				grid.summary.Columns[0].Name != "NAME" || grid.summary.Columns[4].Name != "DESCR" ||
				grid.rows[0].Cells[0].Text != "Autostart" || grid.rows[0].Cells[2].Text != "0" ||
				grid.rows[1].Cells[0].Text != "CPU_CORES" || grid.rows[1].Cells[2].Text != "8" ||
				grid.rows[2].Cells[0].Text != "DIR_ATRA" ||
				grid.rows[2].Cells[1].Text != grid.rows[2].Cells[2].Text ||
				grid.rows[136].Complete || !grid.rows[136].Cells[4].Missing {
				t.Fatalf("native frame %d grid geometry or known cells differ from the GUI trace", target)
			}
			unsupported := 0
			for index, row := range grid.rows {
				if row.RowNumber != index+1 || row.Complete != (index < 136) || len(row.Cells) != 5 {
					t.Fatalf("native frame %d grid row %d has inconsistent order or completeness", target, index)
				}
				for _, cell := range row.Cells {
					if !cell.Missing && !cell.TextSupported {
						unsupported++
					}
				}
			}
			t.Logf("native frame %d: 137 ordered rows, %d cells need raw-text fallback", target, unsupported)
			t.Logf("native frame %d: catalog object %d, data object %d", target,
				grid.summary.CatalogQueueObject, grid.summary.DataQueueObject)
			pendingRequest = &request
			nativeGrid = &grid
			continue
		}
		if pendingRequest == nil {
			t.Fatalf("native frame %d has no RFC_TR.00 request", target)
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	t.Fatalf("native capture ended before hex frame %d", target)
}
