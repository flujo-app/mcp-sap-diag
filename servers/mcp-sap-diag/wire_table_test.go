package main

import (
	"encoding/binary"
	"fmt"
	"net"
	"testing"
)

func fixedStrideTextRows(rows int) []byte {
	const stride = 128
	out := make([]byte, rows*stride)
	put := func(at int, value string) {
		binary.BigEndian.PutUint16(out[at:], uint16(len(value)))
		copy(out[at+2:], value)
	}
	for row := 0; row < rows; row++ {
		base := row * stride
		put(base, fmt.Sprintf("ITEM%02d", row))
		put(base+24, "OWNER")
		put(base+52, fmt.Sprintf("Description %02d", row))
	}
	return out
}

func TestWireTableCandidateDetectsAnonymousFixedStrideRows(t *testing.T) {
	wire := fixedStrideTextRows(7)
	chunks := [][]byte{wire[:128+28], wire[128+28:]}
	candidate, tokens, err := detectWireTableCandidate(chunks)
	if err != nil {
		t.Fatal(err)
	}
	if candidate == nil || candidate.Rows != 7 || candidate.Columns != 3 ||
		candidate.StrideBytes != 128 || candidate.Confidence != "structural_only" ||
		candidate.PhaseKnown || candidate.Kind != "repeated_text_groups" || len(tokens) != 21 {
		t.Fatalf("unexpected candidate: %+v, tokens=%d", candidate, len(tokens))
	}
	if candidate.startToken != 0 || tokens[3].Text != "ITEM01" {
		t.Fatalf("row boundary was lost: %+v", candidate)
	}
	if len(candidate.FieldProfiles) != 3 ||
		candidate.FieldProfiles[0].OffsetBytes != 0 ||
		candidate.FieldProfiles[0].Identifiers != 7 ||
		candidate.FieldProfiles[1].OffsetBytes != 24 ||
		candidate.FieldProfiles[1].Identifiers != 7 ||
		candidate.FieldProfiles[2].OffsetBytes != 52 ||
		candidate.FieldProfiles[2].Text != 7 {
		t.Fatalf("structural field profiles changed: %+v", candidate.FieldProfiles)
	}

	first, second := net.Pipe()
	defer first.Close()
	defer second.Close()
	session := &liveSession{conn: first}
	session.state.bulkItems = chunks
	snapshot, err := session.listControls()
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.WireTable == nil || snapshot.WireTable.Rows != 7 {
		t.Fatalf("candidate missing from inventory: %+v", snapshot.WireTable)
	}
	control, err := session.readControl(uiControlIDArgs{ID: candidate.ID,
		ExpectedRevision: snapshot.Revision})
	if err != nil || control.Kind != "repeated_text_groups" ||
		control.State != "structural_only" || control.RowCount != 7 ||
		control.ColumnCount != 3 || len(control.Actions) != 2 ||
		control.Actions[1] != "read_rows" || control.Limitation == "" {
		t.Fatalf("candidate was not a limited read-only control: %+v, %v", control, err)
	}
	page, err := session.readWireTableRows(wireTableRowsArgs{ID: candidate.ID,
		ExpectedRevision: snapshot.Revision, Start: 1, Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Rows) != 2 || page.Rows[0][0] != "ITEM01" ||
		page.Rows[1][2] != "Description 02" || !page.HasMore {
		t.Fatalf("unexpected page: %+v", page)
	}
	if _, err := session.readWireTableRows(wireTableRowsArgs{ID: candidate.ID,
		ExpectedRevision: "stale", Start: 0, Limit: 1}); err == nil {
		t.Fatal("stale revision was accepted")
	}
}

func TestWireTableCandidateRequiresRepeatedGeometry(t *testing.T) {
	if candidate, _, err := detectWireTableCandidate([][]byte{fixedStrideTextRows(4)}); err != nil || candidate != nil {
		t.Fatalf("four rows should be insufficient: %+v, %v", candidate, err)
	}
}
