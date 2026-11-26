package main

import (
	"bytes"
	"encoding/binary"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/oisee/open-diag-go/pkg/alv"
	"github.com/oisee/open-diag-go/pkg/diag"
	"github.com/oisee/vibing-steampunk/pkg/sapcompress"
)

func TestABAPSourceTransferEncodesCompleteBuffer(t *testing.T) {
	source := "REPORT Z_DIAG_TEST.\nWRITE sy-datum."
	value, err := buildABAPSourceTransferValue("127.0.0.1", source)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(value, []byte("ABAP_SOURCE")) || !bytes.Contains(value, []byte("DATABIN")) {
		t.Fatal("source transfer lacks the native SAPLCNDP fields")
	}
	start := bytes.Index(value, []byte("DATABIN")) + len("DATABIN")
	if start < len("DATABIN") || len(value) < start+14 {
		t.Fatal("source transfer lacks DATABIN row metadata")
	}
	if width := binary.BigEndian.Uint32(value[start+6:]); width != sourceTransferRowWidth {
		t.Fatalf("DATABIN row width = %d", width)
	}
	streams := alv.ExtractLZHStreams(value)
	if len(streams) != 1 {
		t.Fatalf("found %d source streams, want one", len(streams))
	}
	plain, err := sapcompress.Decompress(streams[0])
	if err != nil {
		t.Fatal(err)
	}
	units := make([]uint16, len(plain)/2)
	for i := range units {
		units[i] = binary.LittleEndian.Uint16(plain[2*i:])
	}
	want := strings.ReplaceAll(source, "\n", "\r")
	got := strings.TrimRight(string(utf16.Decode(units)), "\x00")
	if got != want {
		t.Fatalf("DATABIN decoded as %q, want %q", got, want)
	}
}

func TestSaveFinalBlockCodecRoundTrip(t *testing.T) {
	plain := bytes.Repeat([]byte("                                000000000O13"), 40)
	packed, err := compressControlLZH(plain)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := finalizeSaveLZH(packed, plain); err != nil {
		t.Fatal(err)
	}
}

func TestSaveTableMarkerIsChangedOnlyInTableHeaders(t *testing.T) {
	value := []byte("PARAMS")
	value = append(value, make([]byte, 20)...)
	value = append(value, 0x7b, 0x02, 0x82, 0xea)
	value = append(value, []byte("VARS")...)
	value = append(value, make([]byte, 20)...)
	value = append(value, 0x7b, 0x02, 0x82, 0xea)
	value = append(value, []byte{0x7b, 0x02, 0x82, 0xea}...) // unrelated payload
	frame, err := diag.EncodeMessage(diag.Header{}, []diag.Item{
		{Type: diag.ItemAPPL, ID: 0x04, SID: 0x26, Value: []byte{0, 0, 0, 1}},
		{Type: diag.ItemAPPL, ID: 0x08, SID: 0x01, Value: value},
		{Type: diag.ItemEOM},
	}, false)
	if err != nil {
		t.Fatal(err)
	}
	patched, err := markSaveReplyTables(frame, 2)
	if err != nil {
		t.Fatal(err)
	}
	msg, err := diag.ParseMessage(patched, false)
	if err != nil {
		t.Fatal(err)
	}
	items := diag.ParseItems(msg.Body)
	got := items[1].Value
	if bytes.Count(got, []byte{0x7b, 0x02, 0x9c, 0xea}) != 2 ||
		bytes.Count(got, []byte{0x7b, 0x02, 0x82, 0xea}) != 1 {
		t.Fatalf("Save table markers were not scoped to table headers: %x", got)
	}
}
