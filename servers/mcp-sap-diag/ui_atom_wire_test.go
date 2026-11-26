package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"net"
	"testing"

	"github.com/oisee/open-diag-go/pkg/diag"
)

func TestDynproWireReadKeepsUnknownBytesAndRedactsInvisibleField(t *testing.T) {
	atoms := []diag.Atom{
		{EType: diag.AtomInputField, Attr: diag.AttrInvisible, Text: "demo-secret", VisibleLength: 11, MaxChars: 11},
		{EType: diag.AtomFieldName, Text: "RSYST-BCODE"},
		{EType: 0x77, Rest: []byte{0, 0xab, 0xcd, 0xef}},
		{EType: 0x76, Rest: []byte{diag.AttrInvisible, 0xab, 0xcd}},
	}
	value := diag.EncodeDyntAtoms(atoms)
	conn, peer := net.Pipe()
	defer conn.Close()
	defer peer.Close()
	s := &liveSession{conn: conn, state: dialogState{screenItems: []diag.Item{
		{Type: diag.ItemAPPL4, ID: 0x09, SID: 0x02, Value: value},
	}}}
	snapshot, err := s.listControls()
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshot.Controls) != 3 {
		t.Fatalf("got %d controls, want 3", len(snapshot.Controls))
	}
	if snapshot.Controls[0].Text != "" || !snapshot.Controls[0].Redacted {
		t.Fatal("invisible field was exposed in the inventory")
	}
	_, err = s.readControlWire(uiAtomWireArgs{ID: snapshot.Controls[0].ID,
		ExpectedRevision: snapshot.Revision, Limit: 32})
	if err == nil {
		t.Fatal("invisible field exposed raw bytes")
	}
	if !snapshot.Controls[2].Redacted {
		t.Fatal("raw atom with invisible attribute was not redacted")
	}
	if _, err := s.readControlWire(uiAtomWireArgs{ID: snapshot.Controls[2].ID,
		ExpectedRevision: snapshot.Revision, Limit: 32}); err == nil {
		t.Fatal("raw invisible atom exposed bytes")
	}
	unknown := snapshot.Controls[1]
	if unknown.Kind != "0x77" || unknown.ParserStatus != "raw" || unknown.Limitation == "" {
		t.Fatalf("unknown atom lacks a clear limitation: %+v", unknown)
	}
	want := atoms[2].Encode()
	page, err := s.readControlWire(uiAtomWireArgs{ID: unknown.ID,
		ExpectedRevision: snapshot.Revision, Offset: 2, Limit: 4})
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := hex.DecodeString(page.Hex)
	if err != nil || !bytes.Equal(decoded, want[2:6]) ||
		page.TotalBytes != len(want) || !page.HasMore {
		t.Fatalf("raw atom page differs from the observed item: %+v, %v", page, err)
	}
	sum := sha256.Sum256(want)
	if page.SHA256 != hex.EncodeToString(sum[:]) {
		t.Fatal("raw atom hash differs from the observed item")
	}
	if _, err := s.readControlWire(uiAtomWireArgs{ID: unknown.ID,
		ExpectedRevision: "stale", Limit: 4}); err == nil {
		t.Fatal("stale wire read was accepted")
	}
}

func TestMalformedDynproTailKeepsInventoryAndRequiresExplicitRawRead(t *testing.T) {
	valid := diag.EncodeDyntAtoms([]diag.Atom{
		{EType: diag.AtomInputField, Text: "visible", VisibleLength: 10, MaxChars: 10},
		{EType: diag.AtomFieldName, Text: "TEST-FIELD"},
	})
	tail := append([]byte{0, 32, 0, 0}, []byte("potential invisible value")...)
	value := append(append([]byte(nil), valid...), tail...)
	conn, peer := net.Pipe()
	defer conn.Close()
	defer peer.Close()
	s := &liveSession{conn: conn, state: dialogState{screenItems: []diag.Item{
		{Type: diag.ItemAPPL4, ID: 0x09, SID: 0x02, Value: value},
	}}}
	snapshot, err := s.listControls()
	if err != nil {
		t.Fatal(err)
	}
	if !snapshot.Incomplete || len(snapshot.Limitations) != 1 || len(snapshot.Controls) != 2 {
		t.Fatalf("malformed group erased the inventory or its limitation: %+v", snapshot)
	}
	field, malformed := snapshot.Controls[0], snapshot.Controls[1]
	if field.Text != "visible" || len(field.Actions) != 2 ||
		malformed.ParserStatus != "malformed" || malformed.WireBytes != len(tail) {
		t.Fatalf("malformed group retained unsafe actions or lost wire metadata: %+v", snapshot.Controls)
	}
	if _, err := planUISubmit(snapshot, uiSubmitArgs{ExpectedRevision: snapshot.Revision}); err == nil {
		t.Fatal("generic Enter remained enabled on a malformed screen")
	}
	metadata, err := s.readControlWire(uiAtomWireArgs{ID: malformed.ID,
		ExpectedRevision: snapshot.Revision, Limit: 4096})
	if err != nil || metadata.Hex != "" || metadata.WithheldBytes != len(tail) ||
		metadata.TotalBytes != len(tail) {
		t.Fatalf("unparsed tail leaked bytes without explicit opt-in: %+v, %v", metadata, err)
	}
	raw, err := s.readControlWire(uiAtomWireArgs{ID: malformed.ID,
		ExpectedRevision: snapshot.Revision, Limit: 4096, AllowUnparsed: true})
	if err != nil || raw.Hex != hex.EncodeToString(tail) || raw.WithheldBytes != 0 {
		t.Fatalf("explicit unparsed wire read failed: %+v, %v", raw, err)
	}
	parsed, err := s.readControlWire(uiAtomWireArgs{ID: field.ID,
		ExpectedRevision: snapshot.Revision, Limit: 4096})
	if err != nil || parsed.TotalBytes == 0 {
		t.Fatalf("valid atom before malformed tail was unreadable: %+v, %v", parsed, err)
	}
}
