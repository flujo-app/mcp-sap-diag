package main

import (
	"bytes"
	"encoding/binary"
	"errors"
)

// buildObservedVersionDataProviderReply returns one declared GUI 7.40
// DataProvider table. Scalar names, table widths, and row framing are shared
// with other RFC_TR DataProvider replies; the four values are the virtual
// frontend version profile validated against the saved native A4H trace.
func buildObservedVersionDataProviderReply(address string, formatRow []byte) ([]byte, error) {
	if len(formatRow) != 78 {
		return nil, errors.New("GUI version DataProvider needs one observed 78-byte FORMAT row")
	}
	lead, err := buildControlReplyLeadIn(address)
	if err != nil {
		return nil, err
	}
	out := append([]byte(nil), lead...)
	for _, parameter := range []struct {
		name  string
		value []byte
	}{
		{"TYPE", []byte("APPLICATION")},
		{"SUBTYPE", []byte("X-R3TABLE")},
		{"DATE", []byte("00000000")},
		{"TIME", []byte("000000")},
		{"DESCRIPTION", nil},
		{"TOTALSIZE", []byte{0, 0, 0, 0}},
		{"PLATTFORM", nil},
	} {
		out, err = appendControlScalarParameter(out, parameter.name, parameter.value)
		if err != nil {
			return nil, err
		}
	}
	out, err = appendControlSimpleTableHeader(out, "DATAASC", 1024, 4)
	if err != nil {
		return nil, err
	}
	plain := buildObservedGuiVersionDataRows()
	compressed, err := compressControlLZH(plain)
	if err != nil {
		return nil, err
	}
	// The native DataProvider row counts one zero byte after its LZH stream.
	compressed = append(compressed, 0)
	if len(compressed)+8 > 250 {
		return nil, errors.New("GUI version DATAASC stream exceeds one RFC_TR row")
	}
	dataRow := make([]byte, 250)
	copy(dataRow, []byte{0x7b, 0x02, 0x6f, 0xea})
	binary.BigEndian.PutUint32(dataRow[4:8], uint32(len(compressed)))
	copy(dataRow[8:], compressed)
	out = append(out, 0x03, 0x05, 0x00, 0xfa)
	out = append(out, dataRow...)
	out = append(out, 0x03, 0x05, 0x03, 0x06, 0x00, 0x00, 0x03, 0x06)
	out, err = appendControlSimpleTableHeader(out, "FORMAT", 80, 1)
	if err != nil {
		return nil, err
	}
	out = append(out, 0x03, 0x04, 0x00, 0x4e)
	out = append(out, formatRow...)
	out = append(out, 0x03, 0x04)
	out, err = appendControlSimpleTableHeader(out, "PROPS", 80, 0)
	if err != nil {
		return nil, err
	}
	// The elapsed-time slot is a frontend presentation field. The native
	// trace used a nonzero value; zero has worked in other A4H DP replies.
	out = append(out, 0x06, 0x67, 0x00, 0x08)
	out = append(out, bytes.Repeat([]byte{0}, 6)...)
	out = append(out, 0x52, 0x40)
	out = append(out, 0x06, 0x67, 0xff, 0xff, 0, 0, 0xff, 0xff)
	return out, nil
}
