package main

import (
	"bufio"
	"bytes"
	"encoding/hex"
	"encoding/json"
	"net"
	"os"
	"testing"

	"github.com/oisee/open-diag-go/pkg/diag"
)

// Native debugger entry sends standalone RFC_TR.06 frames before a new
// RFC_TR.00 request. Replaying only those server frames through the reader
// verifies that their bytes remain available as a bounded wire region.
func TestNativeDebuggerPreludeFromStdin(t *testing.T) {
	if os.Getenv("SAP_DIAG_NATIVE_DEBUG_PAI_SCAN") != "1" {
		t.Skip("set SAP_DIAG_NATIVE_DEBUG_PAI_SCAN and pipe the external native debugger capture")
	}
	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 1<<16), 64<<20)
	var payloads [][]byte
	var preludeBytes, pendingBytes int
	frame := 0
	for scanner.Scan() {
		frame++
		if frame < 30 || frame > 38 {
			continue
		}
		var record struct {
			Direction string `json:"direction"`
			Hex       string `json:"hex"`
		}
		if err := json.Unmarshal(scanner.Bytes(), &record); err != nil {
			t.Fatal(err)
		}
		if record.Direction != "sap_to_gui" {
			t.Fatalf("native frame %d is not server-to-GUI", frame)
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
			if item.Type != diag.ItemAPPL || item.ID != 0x08 {
				continue
			}
			if item.SID == 0x06 {
				preludeBytes += len(item.Value)
			}
			if item.SID == 0x00 {
				pendingBytes += len(item.Value)
			}
		}
		payloads = append(payloads, payload)
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	if len(payloads) != 9 || preludeBytes == 0 || pendingBytes == 0 {
		t.Fatalf("native debugger prelude shape changed: frames=%d prelude=%d pending=%d", len(payloads), preludeBytes, pendingBytes)
	}
	client, server := net.Pipe()
	defer client.Close()
	writeError := make(chan error, 1)
	go func() {
		defer server.Close()
		for _, payload := range payloads {
			if err := writeNI(server, payload); err != nil {
				writeError <- err
				return
			}
		}
		writeError <- nil
	}()
	session := &liveSession{conn: client}
	result, err := session.readResponse(false)
	if err != nil {
		t.Fatal(err)
	}
	if err := <-writeError; err != nil {
		t.Fatal(err)
	}
	if !result.ControlPending {
		t.Fatal("native debugger RFC_TR.00 was not exposed as a pending callback")
	}
	regions := wireRegions(session.state)
	var gotPrelude, gotPending int
	for _, region := range regions {
		if region.Source == "control_prelude" {
			gotPrelude = region.TotalBytes
		}
		if region.Source == "pending_call" {
			gotPending = region.TotalBytes
		}
	}
	if gotPrelude != preludeBytes || gotPending != pendingBytes {
		t.Fatalf("native debugger wire regions differ: prelude=%d/%d pending=%d/%d", gotPrelude, preludeBytes, gotPending, pendingBytes)
	}
	t.Logf("native debugger reader preserved %d RFC_TR.06 bytes before a %d-byte pending callback", gotPrelude, gotPending)
}

// Check whether the native debugger session negotiated different declared
// frontend capabilities at connect time. The trace stays outside the repo.
func TestNativeDebuggerHelloCapabilitiesFromStdin(t *testing.T) {
	if os.Getenv("SAP_DIAG_NATIVE_DEBUG_PAI_SCAN") != "1" {
		t.Skip("set SAP_DIAG_NATIVE_DEBUG_PAI_SCAN and pipe the external native debugger capture")
	}
	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 1<<16), 64<<20)
	if !scanner.Scan() {
		t.Fatal("native debugger capture has no first frame")
	}
	var record struct {
		Direction string `json:"direction"`
		Hex       string `json:"hex"`
	}
	if err := json.Unmarshal(scanner.Bytes(), &record); err != nil {
		t.Fatal(err)
	}
	if record.Direction != "gui_to_sap" {
		t.Fatal("native first frame is not client hello")
	}
	wire, err := hex.DecodeString(record.Hex)
	if err != nil {
		t.Fatal(err)
	}
	native, err := diag.ParseMessage(wire, true)
	if err != nil {
		t.Fatal(err)
	}
	generatedWire, err := buildGUI740Hello("", "EN")
	if err != nil {
		t.Fatal(err)
	}
	generated, err := diag.ParseMessage(generatedWire, true)
	if err != nil {
		t.Fatal(err)
	}
	nativeItems, generatedItems := diag.ParseItems(native.Body), diag.ParseItems(generated.Body)
	for _, sid := range []byte{0x02, 0x04, 0x17, 0x16, 0x27} {
		a, aok := findItem(nativeItems, diag.ItemAPPL, 0x04, sid)
		b, bok := findItem(generatedItems, diag.ItemAPPL, 0x04, sid)
		if !aok || !bok {
			t.Fatalf("native or generated hello lacks capability ST_USER.%02x", sid)
		}
		t.Logf("hello ST_USER.%02x: native_bytes=%d generated_bytes=%d equal=%t", sid, len(a.Value), len(b.Value), bytes.Equal(a.Value, b.Value))
		if sid != 0x27 && !bytes.Equal(a.Value, b.Value) {
			t.Fatalf("native GUI 7.40 hello capability ST_USER.%02x differs", sid)
		}
		if sid == 0x04 && len(a.Value) == len(b.Value) {
			for at := range a.Value {
				if a.Value[at] != b.Value[at] {
					t.Logf("SUPPORTDATA byte %d: native=%d generated=%d xor=%d", at, a.Value[at], b.Value[at], a.Value[at]^b.Value[at])
				}
			}
		}
		if sid == 0x27 && len(a.Value) == 2 {
			t.Logf("hello language bytes: native=%d,%d generated=%d,%d", a.Value[0], a.Value[1], b.Value[0], b.Value[1])
		}
	}
	t.Logf("hello DIAG header: native_com=%d generated_com=%d native_mode=%d generated_mode=%d", native.Header.ComFlag, generated.Header.ComFlag, native.Header.Mode, generated.Header.Mode)
}

// Compare the native `/h` PAI with the same builder used by the headless
// probe. The external trace supplies only the frontend's per-session suffix
// to the test; the implementation generates its own suffix at connect time.
func TestNativeSE38DebugEnablePAIFromStdin(t *testing.T) {
	if os.Getenv("SAP_DIAG_NATIVE_DEBUG_PAI_SCAN") != "1" {
		t.Skip("set SAP_DIAG_NATIVE_DEBUG_PAI_SCAN and pipe the external native debugger capture")
	}
	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 1<<16), 64<<20)
	var before, native []diag.Item
	var modeStat byte
	frame := 0
	for scanner.Scan() {
		frame++
		if frame != 17 && frame != 18 {
			continue
		}
		var record struct {
			Direction string `json:"direction"`
			Hex       string `json:"hex"`
		}
		if err := json.Unmarshal(scanner.Bytes(), &record); err != nil {
			t.Fatal(err)
		}
		wire, err := hex.DecodeString(record.Hex)
		if err != nil {
			t.Fatal(err)
		}
		message, err := diag.ParseMessage(wire, false)
		if err != nil {
			t.Fatal(err)
		}
		if frame == 17 {
			if record.Direction != "sap_to_gui" {
				t.Fatal("frame 17 direction changed")
			}
			before = diag.ParseItems(message.Body)
			modeStat = message.Header.ModeStat
		} else {
			if record.Direction != "gui_to_sap" {
				t.Fatal("frame 18 direction changed")
			}
			native = diag.ParseItems(message.Body)
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	if frame < 18 || len(before) == 0 || len(native) == 0 {
		t.Fatal("missing native `/h` frames")
	}
	var program string
	for _, item := range native {
		if item.Type == diag.ItemAPPL && item.ID == 0x09 && item.SID == 0x02 {
			atoms, err := diag.ParseDyntAtoms(item.Value)
			if err != nil || len(atoms) != 1 {
				t.Fatal("native `/h` changed atom layout is unexpected")
			}
			program = atoms[0].Value()
		}
	}
	if len(program) == 0 {
		t.Fatal("native `/h` has no changed program atom")
	}
	var serverProgram string
	for _, item := range before {
		if (item.Type != diag.ItemAPPL && item.Type != diag.ItemAPPL4) ||
			item.ID != 0x09 || item.SID != 0x02 {
			continue
		}
		atoms, err := diag.ParseDyntAtoms(item.Value)
		if err != nil {
			t.Fatal(err)
		}
		for index, name := range dynproFieldNames(atoms) {
			if name == "RS38M-PROGRAMM" {
				serverProgram = atoms[index].Value()
			}
		}
	}
	t.Logf("native `/h` program was already on server screen: %t (length=%d)", serverProgram == program, len(serverProgram))
	var nativeXML []byte
	var frontendSession [2]byte
	for _, item := range native {
		if item.Type == diag.ItemXML {
			nativeXML = item.Value
		}
		if item.Type == diag.ItemSES && len(item.Value) == 16 {
			copy(frontendSession[:], item.Value[14:16])
		}
	}
	if !bytes.Equal(nativeXML, []byte(observedGuiMetricsOnlyXML)) {
		t.Fatalf("native `/h` XML differs from the declared GUI 7.40 metrics profile: native_bytes=%d profile_bytes=%d", len(nativeXML), len(observedGuiMetricsOnlyXML))
	}
	state := dialogState{screenItems: before, stat: modeStat, frontendSession: frontendSession}
	changed, err := state.changedFields(map[string]string{"RS38M-PROGRAMM": program}, false)
	if err != nil {
		t.Fatal(err)
	}
	generatedWire, err := state.buildPAIWithOK(changed, "/h")
	if err != nil {
		t.Fatal(err)
	}
	generatedMessage, err := diag.ParseMessage(generatedWire, false)
	if err != nil {
		t.Fatal(err)
	}
	generated := diag.ParseItems(generatedMessage.Body)
	stripEOM := func(items []diag.Item) []diag.Item {
		var out []diag.Item
		for _, item := range items {
			if item.Type != diag.ItemEOM {
				out = append(out, item)
			}
		}
		return out
	}
	native, generated = stripEOM(native), stripEOM(generated)
	if len(native) != len(generated) {
		t.Fatalf("native `/h` items=%d, generated=%d", len(native), len(generated))
	}
	for index := range native {
		a, b := native[index], generated[index]
		if a.Type != b.Type || a.ID != b.ID || a.SID != b.SID || len(a.Value) != len(b.Value) {
			t.Fatalf("native `/h` item %d shape differs: native=%d/%02x/%02x:%d generated=%d/%02x/%02x:%d",
				index, a.Type, a.ID, a.SID, len(a.Value), b.Type, b.ID, b.SID, len(b.Value))
		}
		if a.Type == diag.ItemAPPL && a.ID == 0x04 && a.SID == 0x0f && len(a.Value) == 4 {
			// The last ST_USER.0f byte changes across native PAI frames.
			if !bytes.Equal(a.Value[:3], b.Value[:3]) {
				t.Fatalf("native `/h` GUI flag prefix differs at item %d", index)
			}
			continue
		}
		if !bytes.Equal(a.Value, b.Value) {
			t.Fatalf("native `/h` value differs at item %d (%d/%02x/%02x)", index, a.Type, a.ID, a.SID)
		}
	}
	t.Logf("native `/h` PAI: %d comparable items match; only the changing GUI flag byte is excluded", len(native))
}

// Optional audit of the saved native A4H debugger trace. Pipe the external
// JSONL capture through stdin; neither bytes nor screen text are logged.
func TestNativeSE38DebugExecutePAIFromStdin(t *testing.T) {
	if os.Getenv("SAP_DIAG_NATIVE_DEBUG_PAI_SCAN") != "1" {
		t.Skip("set SAP_DIAG_NATIVE_DEBUG_PAI_SCAN and pipe the external native debugger capture")
	}
	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 1<<16), 64<<20)
	var before, redraw, native []diag.Item
	var modeStat byte
	frame := 0
	for scanner.Scan() {
		frame++
		if frame != 17 && frame != 19 && frame != 20 {
			continue
		}
		var record struct {
			Direction string `json:"direction"`
			Hex       string `json:"hex"`
		}
		if err := json.Unmarshal(scanner.Bytes(), &record); err != nil {
			t.Fatal(err)
		}
		wire, err := hex.DecodeString(record.Hex)
		if err != nil {
			t.Fatal(err)
		}
		message, err := diag.ParseMessage(wire, false)
		if err != nil {
			t.Fatal(err)
		}
		switch frame {
		case 17:
			if record.Direction != "sap_to_gui" {
				t.Fatal("frame 17 direction changed")
			}
			before = diag.ParseItems(message.Body)
		case 19:
			if record.Direction != "sap_to_gui" {
				t.Fatal("frame 19 direction changed")
			}
			redraw = diag.ParseItems(message.Body)
			modeStat = message.Header.ModeStat
		case 20:
			if record.Direction != "gui_to_sap" {
				t.Fatal("frame 20 direction changed")
			}
			native = diag.ParseItems(message.Body)
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	if frame < 20 || len(before) == 0 || len(redraw) == 0 || len(native) == 0 {
		t.Fatal("saved native debugger trace does not contain frames 17, 19 and 20")
	}
	retained := retainGUIStatus(before, redraw)
	if diag.FunctionLabels(retained)[8] != "Execute" {
		t.Fatal("redraw did not retain the native Execute function 8")
	}
	var frontendSession [2]byte
	for _, item := range native {
		if item.Type == diag.ItemSES && len(item.Value) == 16 {
			copy(frontendSession[:], item.Value[14:16])
		}
	}
	generatedWire, err := (dialogState{screenItems: retained, stat: modeStat,
		frontendSession: frontendSession}).buildPAIWithFunction(8)
	if err != nil {
		t.Fatal(err)
	}
	generatedMessage, err := diag.ParseMessage(generatedWire, false)
	if err != nil {
		t.Fatal(err)
	}
	generated := diag.ParseItems(generatedMessage.Body)
	withoutEOM := func(items []diag.Item) []diag.Item {
		var kept []diag.Item
		for _, item := range items {
			if item.Type != diag.ItemEOM {
				kept = append(kept, item)
			}
		}
		return kept
	}
	native, generated = withoutEOM(native), withoutEOM(generated)
	if len(generated) != len(native) {
		keys := func(items []diag.Item) [][3]byte {
			var out [][3]byte
			for _, item := range items {
				out = append(out, [3]byte{item.Type, item.ID, item.SID})
			}
			return out
		}
		t.Fatalf("native Execute item keys %v, generated %v", keys(native), keys(generated))
	}
	for i := range native {
		a, b := native[i], generated[i]
		match := bytes.Equal(a.Value, b.Value)
		if a.Type == diag.ItemAPPL && a.ID == 0x04 && a.SID == 0x0f &&
			len(a.Value) == 4 && len(b.Value) == 4 {
			// Native GUI emits a changing frontend flag byte here.
			match = bytes.Equal(a.Value[:3], b.Value[:3])
		}
		if a.Type != b.Type || a.ID != b.ID || a.SID != b.SID || !match {
			var changed []int
			if len(a.Value) == len(b.Value) {
				for at := range a.Value {
					if a.Value[at] != b.Value[at] {
						changed = append(changed, at)
					}
				}
			}
			t.Fatalf("native Execute differs at item %d (%d/%02x/%02x, native length %d, generated length %d, changed offsets %v)",
				i, a.Type, a.ID, a.SID, len(a.Value), len(b.Value), changed)
		}
	}
	t.Logf("saved native Execute frame 20: %d comparable items match after status retention; only the changing GUI flag byte is excluded", len(native))
}
