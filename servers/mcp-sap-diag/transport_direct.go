package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/oisee/open-diag-go/pkg/diag"
)

type transportRequest struct {
	ID          string `json:"id"`
	Owner       string `json:"owner"`
	Description string `json:"description"`
}

type transportListResult struct {
	SelectionUser  string             `json:"selection_user"`
	Requests       []transportRequest `json:"requests"`
	ObservedCount  int                `json:"observed_count"`
	IncompleteRows int                `json:"incomplete_rows"`
	Partial        bool               `json:"partial"`
	Scope          string             `json:"scope"`
}

var transportIDPattern = regexp.MustCompile(`^[A-Z0-9]{3}K[0-9]{6}$`)
var transportOwnerPattern = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,11}$`)

// parseObservedTransportChunks reads only complete ID/owner/description runs.
// The framed text stream can cross RFC_TR item boundaries. Its row semantics
// remain a best-effort, SE09-specific interpretation.
func parseObservedTransportChunks(chunks [][]byte, user string) (transportListResult, error) {
	result := transportListResult{SelectionUser: user, Requests: []transportRequest{},
		Scope: "SE09 Display Selection, observed DIAG list chunks"}
	stringsOnWire, err := scanRFCTRChunks(chunks)
	if err != nil {
		return result, err
	}
	seen := map[string]bool{}
	for i, value := range stringsOnWire {
		if !transportIDPattern.MatchString(value) || seen[value] {
			continue
		}
		seen[value] = true
		if i+2 >= len(stringsOnWire) {
			result.IncompleteRows++
			continue
		}
		owner, description := stringsOnWire[i+1], stringsOnWire[i+2]
		if !transportOwnerPattern.MatchString(owner) || description == "" ||
			len(description) > 120 || strings.ContainsRune(description, 0) ||
			transportIDPattern.MatchString(description) || description == "4" || description == "5" {
			result.IncompleteRows++
			continue
		}
		result.Requests = append(result.Requests, transportRequest{
			ID: value, Owner: owner, Description: description})
	}
	result.ObservedCount = len(result.Requests)
	result.Partial = result.IncompleteRows != 0
	return result, nil
}

// compactObjectReply emits the inline-PARAMS object reply accepted by SE09
// Display Selection and classic-list Back. SE38 Create uses a separate
// full-table reply despite the same logical request shape.
func (s *liveSession) compactObjectReply() ([]byte, error) {
	if s.conn == nil || !s.state.screen.ControlPending || s.controlHandles == nil {
		return nil, errors.New("compact object reply requires a pending frontend call and established handles")
	}
	requestItem, ok := s.state.latest(diag.ItemAPPL, 0x08, 0x00)
	if !ok {
		return nil, errors.New("pending compact object frame has no RFC_TR.00 request")
	}
	request, err := decodeControlRequest(requestItem.Value)
	if err != nil {
		return nil, err
	}
	paramsPlain, valuesPlain, err := buildCreateA4HResults(request, s.controlHandles)
	if err != nil {
		return nil, err
	}
	inline, err := buildCompactObjectInlineParams(paramsPlain)
	if err != nil {
		return nil, err
	}
	values, err := compressControlLZH(valuesPlain)
	if err != nil {
		return nil, err
	}
	values, err = finalizeSaveLZH(values, valuesPlain)
	if err != nil {
		return nil, err
	}
	if len(values) < 10 || values[len(values)-1] != 0 {
		return nil, errors.New("compact stream lacks its final courtesy byte")
	}
	// The Go compressor's closing byte is counted in VARS on this path.
	// Removing it makes A4H raise CALL_FUNCTION_LZ_EXPAND_ERROR.
	counter, ok := s.state.latest(diag.ItemAPPL, 0x04, 0x26)
	if !ok {
		return nil, errors.New("pending compact object request has no ST_USER counter")
	}
	local, ok := s.conn.LocalAddr().(*net.TCPAddr)
	if !ok {
		return nil, errors.New("DIAG connection has no frontend address")
	}
	return buildSecondA4HReplyFrame(counter, local.IP.String(), inline, values, request.tables)
}

// answerCompactObjectResearch advances one observed three-parameter OLE
// callback in a retained research session. The subsequent dynpro still needs
// explicit inspection before any further action.
func (s *liveSession) answerCompactObjectResearch(ctx context.Context) (screen, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.answerCompactObjectLocked(ctx)
}

func (s *liveSession) answerCompactObjectLocked(ctx context.Context) (screen, error) {
	payload, err := s.compactObjectReply()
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
		return screen{}, err
	}
	s.controlReplayCount++
	s.state.screen.ControlPending = false
	s.state.screen.ControlBytes = 0
	s.state.bulkItems = nil
	s.state.bulkBytes = 0
	s.state.bulkComplete = false
	s.bulkOnly = false
	return s.readResponse(false)
}

// collectTransportList consumes the bulk and context legs after SE09's
// frontend call. This flow ends with an empty DIAG frame, not a new dynpro.
func (s *liveSession) collectTransportList(ctx context.Context, user string) (transportListResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	payload, err := s.compactObjectReply()
	if err != nil {
		return transportListResult{}, err
	}
	deadline := time.Now().Add(30 * time.Second)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	if err := s.conn.SetDeadline(deadline); err != nil {
		return transportListResult{}, err
	}
	defer s.conn.SetDeadline(time.Time{})
	if err := writeNI(s.conn, payload); err != nil {
		return transportListResult{}, err
	}
	s.controlReplayCount++
	s.state.screen.ControlPending = false
	s.state.bulkItems = nil
	s.state.bulkBytes = 0
	s.state.bulkComplete = false
	var chunks [][]byte
	bytesCollected := 0
	for frame := 0; frame < 256; frame++ {
		packet, err := readNI(s.conn)
		if err != nil {
			if len(chunks) > 0 {
				s.state.bulkItems = chunks
				s.state.bulkBytes = bytesCollected
				result, parseErr := parseObservedTransportChunks(chunks, user)
				if parseErr != nil {
					return result, parseErr
				}
				result.Partial = true
				return result, fmt.Errorf("transport list transfer stopped after partial data: %w", err)
			}
			return transportListResult{}, fmt.Errorf("reading SE09 list response: %w", err)
		}
		if control, ok := diag.NIControl(packet); ok {
			if control == "NI_PING" {
				if err := writeNI(s.conn, []byte("NI_PONG\x00")); err != nil {
					return transportListResult{}, err
				}
			}
			continue
		}
		message, err := diag.ParseMessage(packet, false)
		if err != nil {
			return transportListResult{}, err
		}
		items := diag.ParseItems(message.Body)
		for _, item := range items {
			if item.Type == diag.ItemAPPL && item.ID == 0x0c && item.SID == 0x0b &&
				strings.Contains(string(item.Value), "CALL_FUNCTION_LZ_EXPAND_ERROR") {
				return transportListResult{}, errors.New("A4H rejected the generated compressed frontend reply (CALL_FUNCTION_LZ_EXPAND_ERROR)")
			}
		}
		if len(chunks) > 0 && (len(items) == 0 || (len(items) == 1 && items[0].Type == diag.ItemEOM)) {
			s.state.bulkItems = chunks
			s.state.bulkBytes = bytesCollected
			s.state.bulkComplete = true
			s.bulkOnly = true
			return parseObservedTransportChunks(chunks, user)
		}
		if next, drawn, err := decodeScreen(items); err != nil {
			return transportListResult{}, err
		} else if drawn {
			return transportListResult{}, fmt.Errorf("SE09 list exchange returned a dynpro screen %q instead of list completion", next.Title)
		}
		bulk := false
		for _, item := range items {
			if item.ID == 0x08 && (item.SID == 0x04 || item.SID == 0x06) {
				bytesCollected += len(item.Value)
				if bytesCollected > maxFrame {
					return transportListResult{}, errors.New("SE09 list transfer exceeds 16 MiB")
				}
				chunks = append(chunks, append([]byte(nil), item.Value...))
				if item.SID == 0x04 {
					bulk = true
				}
			}
		}
		if bulk {
			poll, err := buildBulkPoll(items, message.Header.ModeStat)
			if err != nil {
				return transportListResult{}, err
			}
			if err := writeNI(s.conn, poll); err != nil {
				return transportListResult{}, err
			}
		}
	}
	return transportListResult{}, errors.New("SE09 list response exceeded 256 DIAG frames")
}

func (s *liveSession) openTransportOrganizer(ctx context.Context, address string) (screen, error) {
	user, password := os.Getenv("SAP_DIAG_USER"), os.Getenv("SAP_DIAG_PASSWORD")
	if user == "" || password == "" {
		return screen{}, errors.New("set SAP_DIAG_USER and SAP_DIAG_PASSWORD in the MCP server environment")
	}
	if _, err := s.open(ctx, address); err != nil {
		return screen{}, err
	}
	fields := map[string]string{"RSYST-BNAME": user, "RSYST-BCODE": password}
	if client := os.Getenv("SAP_DIAG_CLIENT"); client != "" {
		fields["RSYST-MANDT"] = client
	}
	if language := os.Getenv("SAP_DIAG_LANGUAGE"); language != "" {
		fields["RSYST-LANGU"] = language
	}
	if _, err := s.submit(ctx, fields, true); err != nil {
		return screen{}, fmt.Errorf("DIAG logon: %w", err)
	}
	if _, err := s.rebuildFirstControlResearch(ctx); err != nil {
		return screen{}, fmt.Errorf("logon frontend reply: %w", err)
	}
	if _, err := s.submitWithOK(ctx, nil, false, "/nSE09"); err != nil {
		return screen{}, fmt.Errorf("opening SE09: %w", err)
	}
	initial, err := s.answerSecondControlResearch(ctx)
	if err != nil {
		return screen{}, fmt.Errorf("SE09 frontend reply: %w", err)
	}
	if !screenHasField(initial, "TRDYSE01CM-USERNAME") {
		return screen{}, errors.New("SE09 did not open the expected transport selection screen")
	}
	return initial, nil
}

// listTransportRequestsResearch is a conservative, read-only first transport
// operation. It reports only complete rows found in the observed A4H chunks.
func (s *liveSession) listTransportRequestsResearch(ctx context.Context, address string) (transportListResult, error) {
	if _, err := s.openTransportOrganizer(ctx, address); err != nil {
		s.close()
		return transportListResult{}, err
	}
	defer s.close()
	if _, err := s.selectMenuItemResearch(ctx, menuItemArgs{Menu: "Request/Task", Item: "Display Selection"}); err != nil {
		return transportListResult{}, fmt.Errorf("SE09 Display Selection: %w", err)
	}
	return s.collectTransportList(ctx, os.Getenv("SAP_DIAG_USER"))
}
