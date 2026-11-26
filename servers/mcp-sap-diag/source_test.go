package main

import (
	"encoding/binary"
	"fmt"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/oisee/open-diag-go/pkg/alv"
	"github.com/oisee/open-diag-go/pkg/diag"
)

func TestDecodeShortReportSourceDATABINRows(t *testing.T) {
	// The live A4H editor used a 120-byte first row and a partial second
	// row for this short report, with TOTALSIZE counting only source bytes.
	want := "REPORT Z_DIAG_MCP_250925I.\nWRITE / 'DIAG_MCP_CLASSIC_LIST'.\nWRITE / sy-datum."
	units := utf16.Encode([]rune(strings.ReplaceAll(want, "\n", "\r")))
	source := make([]byte, 2*len(units))
	for i, unit := range units {
		binary.LittleEndian.PutUint16(source[i*2:], unit)
	}
	if len(source) <= 120 || len(source) > 240 {
		t.Fatalf("fixture must have two source rows, got %d bytes", len(source))
	}
	plain := append([]byte("TOTALSIZE"), 2, 1, 2, 3, 0, 4)
	plain = binary.LittleEndian.AppendUint32(plain, uint32(len(source)))
	plain = append(plain, []byte("DATABIN")...)
	plain = append(plain, 3, 1, 3, 2, 0, 8)
	plain = binary.BigEndian.AppendUint32(plain, 120)
	plain = binary.BigEndian.AppendUint32(plain, 2)
	plain = append(plain, 3, 2, 3, 4, 0, 120)
	plain = append(plain, source[:120]...)
	plain = append(plain, 3, 4, 3, 4, 0, byte(len(source)-120))
	plain = append(plain, source[120:]...)
	compressed, err := alv.Compress(plain)
	if err != nil {
		t.Fatal(err)
	}
	items := []diag.Item{{Type: diag.ItemAPPL, ID: 0x08, SID: 0x00, Value: compressed}}
	got, err := decodeReportSource(items, "Z_DIAG_MCP_250925I")
	if err != nil || got.Source != want {
		t.Fatalf("decoded short source = %#v, %v", got, err)
	}
	// A wrong second-row length must not be silently accepted as source.
	broken := append([]byte(nil), plain...)
	broken[len(broken)-len(source[120:])-1]--
	if _, ok := sourceDATABIN(broken); ok {
		t.Fatal("accepted malformed DATABIN row")
	}
}

func TestDecodeNestedReportSource(t *testing.T) {
	want := "REPORT RSPARAM.\nWRITE 'ready'.\n"
	wireText := strings.ReplaceAll(want, "\n", "\r")
	units := utf16.Encode([]rune(wireText))
	textBytes := make([]byte, 0, 2*len(units)+8)
	for _, u := range units {
		textBytes = append(textBytes, byte(u), byte(u>>8))
	}
	textBytes = append(textBytes, make([]byte, 8)...)
	inner, err := alv.Compress(textBytes)
	if err != nil {
		t.Fatal(err)
	}
	outer, err := alv.Compress(inner)
	if err != nil {
		t.Fatal(err)
	}
	items := []diag.Item{{Type: diag.ItemAPPL, ID: 0x08, SID: 0x00, Value: outer}}
	got, err := decodeReportSource(items, "rsparam")
	if err != nil {
		t.Fatal(err)
	}
	if got.Program != "RSPARAM" || got.Source != want {
		t.Fatalf("decoded report: %+v", got)
	}
	if _, err := decodeReportSource(items, "OTHER"); err == nil {
		t.Fatal("returned source for a different program")
	}
}

func TestUTF16LEReportAcceptsShortValidSource(t *testing.T) {
	for _, want := range []string{
		"REPORT Z_SHORT.",
		"REPORT Z_SHORT.\nWRITE / 'ready'.",
		"REPORT Z_SHORT.\nWRITE / '�'.",
	} {
		units := utf16.Encode([]rune(want))
		wire := make([]byte, 2*len(units))
		for i, unit := range units {
			binary.LittleEndian.PutUint16(wire[i*2:], unit)
		}
		got, ok := utf16LEReport(wire, "Z_SHORT")
		if !ok || got != want {
			t.Fatalf("short report was rejected: %q, %t", got, ok)
		}
	}
	noise := "prefix Z_SHORT REPORT Z_SHORT."
	units := utf16.Encode([]rune(noise))
	wire := make([]byte, 2*len(units))
	for i, unit := range units {
		binary.LittleEndian.PutUint16(wire[i*2:], unit)
	}
	if _, ok := utf16LEReport(wire, "Z_SHORT"); ok {
		t.Fatal("one-line callback noise was mistaken for report source")
	}
	malformed := append([]byte("R\x00E\x00P\x00O\x00R\x00T\x00 \x00Z\x00_\x00S\x00H\x00O\x00R\x00T\x00.\x00\n\x00"), 0x00, 0xd8)
	if _, ok := utf16LEReport(malformed, "Z_SHORT"); ok {
		t.Fatal("unpaired UTF-16 surrogate was accepted")
	}
}

func TestDecodeReportSourceAcrossFixedEditorRecords(t *testing.T) {
	var want strings.Builder
	want.WriteString("* Program description: RSPFPAR\n")
	for i := 0; i < 1200; i++ {
		fmt.Fprintf(&want, "DATA lv_%04d TYPE string VALUE '%016x'.\n", i, uint64(i)*0x9e3779b97f4a7c15)
	}
	wireText := strings.ReplaceAll(want.String(), "\n", "\r")
	units := utf16.Encode([]rune(wireText))
	textBytes := make([]byte, 0, 2*len(units)+8)
	for _, u := range units {
		textBytes = append(textBytes, byte(u), byte(u>>8))
	}
	textBytes = append(textBytes, make([]byte, 8)...)
	inner, err := alv.Compress(textBytes)
	if err != nil {
		t.Fatal(err)
	}
	const rowWidth, headerWidth = 1853, 68
	rows := (len(inner) + rowWidth - headerWidth - 1) / (rowWidth - headerWidth)
	if rows < 2 {
		t.Fatalf("fixture compressed to %d bytes; it must cross a record boundary", len(inner))
	}
	queue := make([]byte, rows*rowWidth)
	for row, off := 0, 0; row < rows; row++ {
		n := copy(queue[row*rowWidth+headerWidth:(row+1)*rowWidth], inner[off:])
		off += n
	}
	outer, err := alv.Compress(queue)
	if err != nil {
		t.Fatal(err)
	}
	items := []diag.Item{{Type: diag.ItemAPPL, ID: 0x08, SID: 0x00, Value: outer}}
	got, err := decodeReportSource(items, "RSPFPAR")
	if err != nil {
		t.Fatal(err)
	}
	if got.Source != want.String() {
		t.Fatalf("decoded %d characters, want %d", len(got.Source), want.Len())
	}
}
