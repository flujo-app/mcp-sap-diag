package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"testing"

	"github.com/oisee/open-diag-go/pkg/diag"
)

func TestClassicListBackPAIUsesNativeFunctionMode(t *testing.T) {
	issued := []byte{0, 0, 9, 8, 7, 6, 5, 4, 3, 2, 1, 0, 1, 2, 0x27, 0x9d}
	state := dialogState{screenItems: []diag.Item{
		{Type: diag.ItemAPPL, ID: 0x04, SID: 0x26, Value: []byte{0, 0, 0, 19}},
		{Type: diag.ItemAPPL, ID: 0x06, SID: 0x23, Value: []byte("A4H")},
		{Type: diag.ItemSES, Value: issued},
		{Type: diag.ItemAPPL, ID: 0x0c, SID: 0x0d, Value: []byte{1, 0, 0xff, 0, 0xfe}},
	}}
	state.screenItems = append(state.screenItems, diag.EncodeListItems([]diag.ListSegment{
		diag.ListText(0, 0, 0, "DIAG_MCP_CLASSIC_LIST"),
	})...)
	pai, err := state.buildPAIWithFunction(3)
	if err != nil {
		t.Fatal(err)
	}
	message, err := diag.ParseMessage(pai, false)
	if err != nil {
		t.Fatal(err)
	}
	items := diag.ParseItems(message.Body)
	session, ok := findItem(items, diag.ItemSES, 0, 0)
	if !ok || len(session.Value) != 16 || session.Value[0] != 0x50 || session.Value[1] != 3 ||
		!bytes.Equal(session.Value[14:], issued[14:]) {
		t.Fatalf("classic list did not encode the Back function: %+v", session)
	}
	dynpro, ok := findItem(items, diag.ItemAPPL, 0x05, 0x01)
	if !ok || len(dynpro.Value) != 22 || !bytes.Equal(dynpro.Value, make([]byte, 22)) {
		t.Fatalf("classic list did not send a blank dynpro descriptor: %+v", dynpro)
	}
	if _, ok := findItem(items, diag.ItemAPPL, 0x0f, 0x01); ok {
		t.Fatal("classic list Back sent a dynpro UI_EVENT_SOURCE")
	}
	if _, err := state.buildPAIWithFunction(80); err == nil {
		t.Fatal("untraced classic-list page function was accepted")
	}
	selection, err := state.buildClassicListSelectionPAI(2, 9)
	if err != nil {
		t.Fatal(err)
	}
	selectedMessage, err := diag.ParseMessage(selection, false)
	if err != nil {
		t.Fatal(err)
	}
	selectedItems := diag.ParseItems(selectedMessage.Body)
	selectedSession, ok := findItem(selectedItems, diag.ItemSES, 0, 0)
	if !ok || selectedSession.Value[0] != 0x50 || selectedSession.Value[1] != 2 {
		t.Fatalf("classic-list Choose used the wrong session mode: %+v", selectedSession)
	}
	cursor, ok := findItem(selectedItems, diag.ItemAPPL, 0x0c, 0x0d)
	if !ok || !bytes.Equal(cursor.Value, []byte{1, 0, 2, 0, 9}) {
		t.Fatalf("classic-list Choose did not target the requested position: %+v", cursor)
	}
	flag, ok := findItem(selectedItems, diag.ItemAPPL, 0x04, 0x0f)
	if !ok || !bytes.Equal(flag.Value, []byte{0, 0, 0, 0x3e}) {
		t.Fatalf("classic-list Choose did not use the native GUI event flag: %+v", flag)
	}
}

func TestPagedClassicListRunsKeepIDsAndActionsBeyondSnapshotLimit(t *testing.T) {
	segments := make([]diag.ListSegment, 515)
	for i := range segments {
		segments[i] = diag.ListText(2, 4, diag.ColOff, fmt.Sprintf("ENTRY %03d", i))
	}
	items := diag.EncodeListItems(segments)
	choose := make([]byte, 27)
	binary.BigEndian.PutUint16(choose, uint16(len(choose)))
	choose[7] = 2
	copy(choose[20:], "Choose\x00")
	items = append(items, diag.Item{Type: diag.ItemAPPL4, ID: 0x0b, SID: 0x04, Value: choose})
	snapshot, err := controlsFromItems(items, screen{}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.ClassicList == nil || snapshot.ClassicList.Runs != 515 || snapshot.ClassicList.Shown != 512 {
		t.Fatalf("snapshot did not mark its 512-run limit: %+v", snapshot.ClassicList)
	}
	page, err := readClassicListRuns(items, screen{}, classicListRunsArgs{Start: 512, Limit: 3})
	if err != nil || page.Total != 515 || page.HasMore || len(page.Runs) != 3 ||
		page.Runs[0].ID != "list:512" || page.Runs[0].Text != "ENTRY 512" {
		t.Fatalf("paged list run identity changed: %+v, %v", page, err)
	}
	control, err := lookupPagedClassicListRun(items, screen{},
		uiControlIDArgs{ID: "list:514", ExpectedRevision: snapshot.Revision}, "click")
	if err != nil || control.Text != "ENTRY 514" {
		t.Fatalf("paged interactive run was not clickable: %+v, %v", control, err)
	}
	if _, err := lookupPagedClassicListRun(items, screen{ControlPending: true},
		uiControlIDArgs{ID: "list:514"}, "click"); err == nil {
		t.Fatal("pending callback left a paged list run clickable")
	}
	if _, err := lookupPagedClassicListRun(items, screen{},
		uiControlIDArgs{ID: "list:515"}, "click"); err == nil {
		t.Fatal("out-of-range list run was clickable")
	}
}

func TestClassicListBecomesScreenAndReadableControls(t *testing.T) {
	items := diag.EncodeListItems([]diag.ListSegment{
		diag.ListText(0, 2, diag.ColHeading, "Report title"),
		diag.ListText(2, 4, diag.ColKey, "001"),
		{Row: 2, Col: 8, Text: "45", Attr: [3]byte{0x08, 0x00, 0x08}},
	})
	scr, drawn, err := decodeScreen(items)
	if err != nil || !drawn || !scr.ClassicList || scr.ListRuns != 3 || scr.ListLines != 2 {
		t.Fatalf("classic list was not recognized: %+v, drawn=%t, err=%v", scr, drawn, err)
	}
	snapshot, err := controlsFromItems(items, scr, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.ClassicList == nil || snapshot.ClassicList.Runs != 3 || len(snapshot.Controls) != 3 {
		t.Fatalf("list controls absent: %+v", snapshot)
	}
	box := snapshot.Controls[2]
	if box.ID != "list:2" || box.Text != "─│" || !box.Box || box.Kind != "box_run" || len(box.Actions) != 1 {
		t.Fatalf("box run incorrectly projected: %+v", box)
	}
	page, err := readClassicListPage(items, classicListReadArgs{Start: 1, Limit: 1})
	if err != nil || page.Total != 2 || page.HasMore || len(page.Lines) != 1 ||
		page.Lines[0].Row != 2 || len(page.Lines[0].Runs) != 2 || page.Lines[0].Runs[0].Text != "001" {
		t.Fatalf("list page incorrect: %+v, err=%v", page, err)
	}
}

func TestClassicListRejectsUnpositionedVarInfo(t *testing.T) {
	items := []diag.Item{{Type: diag.ItemAPPL, ID: 0x0c, SID: 0x0b, Value: []byte("diagnostic text")}}
	if segments := classicListSegments(items); len(segments) != 0 {
		t.Fatalf("unpositioned text was treated as list: %+v", segments)
	}
	if scr, drawn, err := decodeScreen(items); err != nil || drawn || scr.ClassicList {
		t.Fatalf("unpositioned text was treated as screen: %+v, drawn=%t, err=%v", scr, drawn, err)
	}
}
