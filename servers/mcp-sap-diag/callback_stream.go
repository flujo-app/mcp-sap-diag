package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
)

type callbackStreamArgs struct {
	ExpectedRevision string `json:"expected_revision" jsonschema:"Revision returned by diag_list_controls"`
	Stream           int    `json:"stream" jsonschema:"Zero-based stream index in pending_call.summary.streams"`
	Offset           int    `json:"offset" jsonschema:"Zero-based byte offset in the decompressed table"`
	Limit            int    `json:"limit" jsonschema:"Maximum bytes to read, 1 through 4096"`
}

type callbackStreamPage struct {
	Stream      int    `json:"stream"`
	Role        string `json:"role"`
	Table       string `json:"table,omitempty"`
	Offset      int    `json:"offset"`
	TotalBytes  int    `json:"total_bytes"`
	Hex         string `json:"hex"`
	SHA256      string `json:"sha256"`
	HasMore     bool   `json:"has_more"`
	Description string `json:"description"`
}

func callbackStreamFromRequest(request controlRequest, stream, offset, limit int) (callbackStreamPage, error) {
	if stream < 0 || stream >= len(request.plainStreams) || stream >= len(request.streams) {
		return callbackStreamPage{}, errors.New("stream index is outside the pending callback")
	}
	if offset < 0 || limit < 1 || limit > 4096 {
		return callbackStreamPage{}, errors.New("offset must be nonnegative and limit must be 1 through 4096")
	}
	plain := request.plainStreams[stream]
	if offset > len(plain) {
		return callbackStreamPage{}, fmt.Errorf("offset %d exceeds %d decompressed bytes", offset, len(plain))
	}
	end := offset + limit
	if end > len(plain) {
		end = len(plain)
	}
	digest := sha256.Sum256(plain)
	return callbackStreamPage{
		Stream: stream, Role: request.streams[stream].Role,
		Table: request.streams[stream].Table, Offset: offset,
		TotalBytes: len(plain), Hex: hex.EncodeToString(plain[offset:end]),
		SHA256: hex.EncodeToString(digest[:]), HasMore: end < len(plain),
		Description: "Decompressed RFC_TR table bytes; row and widget semantics are not inferred",
	}, nil
}

func readCallbackStreamFromState(state dialogState, args callbackStreamArgs) (callbackStreamPage, error) {
	request, err := pendingControlRequestFromState(state, args.ExpectedRevision)
	if err != nil {
		return callbackStreamPage{}, err
	}
	return callbackStreamFromRequest(request, args.Stream, args.Offset, args.Limit)
}

func (s *liveSession) readCallbackStream(args callbackStreamArgs) (callbackStreamPage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conn == nil {
		return callbackStreamPage{}, errors.New("no DIAG session is open")
	}
	return readCallbackStreamFromState(s.state, args)
}
