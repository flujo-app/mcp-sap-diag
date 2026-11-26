package main

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/oisee/open-diag-go/pkg/diag"
)

// buildClassicListFunctionPAI follows the native A4H classic-list Back event.
// The native GUI used SES function-selection mode 50 03, a blank dynpro
// descriptor, and list cursor state rather than UI_EVENT_SOURCE. Headless
// viewport XML and geometry are omitted because they are frontend state and
// have not been modeled. Back is the only status function currently exposed
// on a classic list; Choose is offered as a click on eligible text runs.
func (s dialogState) buildClassicListFunctionPAI(function int) ([]byte, error) {
	if function != 3 {
		return nil, fmt.Errorf("classic-list function %d lacks a validated DIAG event shape", function)
	}
	return s.buildClassicListPAI(3, nil)
}

// A native double-click on an interactive classic list used function 2
// (Choose) and VARINFO.0d with its selected row and column. The caller must
// first verify that the current GUI status advertises Choose.
func (s dialogState) buildClassicListSelectionPAI(row, column int) ([]byte, error) {
	if row < 0 || row > 0xffff || column < 0 || column > 0xffff {
		return nil, errors.New("classic-list selection position is outside the DIAG cursor range")
	}
	cursor := []byte{1, 0, 0, 0, 0}
	binary.BigEndian.PutUint16(cursor[1:], uint16(row))
	binary.BigEndian.PutUint16(cursor[3:], uint16(column))
	return s.buildClassicListPAI(2, cursor)
}

func (s dialogState) buildClassicListPAI(function int, selectedCursor []byte) ([]byte, error) {
	active := activeScreenItems(s.screenItems)
	if len(classicListSegments(active)) == 0 {
		return nil, errors.New("active screen is not a classic ABAP list")
	}
	counter, ok := s.latest(diag.ItemAPPL, 0x04, 0x26)
	if !ok || len(counter.Value) != 4 {
		return nil, errors.New("classic list lacks a four-byte ST_USER counter")
	}
	issued, ok := findItem(active, diag.ItemSES, 0, 0)
	if !ok || len(issued.Value) != 16 {
		return nil, errors.New("classic list lacks a 16-byte session token")
	}
	system, ok := s.latest(diag.ItemAPPL, 0x06, 0x23)
	if !ok {
		return nil, errors.New("classic list lacks the system descriptor")
	}
	session := append([]byte(nil), issued.Value...)
	session[0], session[1] = 0x50, byte(function)
	for index := 2; index < 14; index++ {
		session[index] = 0
	}
	guiFlag := byte(0x3f) // native A4H list Back
	if function == 2 {
		guiFlag = 0x3e // native A4H list Choose
	}
	items := []diag.Item{
		counter,
		{Type: diag.ItemSES, Value: session},
		system,
		{Type: diag.ItemAPPL, ID: 0x04, SID: 0x09, Value: []byte("740")},
		{Type: diag.ItemAPPL, ID: 0x04, SID: 0x1d, Value: []byte("0")},
		{Type: diag.ItemAPPL, ID: 0x04, SID: 0x0f, Value: []byte{0, 0, 0, guiFlag}},
		{Type: diag.ItemAPPL, ID: 0x04, SID: 0x19, Value: make([]byte, 2)},
		{Type: diag.ItemAPPL, ID: 0x05, SID: 0x01, Value: make([]byte, 22)},
	}
	if selectedCursor != nil {
		items = append(items, diag.Item{Type: diag.ItemAPPL, ID: 0x0c, SID: 0x0d, Value: selectedCursor})
	} else if cursor, ok := findItem(active, diag.ItemAPPL, 0x0c, 0x0d); ok && len(cursor.Value) == 5 {
		items = append(items, cursor)
	}
	items = append(items, diag.Item{Type: diag.ItemEOM})
	return diag.EncodeMessage(diag.Header{ModeStat: s.stat}, items, false)
}

func (s *liveSession) selectClassicListRunWithExpected(ctx context.Context, control uiControl, expected string) (screen, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conn == nil || s.state.screen.ControlPending {
		return screen{}, errors.New("classic-list selection requires an open, non-pending DIAG screen")
	}
	if err := checkExpectedRevision(s.state, expected); err != nil {
		return screen{}, err
	}
	if !strings.EqualFold(strings.TrimSpace(diag.FunctionLabels(activeScreenItems(s.state.screenItems))[2]), "Choose") {
		return screen{}, errors.New("the current classic list does not advertise Choose")
	}
	if !strings.HasPrefix(control.ID, "list:") {
		return screen{}, errors.New("classic-list control ID is invalid")
	}
	index, err := strconv.Atoi(strings.TrimPrefix(control.ID, "list:"))
	segments := classicListSegments(activeScreenItems(s.state.screenItems))
	if err != nil || index < 0 || index >= len(segments) {
		return screen{}, errors.New("classic-list control is no longer available")
	}
	segment := segments[index]
	if segment.Box() || segment.Row != control.Row || segment.Col != control.Column ||
		classicListDisplayText(segment) != control.Text || len(segment.Text) == 0 {
		return screen{}, errors.New("classic-list control changed before selection")
	}
	column := segment.Col + len(segment.Text)/2
	if column > segment.Col+len(segment.Text)-1 {
		column = segment.Col + len(segment.Text) - 1
	}
	pai, err := s.state.buildClassicListSelectionPAI(segment.Row, column)
	if err != nil {
		return screen{}, err
	}
	deadline := time.Now().Add(15 * time.Second)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	if err := s.conn.SetDeadline(deadline); err != nil {
		return screen{}, err
	}
	defer s.conn.SetDeadline(time.Time{})
	s.state.bulkItems = nil
	s.state.bulkBytes = 0
	s.state.bulkComplete = false
	if err := writeNI(s.conn, pai); err != nil {
		_ = s.conn.Close()
		s.conn = nil
		return screen{}, err
	}
	return s.readResponse(false)
}
