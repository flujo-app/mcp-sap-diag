package main

import (
	"net"
	"strings"
	"testing"

	"github.com/oisee/open-diag-go/pkg/diag"
)

func TestPositionedDynproRowsReadAndRedact(t *testing.T) {
	atoms := []diag.Atom{}
	for row := 4; row <= 6; row++ {
		for _, col := range []int{1, 4, 7} {
			value := "visible"
			attr := byte(diag.AttrProtected)
			if row == 5 && col == 7 {
				value, attr = "private", diag.AttrProtected|diag.AttrInvisible
			}
			atoms = append(atoms, diag.Atom{EType: diag.AtomInputField,
				Row: row, Col: col, Attr: attr, Text: value,
				VisibleLength: 12, MaxChars: 12})
		}
	}
	items := []diag.Item{{Type: diag.ItemAPPL4, ID: 0x09, SID: 0x02,
		Value: diag.EncodeDyntAtoms(atoms)}}
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()
	session := &liveSession{conn: client, state: dialogState{screenItems: items}}
	snapshot, err := session.listControls()
	if err != nil {
		t.Fatal(err)
	}
	var group *uiControl
	for i := range snapshot.Controls {
		if snapshot.Controls[i].Kind == "positioned_rows" {
			group = &snapshot.Controls[i]
		}
	}
	if group == nil || group.RowCount != 3 || group.ColumnCount != 3 ||
		strings.Contains(strings.Join(group.Actions, ","), "click") ||
		!strings.Contains(group.Limitation, "selection") {
		t.Fatalf("repeated row geometry was not exposed as read-only: %+v", group)
	}
	page, err := session.readDynproRows(uiDynproRowsArgs{ID: group.ID,
		ExpectedRevision: snapshot.Revision, Start: 1, Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 3 || len(page.Rows) != 2 || page.Rows[0].Row != 5 ||
		len(page.Rows[0].Cells) != 3 || !page.Rows[0].Cells[2].Redacted ||
		page.Rows[0].Cells[2].Text != "" || page.HasMore {
		t.Fatalf("positioned row page lost geometry or leaked an invisible value: %+v", page)
	}
	if _, err := session.readDynproRows(uiDynproRowsArgs{ID: group.ID,
		ExpectedRevision: "stale", Start: 0, Limit: 1}); err == nil {
		t.Fatal("stale positioned row read was accepted")
	}
}

func TestPositionedDynproRowsRequireRepeatedGeometry(t *testing.T) {
	atoms := []diag.Atom{}
	for row := 4; row <= 6; row++ {
		columns := []int{1, 4, 7}
		if row == 5 {
			columns[2] = 8
		}
		for _, col := range columns {
			atoms = append(atoms, diag.Atom{EType: diag.AtomInputField,
				Row: row, Col: col, Text: "value", VisibleLength: 8, MaxChars: 8})
		}
	}
	snapshot, err := controlsFromItems([]diag.Item{{Type: diag.ItemAPPL4,
		ID: 0x09, SID: 0x02, Value: diag.EncodeDyntAtoms(atoms)}}, screen{}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, control := range snapshot.Controls {
		if control.Kind == "positioned_rows" {
			t.Fatalf("unequal row positions were grouped as a table: %+v", control)
		}
	}
}
