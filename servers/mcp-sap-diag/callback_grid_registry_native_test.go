package main

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"io"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/oisee/open-diag-go/pkg/diag"
)

// This optional local test reports compact metadata from the protected GUI
// capture. It never writes or logs the raw registry keys or string values.
func TestNativeA4HGridRegistryFromStdin(t *testing.T) {
	if os.Getenv("SAP_DIAG_NATIVE_STDIN") != "1" {
		t.Skip("protected native trace is unavailable")
	}
	target, err := strconv.Atoi(os.Getenv("SAP_DIAG_NATIVE_FRAME"))
	if err != nil || (target != 30 && target != 32) {
		t.Skip("set SAP_DIAG_NATIVE_FRAME to 30 or 32")
	}
	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 1<<16), 64<<20)
	var request controlRequest
	frame := 0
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
		if frame != target && frame != target+1 {
			continue
		}
		wire, err := hex.DecodeString(record.Hex)
		if err != nil {
			t.Fatal(err)
		}
		message, err := diag.ParseMessage(wire, false)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, item := range diag.ParseItems(message.Body) {
			if item.ID != 8 || item.SID != byte(frame-target) {
				continue
			}
			found = true
			current, err := decodeControlRequest(item.Value)
			if err != nil {
				t.Fatal(err)
			}
			if frame == target {
				if record.Direction != "sap_to_gui" {
					t.Fatal("native registry request direction differs")
				}
				request = current
				t.Logf("native frame %d: verbs=%d descriptors=%d values=%d", target, len(request.verbs),
					len(request.resultDescriptor)/controlDescriptorRecordBytes, len(request.valuePool)/controlValueRecordBytes)
				for index, verb := range request.verbs {
					t.Logf("verb %d: %s", index, verb.Name)
				}
				for offset := 0; offset < len(request.resultDescriptor); offset += controlDescriptorRecordBytes {
					fields := strings.Fields(string(request.resultDescriptor[offset : offset+controlDescriptorRecordBytes]))
					if len(fields) < 4 {
						continue
					}
					slot, err := strconv.Atoi(fields[3])
					if err != nil || slot < 1 || slot*controlValueRecordBytes > len(request.valuePool) {
						t.Fatal("native registry descriptor has invalid VARS slot")
					}
					value := bytes.TrimSpace(request.valuePool[(slot-1)*controlValueRecordBytes+32 : slot*controlValueRecordBytes])
					digest := sha256.Sum256(value)
					category := ""
					if fields[2] == "#2" {
						for _, word := range []string{"Excel", "Word", "SAP"} {
							if bytes.Contains(value, []byte(word)) {
								category += word + " "
							}
						keyTail := string(value)
						if at := strings.LastIndexByte(keyTail, '\\'); at >= 0 {
							keyTail = keyTail[at+1:]
						}
						if len(keyTail) > 0 && len(keyTail) < 40 &&
							!strings.ContainsAny(keyTail, ":/\r\n") &&
							!strings.Contains(strings.ToLower(keyTail), "pass") {
							category += " tail=" + keyTail
						}
						}
					}
					t.Logf("descriptor %d: group=%s name=%s slot=%d input_length=%d input_sha256=%x category=%q", offset/controlDescriptorRecordBytes,
						fields[0], fields[2], slot, len(value), digest[:6], strings.TrimSpace(category))
				}
				break
			}
			if record.Direction != "gui_to_sap" || len(current.valuePool) != len(request.valuePool) {
				t.Fatal("native registry reply direction or VARS size differs")
			}
			var extra map[int][]byte
			if target == 30 {
				types, err := inferControlResultTypes(request.resultDescriptor, request.verbs)
				if err != nil {
					t.Fatal(err)
				}
				extra, err = observedA4HRegistryResults(request, types)
				if err != nil || len(extra) != 4 {
					t.Fatalf("native registry profile has no four modeled results: %v", err)
				}
			}
			paramsPlain, valuesPlain, _, slots, err := buildCallbackLogicalResults(request, newControlHandleState(), extra)
			if err != nil || slots != len(extra) {
				t.Fatalf("generated native registry logical result pool failed: %v", err)
			}
			if !bytes.Equal(paramsPlain, current.resultDescriptor) || !bytes.Equal(valuesPlain, current.valuePool) {
				t.Fatalf("generated frame %d PARAMS/VARS differs from native reply: params=%t values=%t", target+1,
					bytes.Equal(paramsPlain, current.resultDescriptor), bytes.Equal(valuesPlain, current.valuePool))
			}
			for offset := 0; offset < len(request.resultDescriptor); offset += controlDescriptorRecordBytes {
				fields := strings.Fields(string(request.resultDescriptor[offset : offset+controlDescriptorRecordBytes]))
				if len(fields) < 4 || !strings.HasPrefix(fields[2], "_RESULT") {
					continue
				}
				slot, _ := strconv.Atoi(fields[3])
				out := current.valuePool[(slot-1)*controlValueRecordBytes : slot*controlValueRecordBytes]
				value := bytes.TrimSpace(out[32:])
				response := strings.Fields(string(current.resultDescriptor[offset : offset+controlDescriptorRecordBytes]))
				digest := sha256.Sum256(value)
				shown := ""
				if len(value) <= 20 && bytes.IndexFunc(value, func(r rune) bool { return r < '0' || r > '9' }) < 0 {
					shown = string(value)
				}
				if shown == "" && len(value) <= 40 && bytes.HasPrefix(value, []byte("000000000")) {
					candidate := string(value[9:])
					lower := strings.ToLower(candidate)
					if !strings.Contains(lower, "pass") && !strings.Contains(lower, "secret") &&
						!strings.Contains(lower, "token") && !strings.ContainsAny(candidate, "\\:\r\n") {
						shown = "suffix:" + candidate
					}
				}
				t.Logf("result descriptor %d: reply=%v slot=%d marker=%q length=%d sha256=%x digits=%q", offset/controlDescriptorRecordBytes,
					response, slot, strings.TrimSpace(string(out[:32])), len(value), digest[:6], shown)
			}
			exportXML, err := extractControlExportXML(item.Value)
			if err != nil {
				t.Fatal(err)
			}
			tokens, err := callbackXMLTokens(exportXML)
			if err != nil {
				t.Fatal(err)
			}
			generatedXML, err := buildObservedGridNoChangeXML(directA4HGridDataProfile)
			if err != nil {
				t.Fatal(err)
			}
			generatedTokens, err := callbackXMLTokens(generatedXML)
			if err != nil || len(generatedTokens) != len(tokens) {
				t.Fatalf("generated frame %d XML differs in shape: %v", target+1, err)
			}
			for i := range tokens {
				if generatedTokens[i] != tokens[i] {
					t.Fatalf("generated frame %d XML differs at token %d", target+1, i)
				}
			}
			t.Logf("native registry XML semantic tokens=%d", len(tokens))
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
					if attr.Name.Local == "SHELLID" || attr.Name.Local == "FVCID" || attr.Name.Local == "FVRID" || attr.Name.Local == "FVRIDS" {
						attrs = append(attrs, attr.Name.Local+"="+attr.Value)
					} else {
						attrs = append(attrs, attr.Name.Local+"=<hidden>")
					}
				}
				t.Logf("native registry XML element %s attrs=%v", start.Name.Local, attrs)
			}
			return
		}
		if !found {
			t.Fatalf("native frame %d has no expected RFC_TR item", frame)
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	t.Fatal("native capture ended before registry reply")
}
