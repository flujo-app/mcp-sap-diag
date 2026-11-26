package main

import (
	"errors"
	"fmt"
	"html"
	"strings"
)

// observedGridDataProfile is the local GUI 7.40 frontend layout selected for
// a research reply. The shell and table handles and C2 values are observed
// in the native A4H direct-execution trace. Their wider-release semantics
// are not established; this profile must be tested against live SAP.
type observedGridDataProfile struct {
	ShellID               int
	TableHandles          []int
	ColumnC2              []int
	ClientTableFooterCode uint16
}

var directA4HGridDataProfile = observedGridDataProfile{
	ShellID: 119, TableHandles: []int{3, 4, 6}, ColumnC2: []int{9, 9, 8, 7, 38},
	ClientTableFooterCode: 0x4f40,
}

// The native catalog is queue object 2 and uses data-change table handle 3.
// The headless catalog is object 1. This translation is a research inference
// from the two live layouts; A4H accepted the resulting 205-verb reply and
// sent the same next callback seen after the native direct-route reply.
func gridDataProfileFromQueue(grid decodedCallbackGrid) (observedGridDataProfile, error) {
	profile := directA4HGridDataProfile
	shift := grid.summary.CatalogQueueObject - 2
	profile.TableHandles = make([]int, len(directA4HGridDataProfile.TableHandles))
	for index, handle := range directA4HGridDataProfile.TableHandles {
		profile.TableHandles[index] = handle + shift
		if profile.TableHandles[index] <= 0 {
			return observedGridDataProfile{}, errors.New("queue-derived table handle is invalid")
		}
	}
	return profile, nil
}

// buildObservedGridDataXML describes the first visible cell and column
// entries using a decoded pending grid. Only the frontend layout choices are
// profile values; cell text, column identity, and row number come from wire
// data. This is an experimental XML reply, not a general grid renderer.
func buildObservedGridDataXML(grid decodedCallbackGrid, profile observedGridDataProfile) ([]byte, error) {
	if len(grid.rows) == 0 || len(grid.summary.Columns) == 0 ||
		len(grid.summary.Columns) != len(profile.ColumnC2) || len(profile.TableHandles) != 3 ||
		profile.ShellID <= 0 {
		return nil, errors.New("observed grid XML needs a nonempty grid and matching frontend layout")
	}
	first := grid.rows[0]
	if first.RowNumber < 1 || len(first.Cells) != len(grid.summary.Columns) ||
		first.Cells[0].Missing || !first.Cells[0].TextSupported || first.Cells[0].Text == "" {
		return nil, errors.New("observed grid XML has no supported first visible cell")
	}
	for _, width := range profile.ColumnC2 {
		if width <= 0 || width > 9999 {
			return nil, errors.New("observed grid XML has an invalid column profile value")
		}
	}
	for _, handle := range profile.TableHandles {
		if handle <= 0 {
			return nil, errors.New("observed grid XML has an invalid table handle")
		}
	}
	rowID := strings.Repeat(" ", 23) + fmt.Sprintf("%010d", first.RowNumber)
	columnID := grid.summary.Columns[0].Name
	var xml strings.Builder
	xml.WriteString(`<?xml version="1.0" encoding="sap*"?><DATAMANAGER><TABLES>`)
	for index, handle := range profile.TableHandles {
		fmt.Fprintf(&xml, `<DATACHANGES HANDLE="%d"><IT IDX="0" OP="C"/>`, handle)
		if index == 0 {
			for column, width := range profile.ColumnC2 {
				fmt.Fprintf(&xml, `<IT IDX="%d" C1="%d" C2="%d" OP="I"/>`, column+1, column+1, width)
			}
		}
		xml.WriteString(`</DATACHANGES>`)
	}
	fmt.Fprintf(&xml, `</TABLES><CONTROLS><CONTROL SHELLID="%d">`, profile.ShellID)
	property := func(name, value string) {
		fmt.Fprintf(&xml, `<PROPERTY VALUE="%s" NAME="%s"/>`, html.EscapeString(value), html.EscapeString(name))
	}
	property("CurrentCellCol", "1")
	property("CurrentCellRow", fmt.Sprint(first.RowNumber))
	property("FirstVisibleColID", columnID)
	property("CurrentCellText", first.Cells[0].Text)
	property("FirstVisibleRowID", rowID)
	property("CurrentCellColID", columnID)
	property("CurrentCellRowID", rowID)
	property("CurrentCellRowIDNumeric", fmt.Sprint(first.RowNumber))
	xml.WriteString(`<GENERIC FVCID="1" FVRID="1" FVRIDS="0"/></CONTROL></CONTROLS></DATAMANAGER>`)
	return []byte(xml.String()), nil
}
