package main

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"slices"
	"strings"
	"testing"

	"github.com/oisee/open-diag-go/pkg/diag"
)

func TestStatusWithoutScreenBodyWithholdsActions(t *testing.T) {
	entry := func(menu, item int, flag, code byte, caption string) []byte {
		value := make([]byte, 20+len(caption)+1)
		binary.BigEndian.PutUint16(value[:2], uint16(len(value)))
		value[2], value[3], value[6], value[7] = byte(menu), byte(item), flag, code
		value[8], value[9] = byte(menu), byte(item)
		copy(value[20:], caption)
		return value
	}
	status := []diag.Item{
		{Type: diag.ItemAPPL4, ID: 0x0b, SID: 0x01, Value: entry(1, 0, 0x16, 0, "File")},
		{Type: diag.ItemAPPL4, ID: 0x0b, SID: 0x02, Value: entry(1, 1, 0x02, 3, "Back")},
		{Type: diag.ItemAPPL4, ID: 0x0b, SID: 0x04, Value: entry(0, 0, 0x12, 3, "Back")},
	}
	readOnly, err := controlsFromItems(status, screen{}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(readOnly.Limitations, " "), "no active dynpro") {
		t.Fatalf("status-only limitation was not reported: %+v", readOnly.Limitations)
	}
	foundFunction, foundMenu := false, false
	for _, control := range readOnly.Controls {
		if control.ID == "function:3" || control.ID == "menu:1:1" {
			if strings.Contains(strings.Join(control.Actions, ","), "click") ||
				!strings.Contains(strings.Join(control.Actions, ","), "read") {
				t.Fatalf("status-only control advertised an action without a screen body: %+v", control)
			}
			foundFunction = foundFunction || control.ID == "function:3"
			foundMenu = foundMenu || control.ID == "menu:1:1"
		}
	}
	if !foundFunction || !foundMenu || len(readOnly.WireRegions) == 0 {
		t.Fatal("status-only function, menu, or observed wire region disappeared")
	}
	for _, id := range []string{"function:3", "menu:1:1"} {
		if _, err := lookupUIControl(readOnly, uiControlIDArgs{ID: id, ExpectedRevision: readOnly.Revision}, "click"); err == nil {
			t.Fatalf("status-only %s accepted a click", id)
		}
	}
	withDynpro := append(append([]diag.Item(nil), status...),
		diag.Item{Type: diag.ItemAPPL, ID: 0x05, SID: 0x01, Value: []byte("active dynpro")})
	active, err := controlsFromItems(withDynpro, screen{}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := lookupUIControl(active, uiControlIDArgs{ID: "function:3", ExpectedRevision: active.Revision}, "click"); err != nil {
		t.Fatalf("a function on a drawable dynpro lost its action: %v", err)
	}
}

func TestModalSaveSlotZeroSurvivesObservedFieldStateRedraw(t *testing.T) {
	entry := func(code, flag byte, caption string) []byte {
		value := make([]byte, 20+len(caption)+1)
		binary.BigEndian.PutUint16(value[:2], uint16(len(value)))
		value[6], value[7] = flag, code
		copy(value[20:], caption)
		return value
	}
	modal := make([]byte, 22)
	modal[5] = 7
	previous := []diag.Item{
		{Type: diag.ItemSES, Value: bytes.Repeat([]byte{1}, 16)},
		{Type: diag.ItemAPPL, ID: 0x05, SID: 0x01, Value: []byte("parent")},
		{Type: diag.ItemSES, Value: bytes.Repeat([]byte{2}, 16)},
		{Type: diag.ItemAPPL, ID: 0x05, SID: 0x01, Value: modal},
		{Type: diag.ItemAPPL4, ID: 0x0b, SID: 0x03, Value: entry(0, 2, "@0V@ Save")},
		{Type: diag.ItemAPPL4, ID: 0x0b, SID: 0x04, Value: entry(0, 2, "Save")},
	}
	checkSave := func(items []diag.Item) {
		t.Helper()
		snapshot, err := controlsFromItems(items, screen{}, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		control, err := lookupUIControl(snapshot, uiControlIDArgs{
			ID: "function:0", ExpectedRevision: snapshot.Revision}, "click")
		if err != nil || control.Text != "Save" {
			t.Fatalf("modal Save slot zero was lost: %+v, %v", control, err)
		}
	}
	checkSave(previous)
	changed := append([]byte(nil), modal...)
	changed[10] = 1
	redraw := append(append([]diag.Item(nil), previous[:3]...),
		diag.Item{Type: diag.ItemAPPL, ID: 0x05, SID: 0x01, Value: changed})
	carried := retainGUIStatus(previous, redraw)
	checkSave(carried)
	changed[9] = 1
	if got := retainGUIStatus(previous, redraw); len(got) != len(redraw) {
		t.Fatal("status leaked across another descriptor change")
	}
}

func TestUnresolvedSubmenuEntriesStayReadableWithoutFunctionClick(t *testing.T) {
	entry := func(menu, item int, flag, code byte, caption string) []byte {
		value := make([]byte, 20+len(caption)+1)
		binary.BigEndian.PutUint16(value[:2], uint16(len(value)))
		value[2], value[3], value[6], value[7] = byte(menu), byte(item), flag, code
		value[8], value[9] = byte(menu), byte(item)
		copy(value[20:], caption)
		return value
	}
	childBytes := entry(1, 1, 0x06, 17, "Advanced")
	childBytes[4], childBytes[10] = 1, 1
	grandchildBytes := entry(1, 1, 0x02, 18, "Details")
	grandchildBytes[4], grandchildBytes[10] = 1, 1
	grandchildBytes[5], grandchildBytes[11] = 1, 1
	invalidChild := entry(1, 2, 0x02, 19, "Unsupported Child")
	invalidChild[4], invalidChild[10] = 1, 1
	tree := bytes.Join([][]byte{
		entry(1, 1, 0x06, 100, "Settings"),
		entry(1, 2, 0x02, 42, "Run"),
		childBytes,
		grandchildBytes,
		invalidChild,
	}, nil)
	items := []diag.Item{
		{Type: diag.ItemAPPL, ID: 0x05, SID: 0x01, Value: make([]byte, 22)},
		{Type: diag.ItemAPPL4, ID: 0x0b, SID: 0x01, Value: entry(1, 0, 0x16, 0, "Tools")},
		{Type: diag.ItemAPPL4, ID: 0x0b, SID: 0x02, Value: tree},
		{Type: diag.ItemAPPL4, ID: 0x0b, SID: 0x04, Value: entry(0, 0, 0x12, 42, "Run")},
	}
	snapshot, err := controlsFromItems(items, screen{}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"menu:1:1", "menu_tree:1:3", "menu_tree:1:5", "function:17", "function:18", "function:19"} {
		control, readErr := lookupUIControl(snapshot,
			uiControlIDArgs{ID: id, ExpectedRevision: snapshot.Revision}, "read")
		if readErr != nil || control.Limitation == "" {
			t.Fatalf("unresolved menu entry %s was not readable with a limitation: %+v, %v", id, control, readErr)
		}
		if _, clickErr := lookupUIControl(snapshot,
			uiControlIDArgs{ID: id, ExpectedRevision: snapshot.Revision}, "click"); clickErr == nil {
			t.Fatalf("unresolved menu entry %s accepted a click", id)
		}
	}
	for _, id := range []string{"menu:1:2", "menu_tree:1:4", "function:42"} {
		if _, err := lookupUIControl(snapshot,
			uiControlIDArgs{ID: id, ExpectedRevision: snapshot.Revision}, "click"); err != nil {
			t.Fatalf("observed direct action %s was withheld: %v", id, err)
		}
	}
	child, err := lookupUIControl(snapshot,
		uiControlIDArgs{ID: "menu_tree:1:3", ExpectedRevision: snapshot.Revision}, "read")
	if err != nil || child.WireSource != "mnuentry_02" || child.WireBytes == 0 {
		t.Fatalf("submenu entry has no bounded wire location: %+v, %v", child, err)
	}
	if child.ParentID != "menu:1:1" || !slices.Equal(child.MenuPath, []int{1, 1, 1}) {
		t.Fatalf("submenu parent path was not decoded: %+v", child)
	}
	grand, err := lookupUIControl(snapshot,
		uiControlIDArgs{ID: "menu_tree:1:4", ExpectedRevision: snapshot.Revision}, "read")
	if err != nil || grand.ParentID != child.ID || !slices.Equal(grand.MenuPath, []int{1, 1, 1, 1}) {
		t.Fatalf("grandchild path was not decoded: %+v, %v", grand, err)
	}
	unsupported, err := lookupUIControl(snapshot,
		uiControlIDArgs{ID: "menu_tree:1:5", ExpectedRevision: snapshot.Revision}, "read")
	if err != nil || unsupported.ParentID != "" {
		t.Fatalf("child of a leaf received an actionable parent: %+v, %v", unsupported, err)
	}
	statusOnly, err := controlsFromItems(items[1:], screen{}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := lookupUIControl(statusOnly,
		uiControlIDArgs{ID: grand.ID, ExpectedRevision: statusOnly.Revision}, "click"); err == nil {
		t.Fatal("nested menu entry remained clickable without a drawable screen")
	}
	page, err := readWireRegionFromState(dialogState{screenItems: items}, wireRegionReadArgs{
		ExpectedRevision: snapshot.Revision, Source: child.WireSource,
		Offset: child.WireOffset, Limit: child.WireBytes,
	})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := hex.DecodeString(page.Hex)
	if err != nil || len(raw) != child.WireBytes ||
		int(binary.BigEndian.Uint16(raw)) != child.WireBytes || !bytes.Contains(raw, []byte("Advanced")) {
		t.Fatalf("submenu wire span does not contain its entry: %+v, %v", page, err)
	}
}

func TestControlsFromItemsRedactsInvisibleValuesAndReportsState(t *testing.T) {
	atoms := []diag.Atom{
		{EType: diag.AtomInputField, Attr: diag.AttrInvisible, Text: "secret-value", VisibleLength: 12, MaxChars: 12},
		{EType: diag.AtomFieldName, Text: "RSYST-BCODE"},
		{EType: diag.AtomRadioButton, State: 'X', Text: "Workbench Request", Group: 1},
		{EType: diag.AtomFieldName, Text: "KO042-REQ_CONS_K"},
	}
	items := []diag.Item{{Type: diag.ItemAPPL4, ID: 0x09, SID: 0x02, Value: diag.EncodeDyntAtoms(atoms)}}
	got, err := controlsFromItems(items, screen{}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Controls) != 2 {
		t.Fatalf("got %d controls, want 2", len(got.Controls))
	}
	password := got.Controls[0]
	if password.ID != "dynpro:0:RSYST-BCODE" || password.Text != "" || !password.Redacted || len(password.Actions) != 1 {
		t.Fatalf("invisible input was not redacted: %+v", password)
	}
	radio := got.Controls[1]
	if radio.ID != "dynpro:0:KO042-REQ_CONS_K" || radio.State != "checked" || radio.Text != "Workbench Request" {
		t.Fatalf("radio state was not projected: %+v", radio)
	}
	if _, err := lookupUIControl(got, uiControlIDArgs{ID: radio.ID, ExpectedRevision: "stale"}, "click"); err == nil {
		t.Fatal("stale screen revision was accepted")
	}
}

func TestModalInventoryOnlyOffersActionsInTopLayer(t *testing.T) {
	background := diag.EncodeDyntAtoms([]diag.Atom{
		{EType: diag.AtomInputField, Text: "background", VisibleLength: 20, MaxChars: 20},
		{EType: diag.AtomFieldName, Text: "BACKGROUND"},
	})
	modal := diag.EncodeDyntAtoms([]diag.Atom{
		{EType: diag.AtomInputField, Text: "popup", VisibleLength: 20, MaxChars: 20},
		{EType: diag.AtomFieldName, Text: "POPUP"},
	})
	items := []diag.Item{
		{Type: diag.ItemSES, Value: bytes.Repeat([]byte{1}, 16)},
		{Type: diag.ItemAPPL4, ID: 0x09, SID: 0x02, Value: background},
		{Type: diag.ItemSES, Value: bytes.Repeat([]byte{2}, 16)},
		{Type: diag.ItemAPPL4, ID: 0x09, SID: 0x02, Value: modal},
	}
	got, err := controlsFromItems(items, screen{}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got.DialogLayers != 2 || got.ActiveLayer != 1 || len(got.Controls) != 2 {
		t.Fatalf("modal layers were not identified: %+v", got)
	}
	if got.Controls[0].Layer != 0 ||
		strings.Contains(strings.Join(got.Controls[0].Actions, ","), "set_text") ||
		strings.Contains(strings.Join(got.Controls[0].Actions, ","), "click") ||
		got.Controls[1].Layer != 1 || !strings.Contains(strings.Join(got.Controls[1].Actions, ","), "set_text") {
		t.Fatalf("underlying dynpro remained actionable: %+v", got.Controls)
	}
	if len(activeScreenItems(items)) != 2 {
		t.Fatal("active screen slice did not start at the modal session")
	}
	state := dialogState{screenItems: items}
	if _, err := state.changedFields(map[string]string{"BACKGROUND": "wrong"}, false); err == nil {
		t.Fatal("underlying input was accepted while a modal dialog was active")
	}
	if changed, err := state.changedFields(map[string]string{"POPUP": "next"}, false); err != nil || len(changed) != 1 {
		t.Fatalf("modal input was rejected: %v, %+v", err, changed)
	}
}

func TestGenericPAIUsesTopmostModalSessionAndDynpro(t *testing.T) {
	state := dialogState{screenItems: []diag.Item{
		{Type: diag.ItemAPPL, ID: 0x04, SID: 0x26, Value: []byte{0, 0, 0, 1}},
		{Type: diag.ItemSES, Value: bytes.Repeat([]byte{1}, 16)},
		{Type: diag.ItemAPPL, ID: 0x06, SID: 0x23, Value: []byte("A4H")},
		{Type: diag.ItemAPPL, ID: 0x05, SID: 0x01, Value: []byte("background")},
		{Type: diag.ItemSES, Value: bytes.Repeat([]byte{2}, 16)},
		{Type: diag.ItemAPPL, ID: 0x05, SID: 0x01, Value: []byte("modal")},
	}}
	encoded, err := state.buildPAIWithAction(nil, "", -1)
	if err != nil {
		t.Fatal(err)
	}
	message, err := diag.ParseMessage(encoded, false)
	if err != nil {
		t.Fatal(err)
	}
	items := diag.ParseItems(message.Body)
	session, ok := findItem(items, diag.ItemSES, 0, 0)
	if !ok || !bytes.Equal(session.Value, bytes.Repeat([]byte{2}, 16)) {
		t.Fatalf("generic PAI did not use modal session: %+v", session)
	}
	dynpro, ok := findItem(items, diag.ItemAPPL, 0x05, 0x01)
	if !ok || string(dynpro.Value) != "modal" {
		t.Fatalf("generic PAI did not use modal dynpro: %+v", dynpro)
	}
}

func TestModalFunctionPAIUsesNativeToolbarShape(t *testing.T) {
	modalSession := []byte{0, 0, 0, 0, 0, 0, 0x11, 1, 1, 4, 1, 0, 0, 0, 0x0e, 0x53}
	modalGeometry := bytes.Repeat([]byte{0x31}, 33)
	modalCursor := []byte{1, 0, 1, 0, 21, 0, 0, 0, 0, 0}
	state := dialogState{screenItems: []diag.Item{
		{Type: diag.ItemAPPL, ID: 0x04, SID: 0x26, Value: []byte{0, 0, 0, 1}},
		{Type: diag.ItemAPPL, ID: 0x06, SID: 0x23, Value: []byte("A4H")},
		{Type: diag.ItemSES, Value: bytes.Repeat([]byte{1}, 16)},
		{Type: diag.ItemAPPL, ID: 0x0c, SID: 0x06, Value: bytes.Repeat([]byte{0x11}, 33)},
		{Type: diag.ItemSES, Value: modalSession},
		{Type: diag.ItemAPPL, ID: 0x0c, SID: 0x06, Value: modalGeometry},
		{Type: diag.ItemAPPL, ID: 0x09, SID: 0x0b, Value: modalCursor},
	}}
	encoded, err := state.buildPAIWithAction(nil, "", 12)
	if err != nil {
		t.Fatal(err)
	}
	message, err := diag.ParseMessage(encoded, false)
	if err != nil {
		t.Fatal(err)
	}
	items := diag.ParseItems(message.Body)
	session, ok := findItem(items, diag.ItemSES, 0, 0)
	wantSession := append([]byte(nil), modalSession...)
	wantSession[0], wantSession[1], wantSession[6], wantSession[10] = 0x50, 12, 0, 0
	if !ok || !bytes.Equal(session.Value, wantSession) {
		t.Fatalf("modal Cancel session does not match toolbar mode: %+v", session)
	}
	dynpro, ok := findItem(items, diag.ItemAPPL, 0x05, 0x01)
	if !ok || len(dynpro.Value) != 22 || dynpro.Value[1] != 5 {
		t.Fatalf("modal toolbar did not send blank function dynpro: %+v", dynpro)
	}
	if _, ok := findItem(items, diag.ItemAPPL, 0x0f, 0x01); ok {
		t.Fatal("modal toolbar incorrectly sent UI_EVENT_SOURCE")
	}
	geometry, ok := findItem(items, diag.ItemAPPL, 0x0c, 0x06)
	if !ok || !bytes.Equal(geometry.Value, modalGeometry) {
		t.Fatal("modal toolbar used background geometry")
	}
	cursor, ok := findItem(items, diag.ItemAPPL, 0x09, 0x0b)
	if !ok || !bytes.Equal(cursor.Value, modalCursor) {
		t.Fatal("modal toolbar used background cursor")
	}
}

func TestControlsFromItemsKeepsWireTextReadOnlyAndRevisionsIt(t *testing.T) {
	plain, err := controlsFromItems(nil, screen{}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	bulk := [][]byte{transportWireStrings("GUICORE_BLOB_DIAG_PARSER", strings.Repeat("X", 130))}
	got, err := controlsFromItems(nil, screen{}, bulk, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got.Revision == plain.Revision || got.WireTextTotal != 2 || got.WireTextShown != 2 {
		t.Fatalf("wire transfer was not included in the snapshot: %+v", got)
	}
	fragment := got.Controls[1]
	if fragment.ID != "wire:1" || fragment.TextBytes != 130 || !fragment.Truncated ||
		len(fragment.Actions) != 1 || fragment.Actions[0] != "read" {
		t.Fatalf("wire text was presented as an actionable or unbounded control: %+v", fragment)
	}
}

func TestPendingCallChangesRevisionAndReportsUnsupportedCapability(t *testing.T) {
	current := screen{ControlPending: true}
	first := []diag.Item{{Type: diag.ItemAPPL, ID: 0x08, SID: 0x00, Value: []byte("first pending call")}}
	second := []diag.Item{{Type: diag.ItemAPPL, ID: 0x08, SID: 0x00, Value: []byte("second pending call")}}
	a, err := controlsFromItems(nil, current, nil, first)
	if err != nil {
		t.Fatal(err)
	}
	b, err := controlsFromItems(nil, current, nil, second)
	if err != nil {
		t.Fatal(err)
	}
	if a.Revision == b.Revision || a.PendingCall == nil || a.PendingCall.Supported ||
		a.PendingCall.Kind != "rfc_tr_00" || a.PendingCall.Summary.ControlBytes != len(first[0].Value) {
		t.Fatalf("pending callback identity or capability missing: %+v, %+v", a, b)
	}
}

func TestDropdownAdvertisesSelectKeyOnlyWhenEditable(t *testing.T) {
	observed := append([]byte{0xc0, 0x01, 0x00}, []byte("=DROPDOWN_ENTER_SC ")...)
	atoms := []diag.Atom{
		{EType: 0x7e, Rest: observed},
		{EType: diag.AtomFieldName, Text: "TRDIR-SUBC"},
		{EType: 0x7e, Rest: []byte{0}},
		{EType: diag.AtomFieldName, Text: "TRDIR-RSTAT"},
	}
	items := []diag.Item{{Type: diag.ItemAPPL4, ID: 0x09, SID: 0x02, Value: diag.EncodeDyntAtoms(atoms)}}
	got, err := controlsFromItems(items, screen{}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Controls) != 2 || got.Controls[0].Kind != "dropdown" || got.Controls[0].State != "unset" ||
		got.Controls[0].Name != "TRDIR-SUBC" || got.Controls[0].Function != "=DROPDOWN_ENTER_SC" ||
		!strings.Contains(strings.Join(got.Controls[0].Actions, ","), "select_key") ||
		got.Controls[1].State != "unknown" ||
		strings.Contains(strings.Join(got.Controls[1].Actions, ","), "select_key") {
		t.Fatalf("editable dropdown was not exposed: %+v", got.Controls)
	}
}

func TestRepeatedDynproFieldNamesKeepDistinctReadIDsAndBlockMutation(t *testing.T) {
	atoms := []diag.Atom{
		{EType: diag.AtomInputField, Row: 4, Block: 1, Text: "row one", VisibleLength: 12, MaxChars: 12},
		{EType: diag.AtomFieldName, Text: "TABLE-VALUE"},
		{EType: diag.AtomInputField, Row: 5, Block: 2, Text: "row two", VisibleLength: 12, MaxChars: 12},
		{EType: diag.AtomFieldName, Text: "TABLE-VALUE"},
	}
	items := []diag.Item{{Type: diag.ItemAPPL4, ID: 0x09, SID: 0x02,
		Value: diag.EncodeDyntAtoms(atoms)}}
	snapshot, err := controlsFromItems(items, screen{}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshot.Controls) != 2 || snapshot.Controls[0].ID == snapshot.Controls[1].ID ||
		snapshot.Controls[0].Text != "row one" || snapshot.Controls[1].Text != "row two" {
		t.Fatalf("repeated rows were not individually readable: %+v", snapshot.Controls)
	}
	for _, control := range snapshot.Controls {
		if strings.Contains(strings.Join(control.Actions, ","), "set_text") ||
			!strings.Contains(control.Limitation, "row-specific") {
			t.Fatalf("ambiguous row was offered as mutable: %+v", control)
		}
	}
	state := dialogState{screenItems: items}
	if _, err := state.changedFields(map[string]string{"TABLE-VALUE": "wrong row"}, false); err == nil {
		t.Fatal("name-based PAI silently selected one repeated row")
	}
	if _, err := planUISubmit(snapshot, uiSubmitArgs{ExpectedRevision: snapshot.Revision,
		Fields: map[string]string{snapshot.Controls[1].ID: "wrong row"}}); err == nil {
		t.Fatal("control-ID PAI silently selected one repeated row")
	}
}

func TestSelectedDropdownKeyObservedSuffix(t *testing.T) {
	base := append([]byte{0xc0, 0x01, 0x00}, []byte("=DROPDOWN_ENTER_SC")...)
	if key, ok := selectedDropdownKey(append(append([]byte(nil), base...), ' ')); !ok || key != "" {
		t.Fatalf("unset dropdown = %q, %t", key, ok)
	}
	if key, ok := selectedDropdownKey(append(append([]byte(nil), base...), '1')); !ok || key != "1" {
		t.Fatalf("selected dropdown = %q, %t", key, ok)
	}
	if _, ok := selectedDropdownKey([]byte("other dropdown layout")); ok {
		t.Fatal("unknown dropdown layout was reported as decoded")
	}
}

func TestPlanUISubmitBatchesNamedFieldsAndAdvertisedButton(t *testing.T) {
	snapshot := uiSnapshot{Revision: "current", Controls: []uiControl{
		{ID: "dynpro:0:KO013-AS4TEXT", Source: "dynpro", Kind: "input", Name: "KO013-AS4TEXT", Actions: []string{"read", "set_text"}},
		{ID: "dynpro:0:KO013-AS4USER", Source: "dynpro", Kind: "input", Name: "KO013-AS4USER", Actions: []string{"read", "set_text"}},
		{ID: "dynpro:0:button:8", Source: "dynpro", Kind: "button", Function: "=SAVE", Actions: []string{"read", "click"}},
		{ID: "function:11", Source: "function", Kind: "function", Number: 11, Actions: []string{"read", "click"}},
	}}
	args := uiSubmitArgs{ExpectedRevision: "current", Fields: map[string]string{
		"dynpro:0:KO013-AS4TEXT": "Description", "dynpro:0:KO013-AS4USER": "OWNER"},
		ActionID: "dynpro:0:button:8"}
	plan, err := planUISubmit(snapshot, args)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.values) != 2 || plan.values["KO013-AS4TEXT"] != "Description" ||
		plan.values["KO013-AS4USER"] != "OWNER" || plan.okCode != "=SAVE" || plan.function != -1 {
		t.Fatalf("wrong one-PAI plan: %+v", plan)
	}
	args.ExpectedRevision = "stale"
	if _, err := planUISubmit(snapshot, args); err == nil {
		t.Fatal("stale inventory revision was accepted")
	}
	args.ExpectedRevision = "current"
	args.Fields["wire:0"] = "unsafe"
	if _, err := planUISubmit(snapshot, args); err == nil {
		t.Fatal("unadvertised field was accepted")
	}
	delete(args.Fields, "wire:0")
	args.ActionID = "function:11"
	if _, err := planUISubmit(snapshot, args); err == nil {
		t.Fatal("function event with changed fields was accepted")
	}
	args.Fields = nil
	plan, err = planUISubmit(snapshot, args)
	if err != nil || plan.function != 11 {
		t.Fatalf("standalone advertised function was rejected: %+v, %v", plan, err)
	}
}
