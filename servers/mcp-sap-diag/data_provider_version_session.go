package main

import (
	"bytes"
	"context"
	"errors"
	"net"
	"time"

	"github.com/oisee/open-diag-go/pkg/diag"
)

func observedVersionDataProviderFormat(value []byte) ([]byte, error) {
	if !bytes.Contains(value, []byte("DP_GET_CLIENT_TABLE45A")) {
		return nil, errors.New("request is not the observed GUI version DataProvider call")
	}
	request, err := decodeControlRequest(value)
	if err != nil || len(request.verbs) != 0 || len(request.plainStreams) != 0 {
		return nil, errors.New("GUI version DataProvider request has an unexpected Control Framework table")
	}
	inventory := inventoryDataProviderFields(value)
	if len(inventory.Fields) != 7 {
		return nil, errors.New("GUI version DataProvider field count differs from native A4H")
	}
	wantNames := []string{"INSUBTYPE", "INTREP", "INTYPE", "INURL", "DATAASC", "FORMAT", "PROPS"}
	for i, want := range wantNames {
		if inventory.Fields[i].Name != want {
			return nil, errors.New("GUI version DataProvider has an unexpected field")
		}
	}
	data, format, props := inventory.Fields[4], inventory.Fields[5], inventory.Fields[6]
	if data.Kind != "table" || data.RowWidth != 1024 || data.RowCount != 0 ||
		format.Kind != "table" || format.RowWidth != 80 || format.RowCount != 1 ||
		props.Kind != "table" || props.RowWidth != 80 || props.RowCount != 0 {
		return nil, errors.New("GUI version DataProvider table dimensions differ from native A4H")
	}
	rows, err := readSimpleDataProviderRows(value, format)
	if err != nil || len(rows) != 1 || len(rows[0]) != 78 {
		return nil, errors.New("GUI version DataProvider FORMAT row is not the observed 78-byte layout")
	}
	return rows[0], nil
}

// answerObservedVersionDataProviderResearch returns the declared GUI 7.40
// version rows to the DataProvider request after GetGuiVersion. The FORMAT
// row comes from the current request; no captured reply is replayed.
func (s *liveSession) answerObservedVersionDataProviderResearch(ctx context.Context) (screen, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.answerObservedVersionDataProviderLocked(ctx)
}

func (s *liveSession) answerObservedVersionDataProviderLocked(ctx context.Context) (screen, error) {
	if s.conn == nil || !s.state.screen.ControlPending {
		return screen{}, errors.New("no DataProvider request is pending")
	}
	item, ok := s.state.latest(diag.ItemAPPL, 0x08, 0x00)
	if !ok {
		return screen{}, errors.New("pending frame has no RFC_TR.00 request")
	}
	formatRow, err := observedVersionDataProviderFormat(item.Value)
	if err != nil {
		return screen{}, err
	}
	conn := s.conn
	local, ok := conn.LocalAddr().(*net.TCPAddr)
	if !ok {
		return screen{}, errors.New("DIAG connection has no TCP frontend address")
	}
	value, err := buildObservedVersionDataProviderReply(local.IP.String(), formatRow)
	if err != nil {
		return screen{}, err
	}
	counter, ok := s.state.latest(diag.ItemAPPL, 0x04, 0x26)
	if !ok || len(counter.Value) != 4 {
		return screen{}, errors.New("DataProvider request has no ST_USER counter")
	}
	replyItems := []diag.Item{
		counter,
		{Type: diag.ItemAPPL, ID: 0x08, SID: 0x01, Value: value},
		{Type: diag.ItemEOM},
		{Type: diag.ItemEOM},
	}
	// The native GUI compressed this outer frame with LZC. A4H accepts our
	// generated LZH frame and continues to the debugger; an uncompressed
	// frame with the same logical items instead returns to the report list.
	payload, err := encodeDIAGLZH(diag.Header{Mode: 1}, replyItems)
	if err != nil {
		return screen{}, err
	}
	deadline := time.Now().Add(15 * time.Second)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	if err := conn.SetDeadline(deadline); err != nil {
		return screen{}, err
	}
	defer conn.SetDeadline(time.Time{})
	if err := writeNI(conn, payload); err != nil {
		conn.Close()
		s.conn = nil
		return screen{}, err
	}
	s.state.screen.ControlPending = false
	s.state.screen.ControlBytes = 0
	s.state.screen.Diagnostic = ""
	answer, err := s.readResponse(false)
	if err != nil {
		conn.Close()
		s.conn = nil
		return screen{}, err
	}
	s.controlReplayCount++
	return answer, nil
}
