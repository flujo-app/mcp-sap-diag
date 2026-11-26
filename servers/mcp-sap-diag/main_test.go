package main

import (
	"bytes"
	"encoding/binary"
	"net"
	"strings"
	"testing"

	"github.com/oisee/open-diag-go/pkg/diag"
)

func TestInvisibleInputValueIsNeverReturned(t *testing.T) {
	const secret = "PASSWORD_VALUE_MUST_NOT_LEAK"
	atom := make([]byte, 19+len(secret))
	binary.BigEndian.PutUint16(atom[:2], uint16(len(atom)))
	atom[4] = diag.AtomInputField
	atom[12] = diag.AttrInvisible
	atom[15] = byte(len(secret))
	atom[16] = byte(len(secret))
	binary.BigEndian.PutUint16(atom[17:19], uint16(len(secret)))
	copy(atom[19:], secret)
	s, drawn, err := decodeScreen([]diag.Item{{Type: diag.ItemAPPL4, ID: 0x09, SID: 0x02, Value: atom}})
	if err != nil || !drawn || len(s.Fields) != 1 {
		t.Fatalf("decodeScreen: drawn=%v fields=%d err=%v", drawn, len(s.Fields), err)
	}
	if !s.Fields[0].Invisible || strings.Contains(s.Fields[0].Text, secret) {
		t.Fatalf("invisible value was exposed: %+v", s.Fields[0])
	}
}

func TestDynproWithoutAtomsIsAScreen(t *testing.T) {
	s, drawn, err := decodeScreen([]diag.Item{
		{Type: diag.ItemAPPL, ID: 0x0c, SID: 0x0a, Value: []byte("SAP Easy Access")},
		{Type: diag.ItemAPPL, ID: 0x05, SID: 0x01, Value: make([]byte, 22)},
	})
	if err != nil || !drawn || s.Title != "SAP Easy Access" || len(s.Fields) != 0 {
		t.Fatalf("empty dynpro: drawn=%v screen=%+v err=%v", drawn, s, err)
	}
}

func TestFramedMalformedDynproStillBecomesInspectableScreen(t *testing.T) {
	valid := diag.EncodeDyntAtoms([]diag.Atom{
		{EType: diag.AtomInputField, Text: "visible", VisibleLength: 10, MaxChars: 10},
		{EType: diag.AtomFieldName, Text: "TEST-FIELD"},
	})
	value := append(append([]byte(nil), valid...), 0, 40, 0, 0, 0x7e)
	payload, err := diag.EncodeMessage(diag.Header{ModeStat: 0}, []diag.Item{
		{Type: diag.ItemAPPL4, ID: 0x09, SID: 0x02, Value: value},
		{Type: diag.ItemEOM},
	}, false)
	if err != nil {
		t.Fatal(err)
	}
	conn, peer := net.Pipe()
	defer conn.Close()
	defer peer.Close()
	s := &liveSession{conn: conn}
	written := make(chan error, 1)
	go func() { written <- writeNI(peer, payload) }()
	current, err := s.readResponse(false)
	if err != nil {
		t.Fatal(err)
	}
	if err := <-written; err != nil {
		t.Fatal(err)
	}
	if !current.Incomplete || len(current.Fields) != 1 || current.Fields[0].Text != "visible" {
		t.Fatalf("framed malformed screen was discarded: %+v", current)
	}
	snapshot, err := s.listControls()
	if err != nil || !snapshot.Incomplete || len(snapshot.Controls) != 2 ||
		snapshot.Controls[1].Kind != "unparsed_atom_tail" {
		t.Fatalf("framed malformed screen had no wire fallback: %+v, %v", snapshot, err)
	}
	if _, err := s.state.buildPAIWithAction(nil, "/nSE38", -1); err == nil ||
		!strings.Contains(err.Error(), "incomplete") {
		t.Fatalf("incomplete screen still accepted a PAI: %v", err)
	}
}

func TestBulkPollEchoesCounterWithoutPayload(t *testing.T) {
	counter := []byte{0, 0, 0, 181}
	poll, err := buildBulkPoll([]diag.Item{{Type: diag.ItemAPPL, ID: 0x04, SID: 0x26, Value: counter}}, 0)
	if err != nil {
		t.Fatal(err)
	}
	msg, err := diag.ParseMessage(poll, false)
	if err != nil {
		t.Fatal(err)
	}
	items := diag.ParseItems(msg.Body)
	if len(items) != 4 || !bytes.Equal(items[0].Value, counter) ||
		items[1].ID != 0x08 || items[1].SID != 0x04 || len(items[1].Value) != 0 {
		t.Fatalf("invalid bulk poll items: %+v", items)
	}
}

func TestFieldNameFollowsItsField(t *testing.T) {
	atoms := []diag.Atom{
		{EType: diag.AtomInputField, Text: "001", VisibleLength: 3, MaxChars: 3},
		{EType: diag.AtomFieldName, Text: "RSYST-MANDT"},
		{EType: diag.AtomOutputField, Text: "Welcome", VisibleLength: 7, MaxChars: 7},
	}
	s, drawn, err := decodeScreen([]diag.Item{{Type: diag.ItemAPPL4, ID: 0x09, SID: 0x02,
		Value: diag.EncodeDyntAtoms(atoms)}})
	if err != nil || !drawn || len(s.Fields) != 2 {
		t.Fatalf("decodeScreen: drawn=%v fields=%d err=%v", drawn, len(s.Fields), err)
	}
	if s.Fields[0].Name != "RSYST-MANDT" || s.Fields[1].Name != "" {
		t.Fatalf("field names attached to wrong atoms: %+v", s.Fields)
	}
}

func TestChangedFieldsUsesNamedInputAndRejectsPassword(t *testing.T) {
	atoms := []diag.Atom{
		{EType: diag.AtomInputField, Text: "EN", VisibleLength: 2, MaxChars: 2},
		{EType: diag.AtomFieldName, Text: "RSYST-LANGU"},
		{EType: diag.AtomInputField, Attr: diag.AttrInvisible, VisibleLength: 12, MaxChars: 40},
		{EType: diag.AtomFieldName, Text: "RSYST-BCODE"},
	}
	s := dialogState{screenItems: []diag.Item{{Type: diag.ItemAPPL4, ID: 0x09, SID: 0x02,
		Value: diag.EncodeDyntAtoms(atoms)}}}
	changed, err := s.changedFields(map[string]string{"rsyst-langu": "DE"}, false)
	if err != nil || len(changed) != 1 || changed[0].Text != "DE" || changed[0].Flags[1]&1 == 0 {
		t.Fatalf("visible change not encoded: %+v, %v", changed, err)
	}
	if _, err := s.changedFields(map[string]string{"RSYST-BCODE": "secret"}, false); err == nil {
		t.Fatal("invisible password input was accepted by generic field tool")
	}
}

func TestProgramTypeDropdownMatchesNativePAI(t *testing.T) {
	combo := diag.Atom{EType: 0x7e, Flags: [2]byte{4, 0}, Block: 1, Row: 7, Col: 23,
		Rest: []byte{0xc0, 1, 0, 0, 0, 0x20}}
	atoms := []diag.Atom{
		{EType: diag.AtomInputField, Row: 0, Col: 23, VisibleLength: 30, MaxChars: 60},
		{EType: diag.AtomFieldName, Text: "RS38M-REPTI"},
		combo,
		{EType: diag.AtomFieldName, Text: "TRDIR-SUBC"},
	}
	s := dialogState{screenItems: []diag.Item{
		{Type: diag.ItemAPPL, ID: 0x04, SID: 0x26, Value: []byte{0, 0, 0, 19}},
		{Type: diag.ItemSES, Value: make([]byte, 16)},
		{Type: diag.ItemAPPL, ID: 0x06, SID: 0x23, Value: []byte("A4H")},
		{Type: diag.ItemAPPL, ID: 0x05, SID: 0x01, Value: make([]byte, 22)},
		{Type: diag.ItemAPPL4, ID: 0x09, SID: 0x02, Value: diag.EncodeDyntAtoms(atoms)},
	}}
	changed, err := s.changedFields(map[string]string{"TRDIR-SUBC": "1", "RS38M-REPTI": "DIAG MCP test"}, false)
	if err != nil || len(changed) != 2 {
		t.Fatalf("changed fields: %+v, %v", changed, err)
	}
	pai, err := s.buildPAIWithOK(changed, "=DROPDOWN_ENTER_SC")
	if err != nil {
		t.Fatal(err)
	}
	msg, err := diag.ParseMessage(pai, false)
	if err != nil {
		t.Fatal(err)
	}
	items := diag.ParseItems(msg.Body)
	var dropdown, event, cursor []byte
	for _, item := range items {
		switch {
		case item.ID == 0x09 && item.SID == 0x02:
			got, err := diag.ParseDyntAtoms(item.Value)
			if err != nil || len(got) != 2 {
				t.Fatalf("PAI atoms: %+v, %v", got, err)
			}
			dropdown = got[1].Encode()
		case item.ID == 0x0f && item.SID == 0x01:
			event = item.Value
		case item.ID == 0x09 && item.SID == 0x0b:
			cursor = item.Value
		}
	}
	wantDropdown := []byte{0, 19, 4, 0, 0x79, 0, 1, 0, 0, 7, 0, 23, 0xc0, 0, 1, 0x3c, 0, 1, '1'}
	wantEvent := []byte{2, 0, 10, 0, 1, 0, 0, 0, 0, 0, 7, 0, 23, 0, 1, 0}
	wantCursor := []byte{1, 0, 7, 0, 23, 0, 0, 0, 0, 0}
	if !bytes.Equal(dropdown, wantDropdown) || !bytes.Equal(event, wantEvent) || !bytes.Equal(cursor, wantCursor) {
		t.Fatalf("native dropdown PAI mismatch: atom=%x event=%x cursor=%x", dropdown, event, cursor)
	}
}

func TestLocalObjectPAIUsesSessionFunctionAndPackageCursor(t *testing.T) {
	atoms := []diag.Atom{
		{EType: diag.AtomInputField, Row: 3, Col: 26, VisibleLength: 30, MaxChars: 30},
		{EType: diag.AtomFieldName, Text: "KO007-L_DEVCLASS"},
	}
	s := dialogState{screenItems: []diag.Item{
		{Type: diag.ItemAPPL, ID: 0x04, SID: 0x26, Value: []byte{0, 0, 0, 41}},
		{Type: diag.ItemSES, Value: make([]byte, 16)},
		{Type: diag.ItemAPPL, ID: 0x06, SID: 0x23, Value: []byte("A4H")},
		{Type: diag.ItemAPPL, ID: 0x05, SID: 0x01, Value: make([]byte, 22)},
		{Type: diag.ItemAPPL, ID: 0x0c, SID: 0x06, Value: make([]byte, 33)},
		{Type: diag.ItemAPPL, ID: 0x0a, SID: 0x01, Value: make([]byte, 9)},
		{Type: diag.ItemAPPL4, ID: 0x09, SID: 0x02, Value: diag.EncodeDyntAtoms(atoms)},
	}}
	pai, err := s.buildPAIWithAction(nil, "", -2)
	if err != nil {
		t.Fatal(err)
	}
	msg, err := diag.ParseMessage(pai, false)
	if err != nil {
		t.Fatal(err)
	}
	var session, cursor []byte
	for _, item := range diag.ParseItems(msg.Body) {
		if item.Type == diag.ItemSES {
			session = item.Value
		}
		if item.ID == 0x09 && item.SID == 0x0b {
			cursor = item.Value
		}
		if item.ID == 0x09 && item.SID == 0x02 || item.ID == 0x09 && item.SID == 0x0a ||
			item.ID == 0x0a && item.SID == 0x01 || item.ID == 0x0f && item.SID == 0x01 {
			t.Fatalf("unexpected item in Local Object PAI: %02x.%02x", item.ID, item.SID)
		}
	}
	if len(session) != 16 || !bytes.Equal(session[:2], []byte{0x50, 0x07}) ||
		!bytes.Equal(cursor, []byte{1, 0, 3, 0, 26, 0, 0, 0, 0, 0}) {
		t.Fatalf("Local Object PAI mismatch: session=%x cursor=%x", session, cursor)
	}
}

func TestEditorSavePAIUsesSessionFunctionEleven(t *testing.T) {
	s := dialogState{screenItems: []diag.Item{
		{Type: diag.ItemAPPL, ID: 0x04, SID: 0x26, Value: []byte{0, 0, 0, 27}},
		{Type: diag.ItemSES, Value: make([]byte, 16)},
		{Type: diag.ItemAPPL, ID: 0x06, SID: 0x23, Value: []byte("A4H")},
		{Type: diag.ItemAPPL, ID: 0x05, SID: 0x01, Value: make([]byte, 22)},
		{Type: diag.ItemAPPL, ID: 0x0c, SID: 0x06, Value: make([]byte, 33)},
		{Type: diag.ItemAPPL, ID: 0x0a, SID: 0x01, Value: make([]byte, 9)},
		{Type: diag.ItemAPPL, ID: 0x09, SID: 0x12, Value: []byte{0, 0, 0}},
	}}
	pai, err := s.buildPAIWithAction(nil, "", -3)
	if err != nil {
		t.Fatal(err)
	}
	msg, err := diag.ParseMessage(pai, false)
	if err != nil {
		t.Fatal(err)
	}
	var session []byte
	var emptyAtom, marker bool
	for _, item := range diag.ParseItems(msg.Body) {
		if item.Type == diag.ItemSES {
			session = item.Value
		}
		if item.ID == 0x09 && item.SID == 0x0a {
			emptyAtom = true
		}
		if item.ID == 0x09 && item.SID == 0x12 {
			marker = true
		}
		if item.ID == 0x0c && item.SID == 0x04 || item.ID == 0x09 && item.SID == 0x02 ||
			item.ID == 0x0f && item.SID == 0x01 {
			t.Fatalf("editor Save PAI included unexpected item %02x/%02x", item.ID, item.SID)
		}
	}
	if len(session) != 16 || !bytes.Equal(session[:2], []byte{0x50, 0x0b}) || !emptyAtom || !marker {
		t.Fatalf("editor Save PAI mismatch: session=%x empty=%v marker=%v", session, emptyAtom, marker)
	}
}

func TestFunctionEventDoesNotEchoProtectedEditorField(t *testing.T) {
	atoms := []diag.Atom{{EType: diag.AtomInputField, Attr: diag.AttrProtected,
		Row: 7, Col: 12, Text: "RSPARAM", VisibleLength: 7, MaxChars: 40}}
	s := dialogState{screenItems: []diag.Item{
		{Type: diag.ItemAPPL, ID: 0x04, SID: 0x26, Value: []byte{0, 0, 0, 6}},
		{Type: diag.ItemSES, Value: make([]byte, 16)},
		{Type: diag.ItemAPPL, ID: 0x06, SID: 0x23, Value: []byte("A4H")},
		{Type: diag.ItemAPPL, ID: 0x05, SID: 0x01, Value: make([]byte, 22)},
		{Type: diag.ItemAPPL4, ID: 0x09, SID: 0x02, Value: diag.EncodeDyntAtoms(atoms)},
	}}
	pai, err := s.buildPAIWithFunction(3)
	if err != nil {
		t.Fatal(err)
	}
	msg, err := diag.ParseMessage(pai, false)
	if err != nil {
		t.Fatal(err)
	}
	items := diag.ParseItems(msg.Body)
	var empty bool
	var event []byte
	for _, item := range items {
		if item.ID == 0x09 && item.SID == 0x02 {
			t.Fatal("protected editor field was echoed as a changed input")
		}
		if item.ID == 0x09 && item.SID == 0x0a {
			empty = true
		}
		if item.ID == 0x0f && item.SID == 0x01 {
			event = item.Value
		}
	}
	if !empty || len(event) != 16 || event[5] != 3 ||
		!bytes.Equal(event[10:14], []byte{0, 0, 0, 0}) {
		t.Fatalf("protected editor function event malformed: empty=%v event=%x", empty, event)
	}
}
