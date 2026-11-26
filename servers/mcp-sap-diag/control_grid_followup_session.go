package main

import (
	"context"
	"errors"
	"net"
	"time"

	"github.com/oisee/open-diag-go/pkg/diag"
)

// answerObservedGridFollowupResearch answers the A4H 17-verb callback seen
// after DP_GET_CLIENT_TABLE. It uses the retained frontend row selection and
// queue-relative table handles from the preceding grid transfer.
func (s *liveSession) answerObservedGridFollowupResearch(ctx context.Context) (screen, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.answerObservedGridFollowupLocked(ctx)
}

func (s *liveSession) answerObservedGridFollowupLocked(ctx context.Context) (screen, error) {
	if s.conn == nil || !s.state.screen.ControlPending || s.gridState == nil ||
		len(s.gridState.grid.rows) == 0 {
		return screen{}, errors.New("no retained grid follow-up callback is pending")
	}
	item, ok := s.state.latest(diag.ItemAPPL, 0x08, 0x00)
	if !ok {
		return screen{}, errors.New("pending frame has no RFC_TR.00 request")
	}
	request, err := decodeControlRequest(item.Value)
	if err != nil {
		return screen{}, err
	}
	if len(request.verbs) != 17 || len(request.resultDescriptor) != 1628 ||
		len(request.valuePool) != 14154 ||
		request.verbs[15].Name != "CurrentCellRowIDNumeric" ||
		request.verbs[16].Name != "CurrentCellRowIDSubNumeric" {
		return screen{}, errors.New("grid follow-up differs from the observed 17-verb A4H call")
	}
	resultTypes, err := inferControlResultTypes(request.resultDescriptor, request.verbs)
	if err != nil {
		return screen{}, err
	}
	currentCellResults, err := buildCurrentCellRowResults(request, resultTypes,
		s.gridState.grid.rows[0].RowNumber)
	if err != nil || len(currentCellResults) != 2 {
		return screen{}, errors.New("grid follow-up has no modeled current-cell results")
	}
	paramsPlain, valuesPlain, nextHandles, slots, err := buildCallbackLogicalResults(request,
		s.controlHandles, currentCellResults)
	if err != nil {
		return screen{}, err
	}
	if slots != 4 {
		return screen{}, errors.New("grid follow-up has an unexpected distinct result slot count")
	}
	exportXML, err := buildObservedGridFollowupXML(s.gridState.profile)
	if err != nil {
		return screen{}, err
	}
	params, err := compressControlLZH(paramsPlain)
	if err != nil {
		return screen{}, err
	}
	values, err := compressControlLZH(valuesPlain)
	if err != nil {
		return screen{}, err
	}
	params = append(params, 0, 0)
	values = append(values, 0, 0)
	counter, ok := s.state.latest(diag.ItemAPPL, 0x04, 0x26)
	if !ok {
		return screen{}, errors.New("grid follow-up has no ST_USER counter")
	}
	local, ok := s.conn.LocalAddr().(*net.TCPAddr)
	if !ok {
		return screen{}, errors.New("DIAG connection has no TCP frontend address")
	}
	payload, err := buildControlReplyFrameWithExportXML(counter, local.IP.String(),
		exportXML, params, values, request.tables)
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
	s.controlHandles = nextHandles
	s.controlReplayCount++
	return answer, nil
}
