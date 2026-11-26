package main

import (
	"context"
	"errors"
	"net"
	"time"

	"github.com/oisee/open-diag-go/pkg/diag"
)

type frontendGridState struct {
	grid             decodedCallbackGrid
	profile          observedGridDataProfile
	renderedRevision string
}

// answerObservedGridDataResearch tests one native-derived GUI 7.40 ALV reply
// profile against the live pending A4H call. It is deliberately separate
// from the generic control action API until SAP accepts the result and the
// following screen behavior is understood.
func (s *liveSession) answerObservedGridDataResearch(ctx context.Context) (screen, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.answerObservedGridDataLocked(ctx)
}

func (s *liveSession) answerObservedGridDataLocked(ctx context.Context) (screen, error) {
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
	if len(request.verbs) != 205 || len(request.resultDescriptor) == 0 {
		return screen{}, errors.New("grid data research reply requires the observed 205-verb A4H callback")
	}
	grids, err := decodeCallbackGrids(request)
	if err != nil || len(grids) != 1 {
		return screen{}, errors.New("grid data research reply needs one validated pending grid")
	}
	paramsPlain, valuesPlain, nextHandles, slots, err := buildCallbackLogicalResults(request, s.controlHandles)
	if err != nil {
		return screen{}, err
	}
	if slots != 22 {
		return screen{}, errors.New("grid data research reply has an unexpected result slot count")
	}
	profile, err := gridDataProfileFromQueue(grids[0])
	if err != nil {
		return screen{}, err
	}
	xml, err := buildObservedGridDataXML(grids[0], profile)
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
	payload, err := buildControlReplyFrameWithExportXML(counter, local.IP.String(),
		xml, params, values, request.tables)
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
	s.gridState = &frontendGridState{grid: grids[0], profile: profile}
	s.controlReplayCount++
	return answer, nil
}
