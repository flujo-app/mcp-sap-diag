package main

import (
	"context"
	"errors"
	"net"
	"time"

	"github.com/oisee/open-diag-go/pkg/diag"
)

// answerObservedGridSetupResearch responds only to the captured 50-verb A4H
// grid setup shape. The frontend choices remain an explicit GUI 7.40 profile.
func (s *liveSession) answerObservedGridSetupResearch(ctx context.Context) (screen, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.answerObservedGridSetupLocked(ctx)
}

func (s *liveSession) answerObservedGridSetupLocked(ctx context.Context) (screen, error) {
	if s.conn == nil || !s.state.screen.ControlPending {
		return screen{}, errors.New("no Control Framework request is pending")
	}
	item, ok := s.state.latest(diag.ItemAPPL, 0x08, 0x00)
	if !ok {
		return screen{}, errors.New("pending frame has no RFC_TR.00 request")
	}
	request, err := decodeControlRequest(item.Value)
	if err != nil {
		return screen{}, err
	}
	paramsPlain, valuesPlain, err := buildObservedGridSetupResults(request, s.controlHandles)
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
		return screen{}, errors.New("pending request has no ST_USER counter")
	}
	local, ok := s.conn.LocalAddr().(*net.TCPAddr)
	if !ok {
		return screen{}, errors.New("DIAG connection has no TCP frontend address")
	}
	payload, err := buildControlReplyFrameWithSVarsAndExportXML(counter, local.IP.String(),
		[]byte(thirdA4HMinimalSVars), []byte(observedGridSetupXML),
		params, values, request.tables)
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
	s.controlReplayCount++
	s.state.screen.ControlPending = false
	s.state.screen.ControlBytes = 0
	s.state.screen.Diagnostic = ""
	return s.readResponse(false)
}
