package main

import (
	"bufio"
	"bytes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"testing"

	"github.com/oisee/open-diag-go/pkg/diag"
)

// This optional gate receives a DPAPI-decrypted native trace on stdin. It logs
// only structural data; no capture or plaintext is checked into the repo.
func TestNativeAttributesStatusAndSaveFromStdin(t *testing.T) {
	if os.Getenv("SAP_DIAG_NATIVE_ATTRIBUTES_STDIN") != "1" {
		t.Skip("set SAP_DIAG_NATIVE_ATTRIBUTES_STDIN and pipe the protected Program Attributes trace")
	}
	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 1<<16), 64<<20)
	frame := 0
	var previousDescriptors [][]byte
	var statusOnAttributes, descriptorChangedAtTen, nativeSaveSlotZero bool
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
		if frame != 23 && frame != 24 && frame != 25 && frame != 26 {
			continue
		}
		wire, err := hex.DecodeString(record.Hex)
		if err != nil {
			t.Fatal(err)
		}
		message, err := diag.ParseMessage(wire, false)
		if err != nil {
			t.Fatalf("frame %d: %v", frame, err)
		}
		items := diag.ParseItems(message.Body)
		var descriptors [][]byte
		var statuses []string
		var saveItems []string
		var sessionEvents []string
		for _, item := range items {
			if item.Type == diag.ItemSES && len(item.Value) >= 2 {
				sessionEvents = append(sessionEvents, hex.EncodeToString(item.Value[:2]))
			}
			if item.Type == diag.ItemAPPL && item.ID == 0x05 && item.SID == 0x01 {
				descriptors = append(descriptors, item.Value)
			}
			if item.Type == diag.ItemAPPL4 && item.ID == 0x0b && item.SID >= 1 && item.SID <= 4 {
				statuses = append(statuses, fmt.Sprintf("%d:%d", item.SID, len(item.Value)))
			}
			if bytes.Contains(item.Value, []byte("=SAVE")) {
				saveItems = append(saveItems, fmt.Sprintf("%d:%d:%d", item.Type, item.ID, item.SID))
			}
		}
		var descriptorLengths []int
		var changedOffsets []int
		for _, descriptor := range descriptors {
			descriptorLengths = append(descriptorLengths, len(descriptor))
		}
		if frame == 25 && len(previousDescriptors) > 0 && len(descriptors) > 0 {
			before, after := previousDescriptors[len(previousDescriptors)-1], descriptors[len(descriptors)-1]
			for i := 0; i < len(before) && i < len(after); i++ {
				if before[i] != after[i] {
					changedOffsets = append(changedOffsets, i)
				}
			}
		}
		if frame == 23 {
			previousDescriptors = descriptors
			statusOnAttributes = len(statuses) >= 2
		}
		if frame == 25 {
			descriptorChangedAtTen = len(changedOffsets) == 1 && changedOffsets[0] == 10
		}
		if frame == 26 {
			for _, event := range sessionEvents {
				nativeSaveSlotZero = nativeSaveSlotZero || event == "5000"
			}
		}
		t.Logf("frame=%d direction=%s items=%d layers=%d session_events=%v descriptor_lengths=%v top_descriptor_changed_offsets=%v status_sids=%v save_items=%v",
			frame, record.Direction, len(items), dialogLayerCount(items), sessionEvents, descriptorLengths, changedOffsets, statuses, saveItems)
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	if frame < 26 {
		t.Fatalf("capture ended at frame %d", frame)
	}
	if !statusOnAttributes || !descriptorChangedAtTen || !nativeSaveSlotZero {
		t.Fatalf("native attributes oracle changed: status=%t descriptor_byte_10=%t save_slot_zero=%t",
			statusOnAttributes, descriptorChangedAtTen, nativeSaveSlotZero)
	}
}
