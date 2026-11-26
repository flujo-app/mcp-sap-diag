package main

import (
	"bytes"
	"testing"

	"github.com/oisee/open-diag-go/pkg/diag"
)

func TestEncodeDIAGLZHRoundTrip(t *testing.T) {
	items := []diag.Item{
		{Type: diag.ItemAPPL, ID: 0x04, SID: 0x26, Value: []byte{0, 0, 0, 1}},
		{Type: diag.ItemAPPL, ID: 0x08, SID: 0x01, Value: bytes.Repeat([]byte("version-table"), 100)},
		{Type: diag.ItemEOM},
	}
	wire, err := encodeDIAGLZH(diag.Header{Mode: 1}, items)
	if err != nil {
		t.Fatal(err)
	}
	message, err := diag.ParseMessage(wire, false)
	if err != nil {
		t.Fatal(err)
	}
	if message.Header.Mode != 1 || message.Header.Compress != 2 ||
		!bytes.Equal(message.Body, diag.EncodeItems(items)) {
		t.Fatal("compressed DIAG frame did not round-trip to the original items")
	}
}
