package main

import "errors"

type uiGridRowsArgs struct {
	ID               string `json:"id" jsonschema:"Grid control ID returned by diag_list_controls"`
	ExpectedRevision string `json:"expected_revision" jsonschema:"Revision returned by diag_list_controls"`
	Start            int    `json:"start" jsonschema:"Zero-based first row"`
	Limit            int    `json:"limit" jsonschema:"Number of rows, 1 through 20"`
}

// controlsFromCurrentLocked adds a grid only after SAP accepts its complete
// callback sequence and the current screen revision still matches that
// rendered grid. A later navigation cannot accidentally expose stale rows.
func (s *liveSession) controlsFromCurrentLocked() (uiSnapshot, error) {
	snapshot, err := controlsFromItems(s.state.screenItems, s.state.screen,
		s.state.bulkItems, s.state.recentItems)
	if err != nil {
		return uiSnapshot{}, err
	}
	if s.bulkOnly {
		snapshot.BulkOnly = true
		snapshot.DialogLayers = 0
		snapshot.ActiveLayer = 0
		snapshot.ClassicList = nil
		bulkRegions := snapshot.WireRegions[:0]
		for _, region := range snapshot.WireRegions {
			if region.Source == "bulk" {
				bulkRegions = append(bulkRegions, region)
			}
		}
		snapshot.WireRegions = bulkRegions
		wireControls := snapshot.Controls[:0]
		for _, control := range snapshot.Controls {
			if control.Source == "wire_text" || control.Source == "wire_record" {
				wireControls = append(wireControls, control)
			}
		}
		snapshot.Controls = wireControls
		snapshot.Coverage = "completed Control Framework bulk transfer; observed wire text and structural groups only"
		snapshot.Limitations = append(snapshot.Limitations,
			"No new dynpro was sent after the bulk transfer; widget identity and activation actions are unknown")
		return snapshot, nil
	}
	s.annotatePendingReplyLocked(&snapshot)
	s.appendRenderedEditorLocked(&snapshot)
	if s.gridState == nil || s.gridState.renderedRevision == "" ||
		snapshot.Revision != s.gridState.renderedRevision || snapshot.ControlPending ||
		snapshot.DialogLayers > 1 || snapshot.ClassicList != nil {
		return snapshot, nil
	}
	summary := s.gridState.grid.summary
	summary.Interpretation = "Retained grid decoded from an A4H Control Framework callback accepted by SAP; cell reads are supported, selection and editing are not yet validated"
	snapshot.Grid = &summary
	snapshot.Controls = append(snapshot.Controls, uiControl{
		ID: "grid:0", Source: "control_framework", Kind: "grid", Name: "ALV Grid",
		State: "read_only", RowCount: summary.TotalRows, ColumnCount: len(summary.Columns),
		Layer: snapshot.ActiveLayer, Actions: []string{"read", "read_rows"},
	})
	withholdUnvalidatedFrameworkStatusActions(&snapshot)
	snapshot.Coverage += "; retained grid cells after accepted A4H callback"
	return snapshot, nil
}

func (s *liveSession) readDisplayedGridRows(args uiGridRowsArgs) (callbackGridRowsPage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conn == nil {
		return callbackGridRowsPage{}, errors.New("no DIAG session is open")
	}
	snapshot, err := s.controlsFromCurrentLocked()
	if err != nil {
		return callbackGridRowsPage{}, err
	}
	if args.ExpectedRevision == "" || args.ExpectedRevision != snapshot.Revision {
		return callbackGridRowsPage{}, errors.New("screen revision changed; call diag_list_controls again")
	}
	if args.ID != "grid:0" || snapshot.Grid == nil {
		return callbackGridRowsPage{}, errors.New("rendered grid is not on the current screen")
	}
	if args.Start < 0 || args.Limit < 1 || args.Limit > maxCallbackGridPageRows ||
		args.Start >= len(s.gridState.grid.rows) {
		return callbackGridRowsPage{}, errors.New("grid row range must be within the displayed grid and limit 1 through 20")
	}
	end := min(args.Start+args.Limit, len(s.gridState.grid.rows))
	return callbackGridRowsPage{
		Grid: 0, Start: args.Start, Total: len(s.gridState.grid.rows),
		Rows: s.gridState.grid.rows[args.Start:end], HasMore: end < len(s.gridState.grid.rows),
		Description: "Rows retained from the accepted A4H Control Framework grid callback; unsupported cells include raw prefixes",
	}, nil
}
