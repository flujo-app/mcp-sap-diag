package main

import (
	"bytes"
	"testing"

	"github.com/oisee/vibing-steampunk/pkg/sapcompress"
)

func TestCompressControlLZH(t *testing.T) {
	plain := bytes.Repeat([]byte("000000000O1"), 6000)
	stream, err := compressControlLZH(plain)
	if err != nil {
		t.Fatal(err)
	}
	if len(stream) < 10 || !bytes.Equal(stream[4:8], []byte{0x12, 0x1f, 0x9d, 0x02}) {
		t.Fatal("missing SAP-LZH stream header")
	}
	decoded, err := sapcompress.Decompress(stream)
	if err != nil || !bytes.Equal(decoded, plain) {
		t.Fatal("SAP-LZH table did not round trip")
	}
}

func TestCompressControlLZHRejectsInvalidLength(t *testing.T) {
	if _, err := compressControlLZH(nil); err == nil {
		t.Fatal("empty table should be rejected")
	}
}
