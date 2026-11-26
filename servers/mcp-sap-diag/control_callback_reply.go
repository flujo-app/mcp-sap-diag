package main

import (
	"context"
	"errors"
	"net"
	"time"

	"github.com/oisee/open-diag-go/pkg/diag"
)

// sendModeOneCallbackReplyLocked sends a logical result pool and a declared
// frontend XML snapshot. Callers must hold s.mu and validate the callback's
// operations and XML requirements before using it. A native A4H debugger
// trace and live trial established that mode 1 is required here; outbound
// DIAG compression is optional for this accepted reply shape.
func (s *liveSession) sendModeOneCallbackReplyLocked(ctx context.Context, request controlRequest,
	xml, paramsPlain, valuesPlain []byte, nextHandles *controlHandleState) (screen, error) {
	if s.conn == nil || nextHandles == nil || len(xml) == 0 {
		return screen{}, errors.New("callback reply needs a connection, frontend state, and XML")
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
		return screen{}, errors.New("callback has no ST_USER counter")
	}
	conn := s.conn
	local, ok := conn.LocalAddr().(*net.TCPAddr)
	if !ok {
		return screen{}, errors.New("DIAG connection has no TCP frontend address")
	}
	payload, err := buildControlReplyFrameWithExportXML(counter, local.IP.String(),
		xml, params, values, request.tables)
	if err != nil {
		return screen{}, err
	}
	payload[0] = 1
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
	s.controlHandles = nextHandles
	s.controlReplayCount++
	return answer, nil
}
