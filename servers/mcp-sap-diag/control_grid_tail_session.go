package main

import (
	"context"
	"errors"
	"net"
	"time"

	"github.com/oisee/open-diag-go/pkg/diag"
)

// answerObservedGridTailResearch handles the two native-validated A4H grid
// callbacks after the current-cell follow-up: registry reads and property
// assignments. It is still a research profile, not a general registry client.
func (s *liveSession) answerObservedGridTailResearch(ctx context.Context) (screen, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.answerObservedGridTailLocked(ctx)
}

func (s *liveSession) answerObservedGridTailLocked(ctx context.Context) (screen, error) {
	if s.conn == nil || !s.state.screen.ControlPending || s.gridState == nil {
		return screen{}, errors.New("no retained grid tail callback is pending")
	}
	item, ok := s.state.latest(diag.ItemAPPL, 0x08, 0x00)
	if !ok {
		return screen{}, errors.New("pending frame has no RFC_TR.00 request")
	}
	request, err := decodeControlRequest(item.Value)
	if err != nil {
		return screen{}, err
	}
	if len(request.verbs) != 5 {
		return screen{}, errors.New("grid tail differs from the observed five-verb A4H call")
	}
	var extra map[int][]byte
	var wantSlots int
	switch {
	case len(request.resultDescriptor) == 836 && len(request.valuePool) == 8088 &&
		request.verbs[0].Name == "SetCurrentCellIDNumeric":
		types, err := inferControlResultTypes(request.resultDescriptor, request.verbs)
		if err != nil {
			return screen{}, err
		}
		extra, err = observedA4HRegistryResults(request, types)
		if err != nil {
			return screen{}, err
		}
		wantSlots = 4
	case len(request.resultDescriptor) == 660 && len(request.valuePool) == 6740:
		for _, verb := range request.verbs {
			if verb.Name != "SetProperty" {
				return screen{}, errors.New("grid tail property callback has an unexpected verb")
			}
		}
		wantSlots = 0
	default:
		return screen{}, errors.New("grid tail differs from both observed A4H layouts")
	}
	paramsPlain, valuesPlain, nextHandles, slots, err := buildCallbackLogicalResults(request,
		s.controlHandles, extra)
	if err != nil {
		return screen{}, err
	}
	if slots != wantSlots {
		return screen{}, errors.New("grid tail has an unexpected result slot count")
	}
	exportXML, err := buildObservedGridNoChangeXML(s.gridState.profile)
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
		return screen{}, errors.New("grid tail has no ST_USER counter")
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
	if !s.state.screen.ControlPending && s.gridState != nil {
		s.gridState.renderedRevision = revisionForItems(s.state.screenItems,
			s.state.bulkItems, s.state.recentItems, false)
	}
	s.controlReplayCount++
	return answer, nil
}
