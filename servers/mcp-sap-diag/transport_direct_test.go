package main

import (
	"encoding/binary"
	"testing"
)

func transportWireStrings(values ...string) []byte {
	out := []byte{0x01, 0x00, 0xff}
	for _, value := range values {
		var length [2]byte
		binary.BigEndian.PutUint16(length[:], uint16(len(value)))
		out = append(out, length[:]...)
		out = append(out, value...)
	}
	return out
}

func TestParseObservedTransportChunksJoinsItems(t *testing.T) {
	chunks := [][]byte{
		transportWireStrings("GUICORE_BLOB_DIAG_PARSER", "A4HK900106", "DEVELOPER", "First test request", "A4HK900131", "AB", "Second test request"),
		transportWireStrings("A4HK900045"),
		transportWireStrings("DEVELOPER", "Description after a chunk boundary", "A4HK900106", "DEVELOPER", "Duplicate request"),
	}
	got, err := parseObservedTransportChunks(chunks, "DEVELOPER")
	if err != nil {
		t.Fatal(err)
	}
	if got.ObservedCount != 3 || got.IncompleteRows != 0 || got.Partial {
		t.Fatalf("unexpected coverage: %+v", got)
	}
	if got.Requests[0].ID != "A4HK900106" || got.Requests[0].Description != "First test request" ||
		got.Requests[1].ID != "A4HK900131" || got.Requests[1].Owner != "AB" ||
		got.Requests[2].ID != "A4HK900045" {
		t.Fatalf("unexpected decoded requests: %+v", got.Requests)
	}
}

func TestParseObservedTransportChunksReassemblesSplitOwner(t *testing.T) {
	wire := transportWireStrings("GUICORE_BLOB_DIAG_PARSER", "A4HK900045", "DEVELOPER", "Across RFC_TR item boundary")
	cut := len(wire) - len("Across RFC_TR item boundary") - 2 - 4
	got, err := parseObservedTransportChunks([][]byte{wire[:cut], wire[cut:]}, "DEVELOPER")
	if err != nil {
		t.Fatal(err)
	}
	if got.ObservedCount != 1 || got.IncompleteRows != 0 || got.Requests[0].Owner != "DEVELOPER" {
		t.Fatalf("split owner was not restored: %+v", got)
	}
}

func TestParseObservedTransportChunksStillReportsIncompleteLastRow(t *testing.T) {
	got, err := parseObservedTransportChunks([][]byte{transportWireStrings("A4HK900045")}, "DEVELOPER")
	if err != nil {
		t.Fatal(err)
	}
	if got.ObservedCount != 0 || got.IncompleteRows != 1 || !got.Partial {
		t.Fatalf("missing owner was silently accepted: %+v", got)
	}
}
