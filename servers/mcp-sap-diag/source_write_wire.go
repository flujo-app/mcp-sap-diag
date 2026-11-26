package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"unicode/utf16"

	"github.com/oisee/open-diag-go/pkg/diag"
)

const sourceTransferRowWidth = 120

func appendTransferScalar(out []byte, name string, value []byte, first bool) ([]byte, error) {
	if len(name) > 0xffff || len(value) > 0xffff {
		return nil, errors.New("source transfer scalar exceeds 65535 bytes")
	}
	if first {
		out = append(out, 2, 1)
	} else {
		out = append(out, 2, 3, 2, 1)
	}
	out = binary.BigEndian.AppendUint16(out, uint16(len(name)))
	out = append(out, name...)
	out = append(out, 2, 1, 2, 3)
	out = binary.BigEndian.AppendUint16(out, uint16(len(value)))
	out = append(out, value...)
	return out, nil
}

// buildABAPSourceTransferValue returns the SAPLCNDP data-transfer reply seen
// after a native SE38 editor Save. The source is UTF-16LE, CR-delimited, and
// padded to 120-byte DATABIN rows before SAP-LZH compression. The four-byte
// transfer prefix was observed on A4H GUI 7.40 and needs validation elsewhere.
func buildABAPSourceTransferValue(address, source string) ([]byte, error) {
	if source == "" || len(source) > maxSourceStream || strings.ContainsAny(source, "\x00\r") {
		return nil, errors.New("ABAP source must be nonempty LF-delimited text without NUL or CR")
	}
	lead, err := buildControlReplyLeadIn(address)
	if err != nil {
		return nil, err
	}
	units := utf16.Encode([]rune(strings.ReplaceAll(source, "\n", "\r")))
	if len(units) == 0 || len(units) > maxSourceStream/2 {
		return nil, errors.New("UTF-16LE source exceeds the 8 MiB transfer limit")
	}
	actualBytes := len(units) * 2
	rows := (actualBytes + sourceTransferRowWidth - 1) / sourceTransferRowWidth
	plain := make([]byte, rows*sourceTransferRowWidth)
	for i, unit := range units {
		binary.LittleEndian.PutUint16(plain[i*2:], unit)
	}
	compressed, err := compressControlLZH(plain)
	if err != nil {
		return nil, err
	}
	// The native DATABIN length counted ten zero slack bytes after the
	// compressed stream. Row markers describe 250-byte wire rows.
	declared := len(compressed) + 10
	if declared > maxFrame || rows > int(^uint32(0)) {
		return nil, errors.New("compressed ABAP source exceeds the DIAG transfer limit")
	}
	out := append([]byte(nil), lead...)
	for i, scalar := range []struct {
		name  string
		value []byte
	}{
		{"TYPE", []byte("APPLICATION")},
		{"SUBTYPE", []byte("ABAP_SOURCE")},
		{"DATE", []byte("00000000")},
		{"TIME", []byte("000000")},
		{"DESCRIPTION", nil},
		{"TOTALSIZE", binary.LittleEndian.AppendUint32(nil, uint32(actualBytes))},
		{"PLATTFORM", nil},
	} {
		out, err = appendTransferScalar(out, scalar.name, scalar.value, i == 0)
		if err != nil {
			return nil, err
		}
	}
	out = append(out, 2, 3, 3, 1, 0, 7)
	out = append(out, "DATABIN"...)
	out = append(out, 3, 1, 3, 2, 0, 8)
	out = binary.BigEndian.AppendUint32(out, sourceTransferRowWidth)
	out = binary.BigEndian.AppendUint32(out, uint32(rows))
	transfer := make([]byte, 0, 8+declared)
	transfer = append(transfer, 0x7b, 0x02, 0x9c, 0xea)
	transfer = binary.BigEndian.AppendUint32(transfer, uint32(declared))
	transfer = append(transfer, compressed...)
	transfer = append(transfer, bytes.Repeat([]byte{0}, 10)...)
	for offset := 0; offset < len(transfer); offset += 250 {
		marker := []byte{3, 5, 3, 5, 0, 250}
		if offset == 0 {
			marker[1] = 2
		}
		out = append(out, marker...)
		end := offset + 250
		if end > len(transfer) {
			out = append(out, transfer[offset:]...)
			out = append(out, bytes.Repeat([]byte{0}, end-len(transfer))...)
		} else {
			out = append(out, transfer[offset:end]...)
		}
	}
	out = append(out, 3, 5, 3, 6, 0, 0)
	for i, table := range []string{"FORMAT", "PROPS"} {
		marker := []byte{3, 2, 3, 1, 0, byte(len(table))}
		if i == 0 {
			marker[1] = 6
		}
		out = append(out, marker...)
		out = append(out, table...)
		out = append(out, 3, 1, 3, 2, 0, 8)
		out = binary.BigEndian.AppendUint32(out, 80)
		out = binary.BigEndian.AppendUint32(out, 0)
	}
	out = append(out, 3, 2, 6, 0x67, 0, 8, 0, 0, 0, 0, 0, 0x40, 0x53, 0x40)
	out = append(out, 6, 0x67, 0xff, 0xff, 0, 0, 0xff, 0xff)
	if len(out) > maxFrame {
		return nil, fmt.Errorf("ABAP source transfer value is %d bytes, exceeding DIAG limit", len(out))
	}
	return out, nil
}

func buildABAPSourceTransferFrame(counter diag.Item, address, source string) ([]byte, error) {
	if counter.Type != diag.ItemAPPL || counter.ID != 0x04 || counter.SID != 0x26 || len(counter.Value) != 4 {
		return nil, errors.New("ABAP source transfer requires a four-byte ST_USER counter")
	}
	value, err := buildABAPSourceTransferValue(address, source)
	if err != nil {
		return nil, err
	}
	return diag.EncodeMessage(diag.Header{ModeStat: 0}, []diag.Item{
		counter,
		{Type: diag.ItemAPPL, ID: 0x08, SID: 0x01, Value: value},
		{Type: diag.ItemEOM},
		{Type: diag.ItemEOM},
	}, false)
}
