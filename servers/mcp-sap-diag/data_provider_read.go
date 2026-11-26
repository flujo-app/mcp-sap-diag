package main

import (
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"

	"github.com/oisee/open-diag-go/pkg/diag"
)

type dataProviderScalarArgs struct {
	ExpectedRevision string `json:"expected_revision" jsonschema:"Revision returned by diag_list_controls"`
	Name             string `json:"name" jsonschema:"Scalar name returned by pending_call.data_provider.fields"`
}

type dataProviderRowArgs struct {
	ExpectedRevision string `json:"expected_revision" jsonschema:"Revision returned by diag_list_controls"`
	Name             string `json:"name" jsonschema:"Table name returned by pending_call.data_provider.fields"`
	Row              int    `json:"row" jsonschema:"One-based row number in the observed table"`
}

type dataProviderValue struct {
	Name         string `json:"name"`
	Kind         string `json:"kind"`
	Row          int    `json:"row,omitempty"`
	WireOffset   int    `json:"wire_offset"`
	Bytes        int    `json:"bytes"`
	Hex          string `json:"hex"`
	Text         string `json:"text,omitempty"`
	TextEncoding string `json:"text_encoding,omitempty"`
	Limitation   string `json:"limitation"`
}

func pendingDataProviderBytes(state dialogState, revision string) ([]byte, error) {
	if revision == "" || revision != revisionForItems(state.screenItems,
		state.bulkItems, state.recentItems, state.screen.ControlPending) {
		return nil, errors.New("screen revision changed; call diag_list_controls again")
	}
	if !state.screen.ControlPending {
		return nil, errors.New("no DataProvider request is pending")
	}
	for _, item := range state.recentItems {
		if (item.Type == diag.ItemAPPL || item.Type == diag.ItemAPPL4) && item.ID == 0x08 && item.SID == 0x00 {
			return item.Value, nil
		}
	}
	return nil, errors.New("pending frame has no RFC_TR.00 item")
}

func uniqueDataProviderField(value []byte, name, kind string) (dataProviderField, error) {
	if !dataProviderFieldName([]byte(name)) {
		return dataProviderField{}, errors.New("DataProvider field name is invalid")
	}
	var selected dataProviderField
	count := 0
	for _, field := range inventoryDataProviderFields(value).Fields {
		if field.Name == name && field.Kind == kind {
			selected = field
			count++
		}
	}
	if count != 1 {
		return dataProviderField{}, fmt.Errorf("DataProvider %s %q is absent or ambiguous", kind, name)
	}
	return selected, nil
}

func dataProviderValueFromBytes(field dataProviderField, row int, offset int, data []byte) dataProviderValue {
	out := dataProviderValue{Name: field.Name, Kind: field.Kind, Row: row,
		WireOffset: offset, Bytes: len(data), Hex: hex.EncodeToString(data),
		Limitation: "Observed RFC_TR bytes; application meaning and mutation actions are not inferred"}
	if printable, ok := printableValueText(data); ok && printable != "" {
		out.Text = printable
		out.TextEncoding = "printable ASCII"
	}
	return out
}

func readDataProviderScalarFromState(state dialogState, args dataProviderScalarArgs) (dataProviderValue, error) {
	value, err := pendingDataProviderBytes(state, args.ExpectedRevision)
	if err != nil {
		return dataProviderValue{}, err
	}
	field, err := uniqueDataProviderField(value, args.Name, "scalar")
	if err != nil {
		return dataProviderValue{}, err
	}
	if field.ValueBytes > 4096 || field.ScalarValueOffset+field.ValueBytes > len(value) {
		return dataProviderValue{}, errors.New("DataProvider scalar exceeds the bounded read size")
	}
	return dataProviderValueFromBytes(field, 0, field.ScalarValueOffset,
		value[field.ScalarValueOffset:field.ScalarValueOffset+field.ValueBytes]), nil
}

func readDataProviderRowFromState(state dialogState, args dataProviderRowArgs) (dataProviderValue, error) {
	value, err := pendingDataProviderBytes(state, args.ExpectedRevision)
	if err != nil {
		return dataProviderValue{}, err
	}
	field, err := uniqueDataProviderField(value, args.Name, "table")
	if err != nil {
		return dataProviderValue{}, err
	}
	if args.Row < 1 || args.Row > field.RowCount {
		return dataProviderValue{}, errors.New("DataProvider row is outside the observed table")
	}
	rows, err := readSimpleDataProviderRows(value, field)
	if err != nil {
		return dataProviderValue{}, fmt.Errorf("DataProvider table row is not safely decoded: %w; use diag_read_wire_region", err)
	}
	rowAt := field.WireOffset + 4 + len(field.Name) + 16
	for i := 0; i < args.Row-1; i++ {
		rowAt += 4 + int(binary.BigEndian.Uint16(value[rowAt+2:rowAt+4])) + 2
	}
	// readSimpleDataProviderRows already validated each preceding row marker,
	// length, and terminator, so this points to the selected row's value.
	return dataProviderValueFromBytes(field, args.Row, rowAt+4, rows[args.Row-1]), nil
}

func (s *liveSession) readDataProviderScalar(args dataProviderScalarArgs) (dataProviderValue, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conn == nil {
		return dataProviderValue{}, errors.New("no DIAG session is open")
	}
	return readDataProviderScalarFromState(s.state, args)
}

func (s *liveSession) readDataProviderRow(args dataProviderRowArgs) (dataProviderValue, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conn == nil {
		return dataProviderValue{}, errors.New("no DIAG session is open")
	}
	return readDataProviderRowFromState(s.state, args)
}
