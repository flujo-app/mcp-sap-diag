package main

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/oisee/open-diag-go/pkg/diag"
)

// This optional local gate reads the protected native capture through stdin.
// It reports only descriptors and fingerprints, never the raw DIAG records.
func TestNativeA4HGridFollowupFromStdin(t *testing.T) {
	if os.Getenv("SAP_DIAG_NATIVE_STDIN") != "1" || os.Getenv("SAP_DIAG_NATIVE_FRAME") != "28" {
		t.Skip("set SAP_DIAG_NATIVE_FRAME=28 and stream the protected direct GUI capture")
	}
	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 1<<16), 64<<20)
	var request controlRequest
	for frame := 1; scanner.Scan(); {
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
		if frame != 28 && frame != 29 {
			frame++
			continue
		}
		payload, err := hex.DecodeString(record.Hex)
		if err != nil {
			t.Fatal(err)
		}
		message, err := diag.ParseMessage(payload, false)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, item := range diag.ParseItems(message.Body) {
			if item.ID != 8 || item.SID != byte(frame-28) {
				continue
			}
			found = true
			current, err := decodeControlRequest(item.Value)
			if err != nil {
				t.Fatal(err)
			}
			if frame == 28 {
				if record.Direction != "sap_to_gui" || len(current.verbs) != 17 {
					t.Fatal("native follow-up request has unexpected direction or verb count")
				}
				request = current
				for offset := 0; offset < len(request.resultDescriptor); offset += controlDescriptorRecordBytes {
					row := strings.Fields(string(request.resultDescriptor[offset : offset+controlDescriptorRecordBytes]))
					if len(row) >= 4 && strings.HasPrefix(row[2], "_RESULT") {
						t.Logf("result descriptor %d request=%v", offset/controlDescriptorRecordBytes, row)
					}
				}
				break
			}
			if record.Direction != "gui_to_sap" || len(current.resultDescriptor) != len(request.resultDescriptor) ||
				len(current.valuePool) != len(request.valuePool) {
				t.Fatal("native follow-up reply has unexpected direction or table sizes")
			}
			resultTypes, err := inferControlResultTypes(request.resultDescriptor, request.verbs)
			if err != nil {
				t.Fatal(err)
			}
			currentCellResults, err := buildCurrentCellRowResults(request, resultTypes, 1)
			if err != nil || len(currentCellResults) != 2 {
				t.Fatalf("native follow-up has no two modeled current-cell results: %v", err)
			}
			for slot, expected := range currentCellResults {
				actual := current.valuePool[slot*controlValueRecordBytes : (slot+1)*controlValueRecordBytes]
				if !bytes.Equal(expected, actual) {
					t.Fatalf("native current-cell result slot %d differs from selected row", slot+1)
				}
			}
			for offset := 0; offset < len(request.resultDescriptor); offset += controlDescriptorRecordBytes {
				original := strings.Fields(string(request.resultDescriptor[offset : offset+controlDescriptorRecordBytes]))
				if len(original) < 4 || !strings.HasPrefix(original[2], "_RESULT") {
					continue
				}
				slot, err := strconv.Atoi(original[3])
				if err != nil || slot < 1 || slot*controlValueRecordBytes > len(current.valuePool) {
					t.Fatalf("native result descriptor %d has invalid VARS slot", offset/controlDescriptorRecordBytes)
				}
				response := strings.Fields(string(current.resultDescriptor[offset : offset+controlDescriptorRecordBytes]))
				before := request.valuePool[(slot-1)*controlValueRecordBytes : slot*controlValueRecordBytes]
				after := current.valuePool[(slot-1)*controlValueRecordBytes : slot*controlValueRecordBytes]
				value := bytes.TrimSpace(after[32:])
				shown := ""
				if len(value) < 20 && regexp.MustCompile(`^[0-9]+$`).Match(value) {
					shown = string(value)
				}
				if original[0] == "16" || original[0] == "17" {
					shown = fmt.Sprintf("hex:%x", value)
				}
				if original[0] == "2" || original[0] == "4" || original[0] == "8" || original[0] == "10" {
					shown = string(value)
				}
				digest := sha256.Sum256(value)
				t.Logf("result descriptor %d reply=%v slot=%d marker=%q bytes=%d sha256=%x numeric=%q changed=%t", offset/controlDescriptorRecordBytes,
					response, slot, strings.TrimSpace(string(after[:32])), len(value), digest[:6], shown, !bytes.Equal(before, after))
			}
			exportXML, err := extractControlExportXML(item.Value)
			if err != nil {
				t.Fatal(err)
			}
			tokens, err := callbackXMLTokens(exportXML)
			if err != nil {
				t.Fatal(err)
			}
			generatedXML, err := buildObservedGridFollowupXML(directA4HGridDataProfile)
			if err != nil {
				t.Fatal(err)
			}
			generatedTokens, err := callbackXMLTokens(generatedXML)
			if err != nil || len(generatedTokens) != len(tokens) {
				t.Fatalf("generated grid follow-up XML differs in shape: %v", err)
			}
			for i := range tokens {
				if tokens[i] != generatedTokens[i] {
					t.Fatalf("generated grid follow-up XML differs at token %d", i)
				}
			}
			t.Logf("native follow-up XML has %d semantic tokens", len(tokens))
			decoder := xml.NewDecoder(bytes.NewReader(exportXML[bytes.Index(exportXML, []byte("<DATAMANAGER")):]))
			for {
				token, tokenErr := decoder.Token()
				if tokenErr == io.EOF {
					break
				}
				if tokenErr != nil {
					t.Fatal(tokenErr)
				}
				start, ok := token.(xml.StartElement)
				if !ok {
					continue
				}
				attrs := make([]string, 0, len(start.Attr))
				for _, attr := range start.Attr {
					switch attr.Name.Local {
					case "HANDLE", "SHELLID", "NAME", "FVCID", "FVRID", "FVRIDS", "IDX", "OP", "id":
						attrs = append(attrs, attr.Name.Local+"="+attr.Value)
					default:
						attrs = append(attrs, attr.Name.Local+"=<hidden>")
					}
				}
				t.Logf("native follow-up XML element %s attrs=%v", start.Name.Local, attrs)
			}
			return
		}
		if !found {
			t.Fatal(fmt.Sprintf("native frame %d has no RFC_TR.%02d", frame, frame-28))
		}
		frame++
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	t.Fatal("native capture ended before grid follow-up reply")
}
