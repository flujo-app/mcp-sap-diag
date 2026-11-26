package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
)

// RFC_TR DataProvider calls can carry scalar parameters and table metadata
// without the compressed VERBS/PARAMS/VARS layout of an OLE callback. This
// inventory reads names, lengths, and dimensions only. It leaves values and
// rows in the bounded wire-region reader until their semantics are validated.
type dataProviderField struct {
	Name              string   `json:"name"`
	Kind              string   `json:"kind"`
	WireOffset        int      `json:"wire_offset"`
	ScalarValueOffset int      `json:"scalar_value_offset,omitempty"`
	ValueBytes        int      `json:"value_bytes"`
	RowWidth          int      `json:"row_width"`
	RowCount          int      `json:"row_count"`
	Actions           []string `json:"actions"`
}

type dataProviderInventory struct {
	Fields     []dataProviderField `json:"fields"`
	Limitation string              `json:"limitation"`
}

func dataProviderFieldName(name []byte) bool {
	if len(name) < 2 || len(name) > 40 {
		return false
	}
	for _, ch := range name {
		if ch != '_' && (ch < 'A' || ch > 'Z') && (ch < '0' || ch > '9') {
			return false
		}
	}
	return true
}

func inventoryDataProviderFields(value []byte) dataProviderInventory {
	result := dataProviderInventory{Fields: []dataProviderField{},
		Limitation: "Only RFC_TR scalar names, value lengths, and table dimensions are decoded; read bounded wire bytes to inspect contents; no reply or widget action is inferred"}
	for at := 0; at+8 <= len(value); at++ {
		if !bytes.Equal(value[at:at+2], []byte{2, 1}) &&
			!bytes.Equal(value[at:at+2], []byte{3, 1}) {
			continue
		}
		nameLength := int(binary.BigEndian.Uint16(value[at+2 : at+4]))
		endName := at + 4 + nameLength
		if nameLength < 2 || nameLength > 40 || endName+6 > len(value) ||
			!dataProviderFieldName(value[at+4:endName]) {
			continue
		}
		name := string(value[at+4 : endName])
		switch {
		case value[at] == 2 && bytes.Equal(value[endName:endName+4], []byte{2, 1, 2, 3}):
			length := int(binary.BigEndian.Uint16(value[endName+4 : endName+6]))
			endValue := endName + 6 + length
			if endValue+2 > len(value) || !bytes.Equal(value[endValue:endValue+2], []byte{2, 3}) {
				continue
			}
			field := dataProviderField{
				Name: name, Kind: "scalar", WireOffset: at,
				ScalarValueOffset: endName + 6, ValueBytes: length,
				Actions: []string{"read_wire_region"},
			}
			if length <= 4096 {
				field.Actions = append(field.Actions, "read_scalar")
			}
			result.Fields = append(result.Fields, field)
			at = endValue + 1
		case value[at] == 3 && endName+16 <= len(value) &&
			bytes.Equal(value[endName:endName+6], []byte{3, 1, 3, 2, 0, 8}) &&
			bytes.Equal(value[endName+14:endName+16], []byte{3, 2}):
			width := binary.BigEndian.Uint32(value[endName+6 : endName+10])
			count := binary.BigEndian.Uint32(value[endName+10 : endName+14])
			if width == 0 || width > maxFrame || count > 1_000_000 {
				continue
			}
			field := dataProviderField{
				Name: name, Kind: "table", WireOffset: at,
				RowWidth: int(width), RowCount: int(count),
				Actions: []string{"read_wire_region"},
			}
			if count > 0 {
				if _, err := readSimpleDataProviderRows(value, field); err == nil {
					field.Actions = append(field.Actions, "read_row")
				}
			}
			result.Fields = append(result.Fields, field)
			at = endName + 15
		}
	}
	return result
}

// readSimpleDataProviderRows returns only uncompressed RFC_TR table rows with
// validated 03 04 framing. Compressed and unfamiliar row forms stay in the
// bounded wire-region reader until a separate decoder is validated.
func readSimpleDataProviderRows(value []byte, field dataProviderField) ([][]byte, error) {
	if field.Kind != "table" || field.RowCount < 1 || field.RowCount > 20 ||
		field.RowWidth < 1 || field.RowWidth > 4096 || field.WireOffset < 0 {
		return nil, errors.New("DataProvider field is not a bounded nonempty table")
	}
	at := field.WireOffset + 4 + len(field.Name) + 16
	rows := make([][]byte, 0, field.RowCount)
	for i := 0; i < field.RowCount; i++ {
		if at+4 > len(value) || !bytes.Equal(value[at:at+2], []byte{3, 4}) {
			return nil, fmt.Errorf("DataProvider row %d is not a simple row", i+1)
		}
		length := int(binary.BigEndian.Uint16(value[at+2 : at+4]))
		at += 4
		if length < 0 || length > field.RowWidth || at+length+2 > len(value) ||
			!bytes.Equal(value[at+length:at+length+2], []byte{3, 4}) {
			return nil, fmt.Errorf("DataProvider row %d has invalid length or terminator", i+1)
		}
		rows = append(rows, append([]byte(nil), value[at:at+length]...))
		at += length + 2
	}
	return rows, nil
}
