package main

import (
	"bytes"
	"testing"

	"github.com/oisee/open-diag-go/pkg/diag"
)

func TestMenuPathPAIPreservesSessionAndEncodesObservedPositions(t *testing.T) {
	session := []byte{0, 0, 0, 0, 0, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}
	state := dialogState{screenItems: []diag.Item{
		{Type: diag.ItemAPPL, ID: 0x04, SID: 0x26, Value: []byte{0, 0, 0, 1}},
		{Type: diag.ItemSES, Value: session},
		{Type: diag.ItemAPPL, ID: 0x06, SID: 0x23, Value: []byte("A4H")},
	}}
	for _, path := range [][4]byte{{1, 9, 0, 0}, {6, 4, 1, 0}, {6, 4, 4, 2}} {
		wire, err := buildMenuPathPAI(state, path)
		if err != nil {
			t.Fatal(err)
		}
		message, err := diag.ParseMessage(wire, false)
		if err != nil {
			t.Fatal(err)
		}
		issued, ok := findItem(diag.ParseItems(message.Body), diag.ItemSES, 0, 0)
		if !ok || len(issued.Value) != 16 ||
			!bytes.Equal(issued.Value[:5], append([]byte{0x41}, path[:]...)) ||
			!bytes.Equal(issued.Value[5:], session[5:]) {
			t.Fatalf("menu path %v changed the wrong session bytes: %+v", path, issued)
		}
	}
	if !bytes.Equal(session[:5], make([]byte, 5)) {
		t.Fatal("menu path builder mutated the server-issued session item")
	}
	if _, err := buildMenuPathPAI(state, [4]byte{6, 4, 0, 2}); err == nil {
		t.Fatal("menu path accepted a grandchild without a child")
	}
}
