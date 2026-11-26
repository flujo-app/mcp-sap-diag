package main

import (
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
)

// appendControlScalarParameter serializes the scalar name/value framing
// observed in native RFC_TR.01 responses. The value may be binary.
func appendControlScalarParameter(out []byte, name string, value []byte) ([]byte, error) {
	if len(name) == 0 || len(name) > 0xffff || len(value) > 0xffff {
		return nil, errors.New("Control Framework scalar parameter is too large")
	}
	out = append(out, 0x02, 0x01)
	out = binary.BigEndian.AppendUint16(out, uint16(len(name)))
	out = append(out, name...)
	out = append(out, 0x02, 0x01, 0x02, 0x03)
	out = binary.BigEndian.AppendUint16(out, uint16(len(value)))
	out = append(out, value...)
	out = append(out, 0x02, 0x03)
	return out, nil
}

// appendControlSimpleTableHeader writes the native DataProvider table header:
// table name, fixed record width, and logical record count.
func appendControlSimpleTableHeader(out []byte, name string, width, count int) ([]byte, error) {
	if len(name) == 0 || len(name) > 0xffff || width < 0 || count < 0 {
		return nil, errors.New("Control Framework table header has invalid dimensions")
	}
	out = append(out, 0x03, 0x01)
	out = binary.BigEndian.AppendUint16(out, uint16(len(name)))
	out = append(out, name...)
	out = append(out, 0x03, 0x01, 0x03, 0x02, 0x00, 0x08)
	out = binary.BigEndian.AppendUint32(out, uint32(width))
	out = binary.BigEndian.AppendUint32(out, uint32(count))
	out = append(out, 0x03, 0x02)
	return out, nil
}

// buildClientTableReply answers SAPLCNDP/DP_GET_CLIENT_TABLE from an observed
// DataProvider grid. The FORMAT stream's plain bytes come from the pending
// request; column names come from the previously decoded queue catalog. The
// C2 values are declared frontend presentation choices, as in native SAP GUI.
func buildClientTableReply(address string, formatPlain []byte, grid decodedCallbackGrid,
	profile observedGridDataProfile) ([]byte, error) {
	if len(formatPlain) != 320 || len(grid.summary.Columns) == 0 ||
		len(grid.summary.Columns) != len(profile.ColumnC2) {
		return nil, errors.New("client-table reply needs the observed 320-byte format and matching catalog")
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
	out, err = appendControlSimpleTableHeader(out, "DATAASC", 44, len(grid.summary.Columns))
	if err != nil {
		return nil, err
	}
	for index, column := range grid.summary.Columns {
		if !validCallbackGridFieldName(column.Name) || len(column.Name) > 33 ||
			profile.ColumnC2[index] <= 0 || profile.ColumnC2[index] > 9999 {
			return nil, fmt.Errorf("client-table column %d has unsupported name or width", index)
		}
		row := make([]byte, 42)
		copy(row[:33], strings.Repeat(" ", 33))
		copy(row[:33], column.Name)
		binary.BigEndian.PutUint32(row[33:37], uint32(index+1))
		binary.BigEndian.PutUint32(row[37:41], uint32(profile.ColumnC2[index]))
		out = append(out, 0x03, 0x04, 0x00, 0x2a)
		out = append(out, row...)
		out = append(out, 0x03, 0x04)
	}
	out, err = appendControlSimpleTableHeader(out, "FORMAT", 80, 4)
	if err != nil {
		return nil, err
	}
	compressed, err := compressControlLZH(formatPlain)
	if err != nil {
		return nil, err
	}
	// Both native client-table replies mark their first DEFLATE block final.
	// The ordinary control-table writer leaves it open; A4H rejects that form
	// for this FORMAT value with CALL_FUNCTION_LZ_EXPAND_ERROR.
	compressed, err = finalizeSaveLZH(compressed, formatPlain)
	if err != nil {
		return nil, err
	}
	// The two native GUI client-table streams each count ten zero bytes after
	// their compressed data. The Go writer contributes two, so keep the same
	// declared trailing slack before placing this stream in the FORMAT row.
	compressed = append(compressed, make([]byte, 8)...)
	if len(compressed)+8 > 250 {
		return nil, errors.New("client-table FORMAT stream exceeds the observed one-row A4H layout")
	}
	formatRow := make([]byte, 250)
	copy(formatRow, []byte{0x7b, 0x02, 0x9c, 0xea})
	binary.BigEndian.PutUint32(formatRow[4:8], uint32(len(compressed)))
	copy(formatRow[8:], compressed)
	out = append(out, 0x03, 0x05, 0x00, 0xfa)
	out = append(out, formatRow...)
	out = append(out, 0x03, 0x05, 0x03, 0x06, 0x00, 0x00, 0x03, 0x06)
	out, err = appendControlSimpleTableHeader(out, "PROPS", 80, 0)
	if err != nil {
		return nil, err
	}
	out = append(out, 0x06, 0x67, 0x00, 0x08, 0, 0, 0, 0, 0, 0)
	out = binary.BigEndian.AppendUint16(out, profile.ClientTableFooterCode)
	out = append(out, 0x06, 0x67, 0xff, 0xff, 0, 0, 0xff, 0xff)
	return out, nil
}
