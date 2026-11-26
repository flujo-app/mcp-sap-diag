package main

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"github.com/oisee/open-diag-go/pkg/alv"
	"github.com/oisee/vibing-steampunk/pkg/sapcompress"
)

const (
	maxCallbackGridColumns     = 64
	maxCallbackGridRows        = 10000
	maxCallbackGridPageRows    = 20
	maxCallbackGridCellText    = 512
	maxCallbackGridNestedBlobs = 256
)

var callbackGridRowMarker = []byte{0xff, 0xff, 0xff, 0xff}

type callbackGridColumn struct {
	Index int    `json:"index"`
	Name  string `json:"name"`
}

type callbackGridCell struct {
	Column        int    `json:"column"`
	Text          string `json:"text,omitempty"`
	TextSupported bool   `json:"text_supported"`
	TextTruncated bool   `json:"text_truncated,omitempty"`
	ColourField   uint32 `json:"colour_field"`
	Missing       bool   `json:"missing,omitempty"`
	RawPrefixHex  string `json:"raw_prefix_hex,omitempty"`
}

type callbackGridRow struct {
	RowNumber int                `json:"row_number"`
	Complete  bool               `json:"complete"`
	Cells     []callbackGridCell `json:"cells"`
}

type callbackGridSummary struct {
	Index                int                  `json:"index"`
	CatalogQueueObject   int                  `json:"catalog_queue_object"`
	DataQueueObject      int                  `json:"data_queue_object"`
	CatalogRecordBytes   int                  `json:"catalog_record_bytes"`
	CellSlotBytes        int                  `json:"cell_slot_bytes"`
	CompleteRows         int                  `json:"complete_rows"`
	PartialTrailingCells int                  `json:"partial_trailing_cells"`
	TotalRows            int                  `json:"total_rows"`
	Columns              []callbackGridColumn `json:"columns"`
	Interpretation       string               `json:"interpretation"`
}

type callbackGridListArgs struct {
	ExpectedRevision string `json:"expected_revision" jsonschema:"Revision returned by diag_list_controls"`
}

type callbackGridList struct {
	Grids       []callbackGridSummary `json:"grids"`
	Description string                `json:"description"`
}

type callbackGridRowsArgs struct {
	ExpectedRevision string `json:"expected_revision" jsonschema:"Revision returned by diag_list_controls"`
	Grid             int    `json:"grid" jsonschema:"Zero-based grid index returned by diag_list_callback_grids"`
	Start            int    `json:"start" jsonschema:"Zero-based first row"`
	Limit            int    `json:"limit" jsonschema:"Number of rows, 1 through 20"`
}

type callbackGridRowsPage struct {
	Grid        int               `json:"grid"`
	Start       int               `json:"start"`
	Total       int               `json:"total"`
	Rows        []callbackGridRow `json:"rows"`
	HasMore     bool              `json:"has_more"`
	Description string            `json:"description"`
}

type callbackGridCatalog struct {
	objectIndex int
	recordBytes int
	columns     []callbackGridColumn
}

type callbackGridData struct {
	objectIndex int
	slotBytes   int
	complete    int
	partial     int
	rows        []callbackGridRow
}

type decodedCallbackGrid struct {
	summary callbackGridSummary
	rows    []callbackGridRow
}

func validCallbackGridFieldName(name string) bool {
	if name == "" || len(name) > 30 {
		return false
	}
	for index, char := range name {
		if char >= 'A' && char <= 'Z' || char == '_' || char == '/' {
			continue
		}
		if index > 0 && char >= '0' && char <= '9' {
			continue
		}
		return false
	}
	return true
}

// A catalog record starts with a 30-byte, space-padded field name. The native
// A4H GUI used 904-byte records and the headless 7.40 profile used 576-byte
// records. Try bounded fixed widths and accept only a complete unique catalog.
func detectCallbackGridCatalog(plain []byte, objectIndex int) (callbackGridCatalog, bool) {
	if len(plain) < 192 || len(plain) > maxFrame {
		return callbackGridCatalog{}, false
	}
	var best callbackGridCatalog
	for count := 1; count <= maxCallbackGridColumns; count++ {
		if len(plain)%count != 0 {
			continue
		}
		width := len(plain) / count
		if width < 192 || width > 4096 || width%8 != 0 {
			continue
		}
		columns := make([]callbackGridColumn, 0, count)
		seen := map[string]bool{}
		valid := true
		for index := 0; index < count; index++ {
			record := plain[index*width : (index+1)*width]
			name := strings.TrimRight(string(record[:30]), " ")
			if !validCallbackGridFieldName(name) || seen[name] {
				valid = false
				break
			}
			seen[name] = true
			columns = append(columns, callbackGridColumn{Index: index, Name: name})
		}
		if valid && len(columns) > len(best.columns) {
			best = callbackGridCatalog{objectIndex: objectIndex, recordBytes: width, columns: columns}
		}
	}
	return best, len(best.columns) > 0
}

func callbackGridCellText(raw []byte) (string, bool, bool, string) {
	trimmed := bytes.TrimRight(raw, " \x00")
	for _, char := range trimmed {
		if char < 0x20 || char > 0x7e {
			prefix := trimmed
			if len(prefix) > 32 {
				prefix = prefix[:32]
			}
			return "", false, false, hex.EncodeToString(prefix)
		}
	}
	truncated := len(trimmed) > maxCallbackGridCellText
	if truncated {
		trimmed = trimmed[:maxCallbackGridCellText]
	}
	return string(trimmed), true, truncated, ""
}

func readCallbackGridRow(plain []byte, at, slotBytes, columnCount, rowNumber, availableCells int) callbackGridRow {
	row := callbackGridRow{RowNumber: rowNumber, Complete: availableCells == columnCount,
		Cells: make([]callbackGridCell, 0, columnCount)}
	for column := 0; column < columnCount; column++ {
		cell := callbackGridCell{Column: column}
		if column >= availableCells {
			cell.Missing = true
			row.Cells = append(row.Cells, cell)
			continue
		}
		slot := plain[at+(column+1)*slotBytes : at+(column+2)*slotBytes]
		cell.ColourField = binary.LittleEndian.Uint32(slot[8:12])
		// Both native and headless A4H slots have a 12-byte cell header and
		// a 52-byte non-text trailer around a variable-width text region.
		cell.Text, cell.TextSupported, cell.TextTruncated, cell.RawPrefixHex =
			callbackGridCellText(slot[12 : len(slot)-52])
		row.Cells = append(row.Cells, cell)
	}
	return row
}

// Data rows have a marker slot followed by one fixed-width slot per catalog
// column. The row marker, row number, cell indexes, and consecutive row stride
// are checked before exposing cells. A trailing partial row is marked clearly.
func detectCallbackGridData(plain []byte, catalog callbackGridCatalog, objectIndex int) (callbackGridData, bool) {
	columns := len(catalog.columns)
	if columns == 0 || len(plain) < 48 || !bytes.HasPrefix(plain, callbackGridRowMarker) ||
		binary.LittleEndian.Uint32(plain[8:12]) != 0 {
		return callbackGridData{}, false
	}
	firstRow := binary.LittleEndian.Uint32(plain[4:8])
	if firstRow == 0 || firstRow > 1<<20 {
		return callbackGridData{}, false
	}
	for search := 12; search+12 <= len(plain); {
		relative := bytes.Index(plain[search:], callbackGridRowMarker)
		if relative < 0 {
			break
		}
		stride := search + relative
		search = stride + 4
		if stride%(columns+1) != 0 || binary.LittleEndian.Uint32(plain[stride+4:stride+8]) != firstRow+1 ||
			binary.LittleEndian.Uint32(plain[stride+8:stride+12]) != 0 {
			continue
		}
		slotBytes := stride / (columns + 1)
		if slotBytes < 64 || slotBytes > 4096 || slotBytes%8 != 0 {
			continue
		}
		complete := len(plain) / stride
		if complete == 0 || complete > maxCallbackGridRows {
			continue
		}
		remainder := len(plain) % stride
		if remainder != 0 && (remainder%slotBytes != 0 || remainder < slotBytes) {
			continue
		}
		partialCells := 0
		if remainder > 0 {
			partialCells = remainder/slotBytes - 1
		}
		rows := make([]callbackGridRow, 0, complete+1)
		valid := true
		for rowIndex := 0; rowIndex < complete+boolInt(remainder > 0); rowIndex++ {
			at := rowIndex * stride
			if at+12 > len(plain) || !bytes.Equal(plain[at:at+4], callbackGridRowMarker) ||
				binary.LittleEndian.Uint32(plain[at+4:at+8]) != firstRow+uint32(rowIndex) ||
				binary.LittleEndian.Uint32(plain[at+8:at+12]) != 0 {
				valid = false
				break
			}
			available := columns
			if rowIndex == complete && remainder > 0 {
				available = partialCells
			}
			for column := 0; column < available; column++ {
				slot := plain[at+(column+1)*slotBytes : at+(column+2)*slotBytes]
				if binary.LittleEndian.Uint32(slot[:4]) != uint32(column+1) ||
					binary.LittleEndian.Uint32(slot[4:8]) != firstRow+uint32(rowIndex) {
					valid = false
					break
				}
			}
			if !valid {
				break
			}
			rows = append(rows, readCallbackGridRow(plain, at, slotBytes, columns,
				int(firstRow)+rowIndex, available))
		}
		if valid {
			return callbackGridData{objectIndex: objectIndex, slotBytes: slotBytes,
				complete: complete, partial: partialCells, rows: rows}, true
		}
	}
	return callbackGridData{}, false
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

func callbackGridNestedPlain(payload []byte) ([][]byte, error) {
	streams := alv.ExtractLZHStreams(payload)
	if len(streams) > maxCallbackGridNestedBlobs {
		return nil, errors.New("queue object has too many nested compressed streams")
	}
	var plain [][]byte
	for _, stream := range streams {
		header, err := sapcompress.ParseHeader(stream)
		if err != nil || header.Length <= 0 || header.Length > maxFrame {
			continue
		}
		decoded, err := sapcompress.Decompress(stream)
		if err == nil {
			plain = append(plain, decoded)
		}
	}
	return plain, nil
}

func decodeCallbackGrids(request controlRequest) ([]decodedCallbackGrid, error) {
	objects, err := parseCallbackQueueObjects(request)
	if err != nil {
		return nil, err
	}
	type blob struct {
		object int
		plain  []byte
	}
	var blobs []blob
	for _, object := range objects {
		plain, err := callbackGridNestedPlain(object.payload)
		if err != nil {
			return nil, err
		}
		for _, decoded := range plain {
			blobs = append(blobs, blob{object: object.info.Index, plain: decoded})
		}
	}
	var catalogs []callbackGridCatalog
	for _, candidate := range blobs {
		if catalog, ok := detectCallbackGridCatalog(candidate.plain, candidate.object); ok {
			catalogs = append(catalogs, catalog)
		}
	}
	var grids []decodedCallbackGrid
	for _, catalog := range catalogs {
		for _, candidate := range blobs {
			if candidate.object == catalog.objectIndex {
				continue
			}
			data, ok := detectCallbackGridData(candidate.plain, catalog, candidate.object)
			if !ok {
				continue
			}
			grids = append(grids, decodedCallbackGrid{summary: callbackGridSummary{
				Index: len(grids), CatalogQueueObject: catalog.objectIndex,
				DataQueueObject: data.objectIndex, CatalogRecordBytes: catalog.recordBytes,
				CellSlotBytes: data.slotBytes, CompleteRows: data.complete,
				PartialTrailingCells: data.partial, TotalRows: len(data.rows),
				Columns:        catalog.columns,
				Interpretation: "Read-only grid data in a pending Control Framework callback; frontend rendering and cell actions are unverified",
			}, rows: data.rows})
		}
	}
	if len(grids) == 0 {
		return nil, errors.New("no validated catalog and cell packet pair in pending RFC_QUEUE; use diag_list_callback_queue_objects or diag_read_callback_stream")
	}
	if len(grids) > 1 {
		return nil, fmt.Errorf("%d possible catalog/data pairings are ambiguous; use the queue object and stream tools", len(grids))
	}
	return grids, nil
}

func listCallbackGridsFromRequest(request controlRequest) (callbackGridList, error) {
	grids, err := decodeCallbackGrids(request)
	if err != nil {
		return callbackGridList{}, err
	}
	list := callbackGridList{Grids: make([]callbackGridSummary, 0, len(grids)),
		Description: "Decoded pending RFC_QUEUE grid data; not a rendered or actionable frontend control"}
	for _, grid := range grids {
		list.Grids = append(list.Grids, grid.summary)
	}
	return list, nil
}

func readCallbackGridRowsFromRequest(request controlRequest, gridIndex, start, limit int) (callbackGridRowsPage, error) {
	if start < 0 || limit < 1 || limit > maxCallbackGridPageRows {
		return callbackGridRowsPage{}, fmt.Errorf("start must be nonnegative and limit must be 1 through %d", maxCallbackGridPageRows)
	}
	grids, err := decodeCallbackGrids(request)
	if err != nil {
		return callbackGridRowsPage{}, err
	}
	if gridIndex < 0 || gridIndex >= len(grids) {
		return callbackGridRowsPage{}, errors.New("grid index is outside the pending callback")
	}
	rows := grids[gridIndex].rows
	if start > len(rows) {
		return callbackGridRowsPage{}, fmt.Errorf("start %d exceeds %d rows", start, len(rows))
	}
	end := start + limit
	if end > len(rows) {
		end = len(rows)
	}
	return callbackGridRowsPage{Grid: gridIndex, Start: start, Total: len(rows),
		Rows: rows[start:end], HasMore: end < len(rows),
		Description: "Read-only pending grid cells; partial rows and unsupported text are marked explicitly"}, nil
}

func (s *liveSession) listCallbackGrids(args callbackGridListArgs) (callbackGridList, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conn == nil {
		return callbackGridList{}, errors.New("no DIAG session is open")
	}
	request, err := pendingControlRequestFromState(s.state, args.ExpectedRevision)
	if err != nil {
		return callbackGridList{}, err
	}
	return listCallbackGridsFromRequest(request)
}

func (s *liveSession) readCallbackGridRows(args callbackGridRowsArgs) (callbackGridRowsPage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conn == nil {
		return callbackGridRowsPage{}, errors.New("no DIAG session is open")
	}
	request, err := pendingControlRequestFromState(s.state, args.ExpectedRevision)
	if err != nil {
		return callbackGridRowsPage{}, err
	}
	return readCallbackGridRowsFromRequest(request, args.Grid, args.Start, args.Limit)
}
