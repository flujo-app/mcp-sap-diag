package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"github.com/oisee/open-diag-go/pkg/diag"
)

// Wire regions are server-to-frontend RFC_TR and GUI-status items. These bytes
// can contain business data, so callers request bounded pages and no copy is persisted.
type wireRegionInfo struct {
	Source     string   `json:"source"`
	TotalBytes int      `json:"total_bytes"`
	Actions    []string `json:"actions"`
}

type wireRegionReadArgs struct {
	ExpectedRevision string `json:"expected_revision" jsonschema:"Revision returned by diag_list_controls"`
	Source           string `json:"source" jsonschema:"Wire region source from diag_list_controls: pending_call, control_prelude, bulk, or mnuentry_01 through mnuentry_04"`
	Offset           int    `json:"offset" jsonschema:"Zero-based byte offset"`
	Limit            int    `json:"limit" jsonschema:"Maximum bytes to read, 1 through 4096"`
}

type wireRegionPage struct {
	Source     string `json:"source"`
	Offset     int    `json:"offset"`
	TotalBytes int    `json:"total_bytes"`
	Hex        string `json:"hex"`
	SHA256     string `json:"sha256"`
	HasMore    bool   `json:"has_more"`
}

func wireRegionChunks(state dialogState, source string) ([][]byte, error) {
	switch source {
	case "pending_call":
		if !state.screen.ControlPending {
			return nil, errors.New("no Control Framework callback is pending")
		}
		for _, item := range state.recentItems {
			if (item.Type == diag.ItemAPPL || item.Type == diag.ItemAPPL4) &&
				item.ID == 0x08 && item.SID == 0x00 {
				return [][]byte{item.Value}, nil
			}
		}
		return nil, errors.New("pending frame has no RFC_TR.00 item")
	case "control_prelude":
		if !state.screen.ControlPending {
			return nil, errors.New("no Control Framework callback is pending")
		}
		var chunks [][]byte
		for _, item := range state.recentItems {
			if (item.Type == diag.ItemAPPL || item.Type == diag.ItemAPPL4) &&
				item.ID == 0x08 && item.SID == 0x06 {
				chunks = append(chunks, item.Value)
			}
		}
		if len(chunks) == 0 {
			return nil, errors.New("pending callback has no RFC_TR.06 prelude")
		}
		return chunks, nil
	case "bulk":
		if len(state.bulkItems) == 0 {
			return nil, errors.New("current screen has no RFC_TR bulk transfer")
		}
		return state.bulkItems, nil
	default:
		var sid byte
		switch source {
		case "mnuentry_01":
			sid = 1
		case "mnuentry_02":
			sid = 2
		case "mnuentry_03":
			sid = 3
		case "mnuentry_04":
			sid = 4
		default:
			return nil, fmt.Errorf("unknown wire region source %q", source)
		}
		var chunks [][]byte
		for _, item := range activeScreenItems(state.screenItems) {
			if item.Type == diag.ItemAPPL4 && item.ID == 0x0b && item.SID == sid {
				chunks = append(chunks, item.Value)
			}
		}
		if len(chunks) == 0 {
			return nil, fmt.Errorf("current screen has no %s GUI-status item", source)
		}
		return chunks, nil
	}
}

func wireRegions(state dialogState) []wireRegionInfo {
	regions := []wireRegionInfo{}
	for _, source := range []string{"pending_call", "control_prelude", "bulk", "mnuentry_01",
		"mnuentry_02", "mnuentry_03", "mnuentry_04"} {
		chunks, err := wireRegionChunks(state, source)
		if err != nil {
			continue
		}
		var size int
		for _, chunk := range chunks {
			size += len(chunk)
		}
		if size == 0 {
			continue
		}
		regions = append(regions, wireRegionInfo{Source: source,
			TotalBytes: size, Actions: []string{"read_wire_region"}})
	}
	return regions
}

func readWireRegionFromState(state dialogState, args wireRegionReadArgs) (wireRegionPage, error) {
	if args.ExpectedRevision == "" || args.ExpectedRevision != revisionForItems(
		state.screenItems, state.bulkItems, state.recentItems, state.screen.ControlPending) {
		return wireRegionPage{}, errors.New("screen revision changed; call diag_list_controls again")
	}
	if args.Offset < 0 || args.Limit < 1 || args.Limit > 4096 {
		return wireRegionPage{}, errors.New("offset must be nonnegative and limit must be 1 through 4096")
	}
	chunks, err := wireRegionChunks(state, args.Source)
	if err != nil {
		return wireRegionPage{}, err
	}
	h := sha256.New()
	var total int
	for _, chunk := range chunks {
		total += len(chunk)
		h.Write(chunk)
	}
	if args.Offset > total {
		return wireRegionPage{}, fmt.Errorf("offset %d exceeds %d available bytes", args.Offset, total)
	}
	end := args.Offset + args.Limit
	if end > total {
		end = total
	}
	page := make([]byte, 0, end-args.Offset)
	position := 0
	for _, chunk := range chunks {
		chunkStart, chunkEnd := position, position+len(chunk)
		position = chunkEnd
		if chunkEnd <= args.Offset || chunkStart >= end {
			continue
		}
		from := 0
		if args.Offset > chunkStart {
			from = args.Offset - chunkStart
		}
		to := len(chunk)
		if end < chunkEnd {
			to = end - chunkStart
		}
		page = append(page, chunk[from:to]...)
	}
	return wireRegionPage{Source: args.Source, Offset: args.Offset,
		TotalBytes: total, Hex: hex.EncodeToString(page),
		SHA256: hex.EncodeToString(h.Sum(nil)), HasMore: end < total}, nil
}

func (s *liveSession) readWireRegion(args wireRegionReadArgs) (wireRegionPage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conn == nil {
		return wireRegionPage{}, errors.New("no DIAG session is open")
	}
	if s.bulkOnly && strings.HasPrefix(args.Source, "mnuentry_") {
		return wireRegionPage{}, errors.New("no new dynpro followed the bulk transfer; the previous GUI status is stale")
	}
	return readWireRegionFromState(s.state, args)
}
