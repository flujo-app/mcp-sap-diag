package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/oisee/open-diag-go/pkg/diag"
	"github.com/oisee/vibing-steampunk/pkg/sapcompress"
)

// The A4H Save OLE callbacks waited on the ordinary nonfinal Go DEFLATE
// stream. Marking its first block final preserves the decoded table and let
// both callbacks advance in the live direct client.
func finalizeSaveLZH(stream, plain []byte) ([]byte, error) {
	if len(stream) < 9 {
		return nil, errors.New("Save LZH stream is too short")
	}
	out := append([]byte(nil), stream...)
	out[8] |= 0x20
	decoded, err := sapcompress.Decompress(out)
	if err != nil || !bytes.Equal(decoded, plain) {
		return nil, errors.New("final-block Save LZH failed local round trip")
	}
	return out, nil
}

// sendWriteControlReply is called with the session lock held. Each reply
// advances exactly one pending editor Save control request.
func (s *liveSession) sendWriteControlReply(ctx context.Context, payload []byte) (screen, error) {
	deadline := time.Now().Add(30 * time.Second)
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

// Native GUI 7.40 uses 0x9c in the SAPLOLEA Save reply table header. The
// ordinary editor-setup replies use 0x82. The server left the Save transfer
// pending when the setup flag was reused here.
func markSaveReplyTables(payload []byte, want int) ([]byte, error) {
	msg, err := diag.ParseMessage(payload, false)
	if err != nil {
		return nil, err
	}
	items := diag.ParseItems(msg.Body)
	changed := 0
	for i := range items {
		if items[i].ID != 0x08 || items[i].SID != 0x01 {
			continue
		}
		value := append([]byte(nil), items[i].Value...)
		for _, name := range []string{"PARAMS", "VARS"} {
			for offset := 0; offset < len(value); {
				found := bytes.Index(value[offset:], []byte(name))
				if found < 0 {
					break
				}
				at := offset + found + len(name) + 20
				if at+4 <= len(value) && bytes.Equal(value[at:at+4], []byte{0x7b, 0x02, 0x82, 0xea}) {
					value[at+2] = 0x9c
					changed++
					break
				}
				offset += found + len(name)
			}
		}
		items[i].Value = value
	}
	if changed != want {
		return nil, fmt.Errorf("Save reply has %d table flags, expected %d", changed, want)
	}
	return diag.EncodeMessage(msg.Header, items, false)
}

func (s *liveSession) pendingSaveControl() (controlRequest, diag.Item, string, error) {
	if s.conn == nil || !s.state.screen.ControlPending {
		return controlRequest{}, diag.Item{}, "", errors.New("no editor Save control request is pending")
	}
	item, ok := s.state.latest(diag.ItemAPPL, 0x08, 0x00)
	if !ok {
		return controlRequest{}, diag.Item{}, "", errors.New("pending frame has no RFC_TR.00 request")
	}
	request, err := decodeControlRequest(item.Value)
	if err != nil {
		return controlRequest{}, diag.Item{}, "", err
	}
	counter, ok := s.state.latest(diag.ItemAPPL, 0x04, 0x26)
	if !ok || len(counter.Value) != 4 {
		return controlRequest{}, diag.Item{}, "", errors.New("pending Save request has no four-byte ST_USER counter")
	}
	local, ok := s.conn.LocalAddr().(*net.TCPAddr)
	if !ok {
		return controlRequest{}, diag.Item{}, "", errors.New("DIAG connection has no frontend address")
	}
	return request, counter, local.IP.String(), nil
}

// answerSaveObjectControl replies to the first Save OLE call. Native GUI
// returned one newly allocated OLE handle in slot four.
func (s *liveSession) answerSaveObjectControl(ctx context.Context) (screen, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.controlReplayCount != 6 || s.controlHandles == nil {
		return screen{}, errors.New("Save object reply requires the completed SE38 editor setup")
	}
	request, counter, address, err := s.pendingSaveControl()
	if err != nil {
		return screen{}, err
	}
	if len(request.resultDescriptor) != 4*controlDescriptorRecordBytes ||
		len(request.valuePool) != 5*controlValueRecordBytes || len(request.verbs) != 0 ||
		!strings.Contains(string(request.resultDescriptor[2*controlDescriptorRecordBytes:3*controlDescriptorRecordBytes]), "_RESULT") {
		return screen{}, errors.New("first Save control call differs from the observed A4H layout")
	}
	row, err := buildControlReplyDescriptor(request.resultDescriptor[2*controlDescriptorRecordBytes:3*controlDescriptorRecordBytes], map[int]int{0: 9})
	if err != nil {
		return screen{}, err
	}
	inline := []byte("PARAMS")
	inline = append(inline, 3, 1, 3, 2, 0, 8, 0, 0, 0, 44, 0, 0, 0, 4)
	for i := 0; i < 4; i++ {
		marker := []byte{3, 4, 3, 4, 0, 1}
		if i == 0 {
			marker[1] = 2
		}
		if i == 2 {
			marker[5] = 44
		}
		inline = append(inline, marker...)
		if i == 2 {
			inline = append(inline, row...)
		} else {
			inline = append(inline, ' ')
		}
	}
	inline = append(inline, 3, 4, 3, 1, 0, 4)
	handle := s.controlHandles.allocate()
	result, err := buildControlHandleResultRecord(request.valuePool[3*controlValueRecordBytes:4*controlValueRecordBytes], handle)
	if err != nil {
		return screen{}, err
	}
	values, err := buildControlReplyValuePool(request.valuePool, map[int][]byte{3: result})
	if err != nil {
		return screen{}, err
	}
	compressed, err := compressControlLZH(values)
	if err != nil {
		return screen{}, err
	}
	compressed, err = finalizeSaveLZH(compressed, values)
	if err != nil {
		return screen{}, err
	}
	payload, err := buildSecondA4HReplyFrame(counter, address, inline, compressed, request.tables)
	if err != nil {
		return screen{}, err
	}
	payload, err = markSaveReplyTables(payload, 1)
	if err != nil {
		return screen{}, err
	}
	return s.sendWriteControlReply(ctx, payload)
}

// answerSaveURLControl returns the source-document URL supplied by the
// second Save OLE call in its type-8 result slot.
func (s *liveSession) answerSaveURLControl(ctx context.Context) (screen, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.controlReplayCount != 7 {
		return screen{}, errors.New("Save URL reply requires the first Save OLE answer")
	}
	request, counter, address, err := s.pendingSaveControl()
	if err != nil {
		return screen{}, err
	}
	if len(request.resultDescriptor) != 6*controlDescriptorRecordBytes ||
		len(request.valuePool) != 8*controlValueRecordBytes || len(request.verbs) != 0 ||
		!strings.Contains(string(request.resultDescriptor[5*controlDescriptorRecordBytes:]), "_RESULT") {
		return screen{}, errors.New("second Save control call differs from the observed A4H layout")
	}
	urlValue := strings.TrimSpace(string(request.valuePool[6*controlValueRecordBytes+32 : 7*controlValueRecordBytes]))
	urlValue = strings.TrimSpace(strings.TrimPrefix(urlValue, "000000000 "))
	if !strings.HasPrefix(urlValue, "SAPR3://") {
		return screen{}, errors.New("second Save control call lacks its SAPR3 source URL")
	}
	params, err := buildControlReplyDescriptor(request.resultDescriptor, map[int]int{5: 8})
	if err != nil {
		return screen{}, err
	}
	result, err := buildControlScalarResultRecord(request.valuePool[7*controlValueRecordBytes:], urlValue)
	if err != nil {
		return screen{}, err
	}
	values, err := buildControlReplyValuePool(request.valuePool, map[int][]byte{7: result})
	if err != nil {
		return screen{}, err
	}
	packedParams, err := compressControlLZH(params)
	if err != nil {
		return screen{}, err
	}
	packedParams, err = finalizeSaveLZH(packedParams, params)
	if err != nil {
		return screen{}, err
	}
	packedValues, err := compressControlLZH(values)
	if err != nil {
		return screen{}, err
	}
	packedValues, err = finalizeSaveLZH(packedValues, values)
	if err != nil {
		return screen{}, err
	}
	payload, err := buildControlReplyFrameWithTables(counter, address, packedParams, packedValues, request.tables)
	if err != nil {
		return screen{}, err
	}
	payload, err = markSaveReplyTables(payload, 2)
	if err != nil {
		return screen{}, err
	}
	return s.sendWriteControlReply(ctx, payload)
}

// answerSaveSourceTransfer supplies the new editor buffer only when SAP's
// pending request is DP_GET_CLIENT_TABLE45A in SAPLCNDP.
func (s *liveSession) answerSaveSourceTransfer(ctx context.Context, source string) (screen, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.controlReplayCount != 8 {
		return screen{}, errors.New("source transfer requires the two preceding Save OLE answers")
	}
	request, counter, address, err := s.pendingSaveControl()
	if err != nil {
		return screen{}, err
	}
	if len(request.resultDescriptor) != 0 || len(request.valuePool) != 0 {
		return screen{}, errors.New("source transfer request unexpectedly carries OLE result tables")
	}
	item, ok := s.state.latest(diag.ItemAPPL, 0x08, 0x00)
	if !ok || !bytes.Contains(item.Value, []byte("SAPLCNDP")) ||
		!bytes.Contains(item.Value, []byte("DP_GET_CLIENT_TABLE45A")) ||
		!bytes.Contains(item.Value, []byte("INSUBTYPE")) {
		return screen{}, errors.New("pending Control Framework call is not the observed ABAP source transfer")
	}
	payload, err := buildABAPSourceTransferFrame(counter, address, source)
	if err != nil {
		return screen{}, err
	}
	result, err := s.sendWriteControlReply(ctx, payload)
	if err != nil {
		return screen{}, fmt.Errorf("saving ABAP source through DIAG: %w", err)
	}
	return result, nil
}
