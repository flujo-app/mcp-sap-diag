package main

import (
	"context"
	"errors"
	"net"
	"strings"
	"time"

	"github.com/oisee/open-diag-go/pkg/diag"
)

// answerObservedClientTableResearch returns the field catalog and FORMAT
// data requested by SAPLCNDP/DP_GET_CLIENT_TABLE. It uses the retained grid
// decoded from the previous callback and the current request's format bytes.
func (s *liveSession) answerObservedClientTableResearch(ctx context.Context) (screen, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.answerObservedClientTableLocked(ctx)
}

func (s *liveSession) answerObservedClientTableLocked(ctx context.Context) (screen, error) {
	if s.conn == nil || !s.state.screen.ControlPending || s.gridState == nil {
		return screen{}, errors.New("no retained grid client-table callback is pending")
	}
	item, ok := s.state.latest(diag.ItemAPPL, 0x08, 0x00)
	if !ok || !strings.Contains(string(item.Value), "DP_GET_CLIENT_TABLE") {
		return screen{}, errors.New("pending callback is not DP_GET_CLIENT_TABLE")
	}
	request, err := decodeControlRequest(item.Value)
	if err != nil || len(request.plainStreams) != 1 || len(request.plainStreams[0]) != 320 ||
		len(request.verbs) != 0 || len(request.resultDescriptor) != 0 || len(request.valuePool) != 0 {
		return screen{}, errors.New("client-table request differs from the observed A4H format layout")
	}
	local, ok := s.conn.LocalAddr().(*net.TCPAddr)
	if !ok {
		return screen{}, errors.New("DIAG connection has no TCP frontend address")
	}
	value, err := buildClientTableReply(local.IP.String(), request.plainStreams[0],
		s.gridState.grid, s.gridState.profile)
	if err != nil {
		return screen{}, err
	}
	counter, ok := s.state.latest(diag.ItemAPPL, 0x04, 0x26)
	if !ok || len(counter.Value) != 4 {
		return screen{}, errors.New("client-table request has no ST_USER counter")
	}
	payload, err := diag.EncodeMessage(diag.Header{ModeStat: 0}, []diag.Item{
		counter,
		{Type: diag.ItemAPPL, ID: 0x08, SID: 0x01, Value: value},
		{Type: diag.ItemEOM},
		{Type: diag.ItemEOM},
	}, false)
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
	if err := writeNI(s.conn, payload); err != nil {
		s.conn.Close()
		s.conn = nil
		return screen{}, err
	}
	s.state.screen.ControlPending = false
	s.state.screen.ControlBytes = 0
	s.state.screen.Diagnostic = ""
	answer, err := s.readResponse(false)
	if err != nil {
		s.conn.Close()
		s.conn = nil
		return screen{}, err
	}
	s.controlReplayCount++
	return answer, nil
}
