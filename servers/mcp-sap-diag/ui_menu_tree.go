package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"strings"

	"github.com/oisee/open-diag-go/pkg/diag"
)

// MNUENTRY toolbar/function-key slot zero is a real session function on A4H.
// open-diag-go's FunctionLabels omits zero. Require matching enabled captions
// in both status regions before advertising it as one unambiguous action.
func statusFunctionLabels(items []diag.Item) map[int]string {
	labels := diag.FunctionLabels(items)
	var toolbar, key string
	for _, item := range items {
		if item.Type != diag.ItemAPPL4 || item.ID != 0x0b ||
			(item.SID != 0x03 && item.SID != 0x04) {
			continue
		}
		for _, entry := range diag.ParseMenuEntries(item.Value) {
			if entry.Code != 0 || entry.Separator() || entry.Flag&0x02 == 0 || entry.Text == "" {
				continue
			}
			caption := strings.TrimSpace(sapCaption(entry.Text))
			if caption == "" {
				continue
			}
			if item.SID == 0x03 {
				if toolbar != "" && !strings.EqualFold(toolbar, caption) {
					return labels
				}
				toolbar = caption
			} else {
				if key != "" && !strings.EqualFold(key, caption) {
					return labels
				}
				key = caption
			}
		}
	}
	if toolbar != "" && strings.EqualFold(toolbar, key) {
		labels[0] = key
	}
	return labels
}

// A menu-tree entry can have a function code even when it is not a directly
// advertised toolbar or function-key action. Keep those codes readable, but
// do not offer a session-function click based on MNUENTRY.02 alone.
func directStatusFunctionCodes(items []diag.Item) map[int]bool {
	codes := make(map[int]bool)
	if _, ok := statusFunctionLabels(items)[0]; ok {
		codes[0] = true
	}
	for _, item := range items {
		if item.Type != diag.ItemAPPL4 || item.ID != 0x0b ||
			(item.SID != 0x03 && item.SID != 0x04) {
			continue
		}
		for _, entry := range diag.ParseMenuEntries(item.Value) {
			if !entry.Separator() && entry.Text != "" && entry.Code > 0 && entry.Code <= 99 {
				codes[int(entry.Code)] = true
			}
		}
	}
	return codes
}

// Each MNUENTRY.02 header repeats its four position bytes at offsets 2 and 8.
// The last two bytes are child and grandchild positions on observed A4H menus.
func observedMenuPath(record []byte) ([4]byte, bool) {
	if len(record) < 20 || !bytes.Equal(record[2:6], record[8:12]) ||
		record[2] == 0 || record[3] == 0 || (record[5] != 0 && record[4] == 0) {
		return [4]byte{}, false
	}
	return [4]byte{record[2], record[3], record[4], record[5]}, true
}

// ParseMenus stops at the first submenu branch. Keep the remaining observed
// entries in the control inventory with their wire position path, but no PAI.
func appendUnresolvedMenuTreeEntries(snapshot *uiSnapshot, items []diag.Item,
	menus []diag.Menu, allowClicks bool) {
	var tree []diag.MenuEntry
	var treeValue []byte
	baseOffset, regionOffset := 0, 0
	for _, item := range items {
		if item.Type != diag.ItemAPPL4 || item.ID != 0x0b || item.SID != 0x02 {
			continue
		}
		if entries := diag.ParseMenuEntries(item.Value); len(entries) > len(tree) {
			tree = entries
			treeValue = item.Value
			baseOffset = regionOffset
		}
		regionOffset += len(item.Value)
	}
	if len(tree) == 0 {
		return
	}
	type wireSpan struct{ offset, size int }
	spans := make([]wireSpan, 0, len(tree))
	for offset := 0; offset+20 <= len(treeValue); {
		size := int(binary.BigEndian.Uint16(treeValue[offset:]))
		if size < 20 || offset+size > len(treeValue) {
			break
		}
		spans = append(spans, wireSpan{offset: baseOffset + offset, size: size})
		offset += size
	}
	if len(spans) != len(tree) {
		return
	}
	type menuInfo struct {
		title   string
		topSize int
	}
	byNumber := make(map[int]menuInfo, len(menus))
	pathIDs := make(map[[4]byte]string)
	for _, menu := range menus {
		byNumber[menu.Num] = menuInfo{title: menu.Title, topSize: len(menu.Items)}
		for i, item := range menu.Items {
			if !item.Separator && item.Text != "" && item.HasSub {
				pathIDs[[4]byte{byte(menu.Num), byte(i + 1), 0, 0}] =
					fmt.Sprintf("menu:%d:%d", menu.Num, i+1)
			}
		}
	}
	type candidate struct {
		entry     diag.MenuEntry
		index     int
		id        string
		info      menuInfo
		path      [4]byte
		pathValid bool
	}
	var candidates []candidate
	seen := make(map[int]int)
	for index, entry := range tree {
		info, known := byNumber[entry.Menu]
		if !known {
			continue
		}
		seen[entry.Menu]++
		if seen[entry.Menu] <= info.topSize || entry.Separator() || entry.Text == "" {
			continue
		}
		id := fmt.Sprintf("menu_tree:%d:%d", entry.Menu, seen[entry.Menu])
		span := spans[index]
		path, valid := observedMenuPath(treeValue[span.offset-baseOffset : span.offset-baseOffset+span.size])
		candidate := candidate{entry: entry, index: index, id: id, info: info,
			path: path, pathValid: valid && path[2] != 0}
		candidates = append(candidates, candidate)
		if candidate.pathValid && entry.Flag&0x04 != 0 {
			if _, duplicate := pathIDs[path]; duplicate {
				pathIDs[path] = ""
			} else {
				pathIDs[path] = id
			}
		}
	}
	for _, candidate := range candidates {
		entry, span := candidate.entry, spans[candidate.index]
		control := uiControl{
			ID:     candidate.id,
			Source: "menu_tree", Kind: "unresolved_submenu_entry",
			Text: entry.Text, Menu: candidate.info.title, Item: entry.Text,
			Number: int(entry.Code), Layer: snapshot.ActiveLayer,
			WireSource: "mnuentry_02", WireOffset: span.offset,
			WireBytes: span.size, Actions: []string{"read"},
			Limitation: "Menu-tree path is undecoded; inspect the mnuentry_02 wire region before assigning an activation event",
		}
		if candidate.pathValid {
			path := candidate.path
			control.Kind = "submenu_item"
			control.MenuPath = []int{int(path[0]), int(path[1]), int(path[2])}
			parent := path
			if path[3] != 0 {
				control.MenuPath = append(control.MenuPath, int(path[3]))
				parent[3] = 0
			} else {
				parent[2] = 0
			}
			control.ParentID = pathIDs[parent]
			control.Limitation = "Nested menu path is observed in repeated MNUENTRY.02 positions; activation is not validated for this entry"
			if control.ParentID == "" {
				control.Limitation = "Nested menu path is observed, but its parent entry is unavailable or ambiguous; activation event is not validated"
			} else if entry.Flag&0x04 != 0 {
				control.Kind = "submenu_parent"
				control.State = "has_children"
				control.Limitation = "Nested submenu parent is observed; opening this branch as a separate event is not validated"
			} else if entry.Flag&0x02 != 0 && allowClicks {
				control.State = "enabled"
				control.Actions = append(control.Actions, "click")
				control.Limitation = "Nested menu position event is validated on local A4H for child and grandchild leaves; other releases are unverified"
			}
		}
		snapshot.Controls = append(snapshot.Controls, control)
	}
	if len(candidates) > 0 {
		snapshot.Coverage += "; nested menu entries and observed wire paths are readable"
	}
}
