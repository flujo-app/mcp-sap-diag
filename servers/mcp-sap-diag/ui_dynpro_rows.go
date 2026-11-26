package main

import (
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
)

const maxDynproRowPage = 20

type uiDynproRowsArgs struct {
	ID               string `json:"id" jsonschema:"Positioned row control ID returned by diag_list_controls"`
	ExpectedRevision string `json:"expected_revision" jsonschema:"Revision returned by diag_list_controls"`
	Start            int    `json:"start" jsonschema:"Zero-based first row"`
	Limit            int    `json:"limit" jsonschema:"Number of rows, 1 through 20"`
}

type uiDynproRow struct {
	Row   int         `json:"row"`
	Cells []uiControl `json:"cells"`
}

type uiDynproRowsPage struct {
	ID         string        `json:"id"`
	Start      int           `json:"start"`
	Total      int           `json:"total"`
	Rows       []uiDynproRow `json:"rows"`
	HasMore    bool          `json:"has_more"`
	Limitation string        `json:"limitation"`
}

// appendPositionedDynproRows groups only confirmed input/output atoms at
// identical columns in at least three consecutive rows of one wire group.
// This is geometry, not evidence of a SAP table control or row action.
func appendPositionedDynproRows(snapshot *uiSnapshot) {
	groups := map[int]map[int][]uiControl{}
	for _, control := range snapshot.Controls {
		if control.Source != "dynpro" || control.ParserStatus != "confirmed" ||
			(control.Kind != "input" && control.Kind != "output") ||
			control.Row < 1 || control.Column < 1 {
			continue
		}
		if groups[control.wireGroup] == nil {
			groups[control.wireGroup] = map[int][]uiControl{}
		}
		groups[control.wireGroup][control.Row] = append(groups[control.wireGroup][control.Row], control)
	}
	groupIDs := make([]int, 0, len(groups))
	for group := range groups {
		groupIDs = append(groupIDs, group)
	}
	sort.Ints(groupIDs)
	for _, group := range groupIDs {
		byRow := groups[group]
		rows := make([]int, 0, len(byRow))
		for row := range byRow {
			rows = append(rows, row)
		}
		sort.Ints(rows)
		start := 0
		for start < len(rows) {
			signature := dynproRowSignature(byRow[rows[start]])
			if signature == "" {
				start++
				continue
			}
			end := start + 1
			for end < len(rows) && rows[end] == rows[end-1]+1 &&
				dynproRowSignature(byRow[rows[end]]) == signature {
				end++
			}
			if end-start >= 3 {
				first := byRow[rows[start]][0]
				snapshot.Controls = append(snapshot.Controls, uiControl{
					ID:     fmt.Sprintf("dynpro_rows:%d:%d", group, rows[start]),
					Source: "dynpro_geometry", Kind: "positioned_rows",
					Name: "Repeated positioned dynpro rows", Layer: first.Layer,
					Row: rows[start], RowCount: end - start,
					ColumnCount:  len(byRow[rows[start]]),
					ParserStatus: "inferred",
					Limitation:   "Rows share observed column positions; headers, table identity, selection and editing events are unknown. Read individual cell wire bytes through their control IDs.",
					Actions:      []string{"read", "read_rows"}, wireGroup: group,
				})
			}
			start = end
		}
	}
}

func dynproRowSignature(cells []uiControl) string {
	if len(cells) < 2 {
		return ""
	}
	columns := make([]int, len(cells))
	for i, cell := range cells {
		columns[i] = cell.Column
	}
	slices.Sort(columns)
	for i := 1; i < len(columns); i++ {
		if columns[i] == columns[i-1] {
			return ""
		}
	}
	parts := make([]string, len(columns))
	for i, column := range columns {
		parts[i] = fmt.Sprint(column)
	}
	return strings.Join(parts, ",")
}

func (s *liveSession) readDynproRows(args uiDynproRowsArgs) (uiDynproRowsPage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conn == nil {
		return uiDynproRowsPage{}, errors.New("no DIAG session is open")
	}
	snapshot, err := s.controlsFromCurrentLocked()
	if err != nil {
		return uiDynproRowsPage{}, err
	}
	control, err := lookupUIControl(snapshot, uiControlIDArgs{ID: args.ID,
		ExpectedRevision: args.ExpectedRevision}, "read_rows")
	if err != nil {
		return uiDynproRowsPage{}, err
	}
	if control.Source != "dynpro_geometry" || control.Kind != "positioned_rows" {
		return uiDynproRowsPage{}, errors.New("control is not a positioned dynpro row group")
	}
	if args.Start < 0 || args.Limit < 1 || args.Limit > maxDynproRowPage || args.Start >= control.RowCount {
		return uiDynproRowsPage{}, errors.New("row range must be within the current group and limit 1 through 20")
	}
	end := min(args.Start+args.Limit, control.RowCount)
	page := uiDynproRowsPage{ID: control.ID, Start: args.Start, Total: control.RowCount,
		Rows: make([]uiDynproRow, 0, end-args.Start), HasMore: end < control.RowCount,
		Limitation: control.Limitation}
	for index := args.Start; index < end; index++ {
		row := control.Row + index
		cells := []uiControl{}
		for _, candidate := range snapshot.Controls {
			if candidate.Source == "dynpro" && candidate.wireGroup == control.wireGroup &&
				candidate.Row == row && candidate.ParserStatus == "confirmed" &&
				(candidate.Kind == "input" || candidate.Kind == "output") {
				cells = append(cells, candidate)
			}
		}
		if len(cells) != control.ColumnCount {
			return uiDynproRowsPage{}, errors.New("positioned row geometry changed within the current revision")
		}
		sort.Slice(cells, func(i, j int) bool { return cells[i].Column < cells[j].Column })
		page.Rows = append(page.Rows, uiDynproRow{Row: row, Cells: cells})
	}
	return page, nil
}
