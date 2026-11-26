package main

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"
)

func TestCallbackStreamPagesExactDecompressedBytes(t *testing.T) {
	plain := []byte{0x00, 'A', 0xff, 'B', 'C'}
	request := controlRequest{
		streams:      []controlStreamSummary{{Role: "rfc_queue", Table: "RFC_QUEUE", PlainBytes: len(plain)}},
		plainStreams: [][]byte{plain},
	}
	page, err := callbackStreamFromRequest(request, 0, 1, 3)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(plain)
	if page.Table != "RFC_QUEUE" || page.Role != "rfc_queue" || page.TotalBytes != 5 ||
		page.Hex != "41ff42" || !page.HasMore || page.SHA256 != hex.EncodeToString(digest[:]) {
		t.Fatalf("decompressed queue page lost wire bytes: %+v", page)
	}
	if _, err := callbackStreamFromRequest(request, 0, 0, 4097); err == nil {
		t.Fatal("unbounded stream page was accepted")
	}
	if _, err := callbackStreamFromRequest(request, 1, 0, 1); err == nil ||
		!strings.Contains(err.Error(), "stream index") {
		t.Fatalf("unknown stream was accepted: %v", err)
	}
}
