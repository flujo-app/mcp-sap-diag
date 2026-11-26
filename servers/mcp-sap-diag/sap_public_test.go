package main

import (
	"strings"
	"testing"

	"github.com/oisee/open-diag-go/pkg/diag"
)

func TestSAPCaptionAndStrictLocator(t *testing.T) {
	if got := sapCaption("@10\\QDisplay@ Display"); got != "Display" {
		t.Fatalf("SAP icon caption = %q", got)
	}
	snapshot := uiSnapshot{Controls: []uiControl{
		{ID: "dynpro:button", Source: "dynpro", Kind: "button",
			Text: "@10\\QDisplay@ Display", Actions: []string{"read", "click"}},
		{ID: "function:7", Source: "function", Kind: "function",
			Text: "Display", Actions: []string{"read", "click"}},
	}}
	control, err := matchLocator(snapshot, sapLocator{Role: "button", Name: "Display"})
	if err != nil || control.ID != "dynpro:button" {
		t.Fatalf("visible Display button was not located: %+v, %v", control, err)
	}
	if _, err := matchLocator(snapshot, sapLocator{Name: "Display"}); err == nil ||
		!strings.Contains(err.Error(), "matches 2 controls") {
		t.Fatalf("ambiguous caption should list candidates: %v", err)
	}
}

func TestSAPViewRedactsAndMarksStagedValue(t *testing.T) {
	snapshot := uiSnapshot{Revision: "r1", Title: "Example", DialogLayers: 1,
		Controls: []uiControl{
			{ID: "field:program", Source: "dynpro", Kind: "input", Name: "PROGRAM",
				Text: "OLD", Actions: []string{"read", "set_text"}},
			{ID: "field:password", Source: "dynpro", Kind: "input", Name: "PASSWORD",
				Text: "", Redacted: true, Actions: []string{"read"}},
			{ID: "menu:1:1", Source: "menu", Kind: "menu_item", Menu: "System",
				Text: "Services", Actions: []string{"read"}},
		}}
	u := &sapUI{staged: map[string]string{"field:program": "NEW"}, stagedRevision: "r1"}
	view := u.view(snapshot)
	if view.Status != "staged" || view.StagedFields != 1 {
		t.Fatalf("staged status = %+v", view)
	}
	if got := view.Tree.Children[0]; got.Value != "NEW" || !got.Pending ||
		len(got.Actions) != 1 || got.Actions[0] != "set_value" {
		t.Fatalf("staged control = %+v", got)
	}
	if got := view.Tree.Children[1]; got.Value != "" || !got.Redacted ||
		len(got.Actions) != 0 {
		t.Fatalf("invisible control leaked a value or mutation action: %+v", got)
	}
	if len(view.Tree.Children) != 2 || len(view.Menus) != 1 || view.Menus[0] != "System" {
		t.Fatalf("menu was not summarized separately: %+v", view)
	}
	snapshot.Revision = "r2"
	view = u.view(snapshot)
	if view.StagedFields != 0 || view.Status != "ready" {
		t.Fatalf("staged value survived screen change: %+v", view)
	}
}

func TestSAPViewAdvertisesObservedDropdownKeySelection(t *testing.T) {
	snapshot := uiSnapshot{Revision: "r1", Controls: []uiControl{{
		ID: "dynpro:1:TRDIR-SUBC", Source: "dynpro", Kind: "dropdown",
		Name: "TRDIR-SUBC", State: "selected", SelectedKey: "1",
		Actions: []string{"read", "select_key"},
	}}}
	view := (&sapUI{}).view(snapshot)
	if len(view.Tree.Children) != 1 {
		t.Fatalf("dropdown node missing: %+v", view.Tree)
	}
	node := view.Tree.Children[0]
	if node.Role != "combobox" || node.Value != "1" || node.State != "selected" ||
		len(node.Actions) != 1 || node.Actions[0] != "select" {
		t.Fatalf("observed dropdown key is not selectable: %+v", node)
	}
}

func TestSAPViewDistinguishesSAPErrorAndBlockedCallback(t *testing.T) {
	u := &sapUI{}
	snapshot := uiSnapshot{Revision: "r1", Diagnostic: "E: RSPARAMS",
		DialogLayers: 1, Controls: []uiControl{}}
	view := u.view(snapshot)
	if view.Status != "sap_error" || view.Message != "E: RSPARAMS" ||
		len(view.Limitations) == 0 {
		t.Fatalf("SAP error was presented as a ready screen: %+v", view)
	}
	snapshot.ControlPending = true
	snapshot.PendingCall = &uiPendingCall{Kind: "rfc_tr_00", Supported: false,
		Reason: "unknown callback"}
	view = u.view(snapshot)
	if view.Status != "blocked" || view.Recovery != "sap_reset" ||
		view.Pending == nil || view.Pending.Reason != "unknown callback" {
		t.Fatalf("unsupported callback did not advertise safe recovery: %+v", view)
	}
}

func TestSAPStatusMessageKeepsObservedWireMetadata(t *testing.T) {
	item := diag.Item{Type: diag.ItemAPPL, ID: 0x0c, SID: 0x03,
		Value: []byte("E\x00AB  \x00042\x00 \x00RSPARAMS")}
	full := diag.Item{Type: diag.ItemAPPL, ID: 0x06, SID: 0x0b,
		Value: []byte("E: Program RSPARAMS does not exist")}
	message := statusMessageFromItems([]diag.Item{item, full}, "E: RSPARAMS")
	if message == nil || message.Type != "E" || message.Class != "AB" ||
		message.Number != "042" || message.Text != "RSPARAMS" ||
		message.FullText != "Program RSPARAMS does not exist" {
		t.Fatalf("status message fields not retained: %+v", message)
	}
	view := (&sapUI{}).view(uiSnapshot{Diagnostic: "E: RSPARAMS", StatusMessage: message})
	if view.Message != "E: Program RSPARAMS does not exist" || view.Status != "sap_error" {
		t.Fatalf("full native message not presented: %+v", view)
	}
	if stale := statusMessageFromItems([]diag.Item{item, full}, "E: OTHER"); stale != nil {
		t.Fatalf("stale status item attached to another diagnostic: %+v", stale)
	}
	wrongKind := full
	wrongKind.Value = []byte("W: unrelated")
	if got := statusMessageFromItems([]diag.Item{item, wrongKind}, "E: RSPARAMS"); got == nil || got.FullText != "" {
		t.Fatalf("unmatched message text was accepted: %+v", got)
	}
}
