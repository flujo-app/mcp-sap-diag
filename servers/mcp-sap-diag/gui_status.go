package main

import (
	"bytes"

	"github.com/oisee/open-diag-go/pkg/diag"
)

func topDynproDescriptor(items []diag.Item) []byte {
	var descriptor []byte
	for _, item := range activeScreenItems(items) {
		if item.Type == diag.ItemAPPL && item.ID == 0x05 && item.SID == 0x01 {
			descriptor = item.Value
		}
	}
	return descriptor
}

func sameDynproForStatus(before, after []byte) bool {
	if len(before) == 0 || len(before) != len(after) {
		return false
	}
	if bytes.Equal(before, after) {
		return true
	}
	// The saved A4H SE38 `/h` redraw changes only DYNN.01 byte 1 from
	// 1 to 0. Native SAP GUI keeps the preceding GUI status and then sends
	// Execute as SES 50 08. Other descriptor changes remain a new screen.
	return len(before) == 22 && before[1] == 1 && after[1] == 0 &&
		bytes.Equal(before[:1], after[:1]) && bytes.Equal(before[2:], after[2:])
}

// Selecting TRDIR-SUBC on the observed A4H Program Attributes modal changes
// only byte 10 of its 22-byte DYNN descriptor. SAP GUI retains the toolbar
// status across that redraw, including Save in session-function slot zero.
func sameModalFieldStateDynpro(before, after []byte) bool {
	return len(before) == 22 && len(after) == 22 && before[10] != after[10] &&
		bytes.Equal(before[:10], after[:10]) && bytes.Equal(before[11:], after[11:])
}

func sameClassicListContext(previous, current []diag.Item) bool {
	if len(classicListSegments(previous)) == 0 || len(classicListSegments(current)) == 0 {
		return false
	}
	for _, key := range [][3]byte{
		{diag.ItemSES, 0, 0},        // same SAP GUI session layer
		{diag.ItemAPPL, 0x06, 0x23}, // same system descriptor
		{diag.ItemAPPL, 0x0c, 0x09}, // same classic-list title
	} {
		before, beforeOK := findItem(activeScreenItems(previous), key[0], key[1], key[2])
		after, afterOK := findItem(activeScreenItems(current), key[0], key[1], key[2])
		if !beforeOK || !afterOK || !bytes.Equal(before.Value, after.Value) {
			return false
		}
	}
	return true
}

// SAP GUI retains its menu and function status across redraws of the same
// dynpro and across levels of one classic list. A4H omitted MNUENTRY on the
// secondary list after an AT LINE-SELECTION event, although native Back still
// worked. Carry only absent status SIDs, within the same dynpro or the same
// list session, system, and title, and at the same dialog depth.
func retainGUIStatus(previous, current []diag.Item) []diag.Item {
	if dialogLayerCount(previous) != dialogLayerCount(current) {
		return current
	}
	before, after := topDynproDescriptor(previous), topDynproDescriptor(current)
	if !sameDynproForStatus(before, after) &&
		!(dialogLayerCount(current) > 1 && sameModalFieldStateDynpro(before, after)) &&
		!sameClassicListContext(previous, current) {
		return current
	}
	activePrevious := activeScreenItems(previous)
	activeCurrent := activeScreenItems(current)
	seen := map[byte]bool{}
	for _, item := range activeCurrent {
		if item.Type == diag.ItemAPPL4 && item.ID == 0x0b && item.SID >= 1 && item.SID <= 4 {
			seen[item.SID] = true
		}
	}
	out := current
	for _, item := range activePrevious {
		if item.Type != diag.ItemAPPL4 || item.ID != 0x0b || item.SID < 1 || item.SID > 4 || seen[item.SID] {
			continue
		}
		out = append(out, item)
		seen[item.SID] = true
	}
	return out
}
