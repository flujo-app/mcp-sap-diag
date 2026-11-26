package main

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"os"
	"testing"

	"github.com/oisee/open-diag-go/pkg/diag"
)

// Optional audit of the precise native/headless split after the GUI version
// DataProvider reply. Feed the saved external native debugger JSONL on stdin.
// The test logs only lengths, equality checks, and byte offsets.
func TestNativeVersionDataProviderReplyFromStdin(t *testing.T) {
	if os.Getenv("SAP_DIAG_NATIVE_DEBUG_PAI_SCAN") != "1" {
		t.Skip("set SAP_DIAG_NATIVE_DEBUG_PAI_SCAN and pipe the external native debugger capture")
	}
	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 1<<16), 64<<20)
	var request, nativeReply []byte
	var nativeHeader diag.Header
	frame := 0
	for scanner.Scan() {
		frame++
		if frame != 28 && frame != 29 {
			continue
		}
		var record struct {
			Direction string `json:"direction"`
			Hex       string `json:"hex"`
		}
		if err := json.Unmarshal(scanner.Bytes(), &record); err != nil {
			t.Fatal(err)
		}
		if frame == 28 && record.Direction != "sap_to_gui" ||
			frame == 29 && record.Direction != "gui_to_sap" {
			t.Fatalf("native frame %d direction changed", frame)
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
			if item.Type != diag.ItemAPPL || item.ID != 0x08 {
				continue
			}
			if frame == 28 && item.SID == 0x00 {
				request = item.Value
			}
			if frame == 29 && item.SID == 0x01 {
				nativeReply, nativeHeader = item.Value, message.Header
			}
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	if len(request) == 0 || len(nativeReply) < 60 {
		t.Fatal("native version request/reply pair is missing")
	}
	formatRow, err := observedVersionDataProviderFormat(request)
	if err != nil {
		t.Fatal(err)
	}
	addressLength := int(binary.BigEndian.Uint16(nativeReply[43:45]))
	if addressLength < 7 || addressLength > 15 || 45+addressLength > len(nativeReply) {
		t.Fatal("native frontend address framing changed")
	}
	generated, err := buildObservedVersionDataProviderReply(string(nativeReply[45:45+addressLength]), formatRow)
	if err != nil {
		t.Fatal(err)
	}
	if len(generated) != len(nativeReply) {
		t.Fatalf("native DataProvider reply bytes=%d, generated=%d", len(nativeReply), len(generated))
	}
	dataAt := bytes.Index(nativeReply, []byte("DATAASC"))
	formatAt := bytes.Index(nativeReply, []byte("FORMAT"))
	if dataAt < 0 || formatAt <= dataAt || formatAt != bytes.Index(generated, []byte("FORMAT")) {
		t.Fatal("native/generated DATAASC or FORMAT framing changed")
	}
	rowAt := dataAt + len("DATAASC") + 16
	if rowAt+8 > formatAt {
		t.Fatal("native DATAASC row boundary is invalid")
	}
	if !bytes.Equal(nativeReply[:rowAt+8], generated[:rowAt+8]) {
		t.Fatal("native/generated DataProvider fields differ before compressed DATAASC bytes")
	}
	nativeDecoded, err := decodeControlRequest(nativeReply)
	if err != nil {
		t.Fatal(err)
	}
	generatedDecoded, err := decodeControlRequest(generated)
	if err != nil {
		t.Fatal(err)
	}
	if len(nativeDecoded.plainStreams) != 1 || len(generatedDecoded.plainStreams) != 1 ||
		!bytes.Equal(nativeDecoded.plainStreams[0], generatedDecoded.plainStreams[0]) ||
		!bytes.Equal(nativeDecoded.plainStreams[0], buildObservedGuiVersionDataRows()) {
		t.Fatal("native/generated GUI version DATAASC rows differ after decompression")
	}
	var suffixDiff []int
	for at := formatAt; at < len(nativeReply); at++ {
		if nativeReply[at] != generated[at] {
			suffixDiff = append(suffixDiff, at)
		}
	}
	t.Logf("version reply: item_bytes=%d header_mode=%d outer_compression=%d compressed_row_start=%d format_start=%d decoded_rows_equal=true suffix_changed_offsets=%v",
		len(nativeReply), nativeHeader.Mode, nativeHeader.Compress, rowAt+8, formatAt, suffixDiff)
}
