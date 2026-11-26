package main

import (
	"bytes"
	"testing"

	"github.com/oisee/open-diag-go/pkg/diag"
)

func TestRetainGUIStatusOnlyAcrossSameTopDynpro(t *testing.T) {
	previous := []diag.Item{
		{Type: diag.ItemSES, Value: bytes.Repeat([]byte{1}, 16)},
		{Type: diag.ItemAPPL, ID: 0x05, SID: 0x01, Value: []byte("background")},
		{Type: diag.ItemSES, Value: bytes.Repeat([]byte{2}, 16)},
		{Type: diag.ItemAPPL4, ID: 0x0b, SID: 0x04, Value: []byte("function status")},
		{Type: diag.ItemAPPL, ID: 0x05, SID: 0x01, Value: []byte("modal")},
	}
	redraw := []diag.Item{
		{Type: diag.ItemSES, Value: bytes.Repeat([]byte{1}, 16)},
		{Type: diag.ItemAPPL, ID: 0x05, SID: 0x01, Value: []byte("background")},
		{Type: diag.ItemSES, Value: bytes.Repeat([]byte{2}, 16)},
		{Type: diag.ItemAPPL, ID: 0x05, SID: 0x01, Value: []byte("modal")},
	}
	carried := retainGUIStatus(previous, redraw)
	if len(carried) != len(redraw)+1 || carried[len(carried)-1].SID != 0x04 {
		t.Fatalf("same-dynpro redraw lost its function status: %+v", carried)
	}
	changed := append([]diag.Item(nil), redraw...)
	changed[len(changed)-1].Value = []byte("next screen")
	if got := retainGUIStatus(previous, changed); len(got) != len(changed) {
		t.Fatal("status was carried to a different dynpro")
	}
	explicit := append(append([]diag.Item(nil), redraw...),
		diag.Item{Type: diag.ItemAPPL4, ID: 0x0b, SID: 0x04})
	if got := retainGUIStatus(previous, explicit); len(got) != len(explicit) {
		t.Fatal("explicitly cleared function status was replaced")
	}
}

func TestRetainGUIStatusAcrossObservedSE38DebugRedraw(t *testing.T) {
	before := make([]byte, 22)
	before[1] = 1
	before[5] = 7
	after := append([]byte(nil), before...)
	after[1] = 0
	previous := []diag.Item{
		{Type: diag.ItemSES, Value: bytes.Repeat([]byte{1}, 16)},
		{Type: diag.ItemAPPL, ID: 0x05, SID: 0x01, Value: before},
		{Type: diag.ItemAPPL4, ID: 0x0b, SID: 0x04, Value: []byte("function status")},
	}
	redraw := []diag.Item{
		{Type: diag.ItemSES, Value: bytes.Repeat([]byte{1}, 16)},
		{Type: diag.ItemAPPL, ID: 0x05, SID: 0x01, Value: after},
	}
	if got := retainGUIStatus(previous, redraw); len(got) != len(redraw)+1 {
		t.Fatal("observed `/h` redraw lost the retained GUI status")
	}
	after[5] = 8
	if got := retainGUIStatus(previous, redraw); len(got) != len(redraw) {
		t.Fatal("GUI status leaked to a different dynpro descriptor")
	}
}

func TestRetainGUIStatusAcrossSameClassicListLevels(t *testing.T) {
	list := func(title, descriptor, text string) []diag.Item {
		items := []diag.Item{
			{Type: diag.ItemSES, Value: bytes.Repeat([]byte{1}, 16)},
			{Type: diag.ItemAPPL, ID: 0x06, SID: 0x23, Value: []byte("A4H")},
			{Type: diag.ItemAPPL, ID: 0x0c, SID: 0x09, Value: []byte(title)},
			{Type: diag.ItemAPPL, ID: 0x05, SID: 0x01, Value: []byte(descriptor)},
		}
		return append(items, diag.EncodeListItems([]diag.ListSegment{
			diag.ListText(2, 0, 0, text),
		})...)
	}
	previous := append(list("Selection probe", "list level 1", "SELECT_ME"),
		diag.Item{Type: diag.ItemAPPL4, ID: 0x0b, SID: 0x04, Value: []byte("list functions")})
	secondary := list("Selection probe", "list level 2", "SELECTED")
	carried := retainGUIStatus(previous, secondary)
	if len(carried) != len(secondary)+1 || carried[len(carried)-1].SID != 0x04 {
		t.Fatal("secondary classic list lost its GUI status")
	}
	unrelated := list("Other report", "list level 2", "OTHER")
	if got := retainGUIStatus(previous, unrelated); len(got) != len(unrelated) {
		t.Fatal("classic-list GUI status leaked into another report")
	}
}
