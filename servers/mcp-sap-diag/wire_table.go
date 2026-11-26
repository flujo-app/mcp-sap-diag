package main

import (
	"encoding/binary"
	"errors"
	"fmt"
	"strings"

	"github.com/oisee/open-diag-go/pkg/diag"
)

// Offset-preserving counterpart to the pinned open-diag-go SplitRFCTR text
// scanner. Its results are compared with that scanner before layout detection.
type wireTextToken struct {
	Offset int
	Size   int
	Text   string
}

func scanRFCTRTextTokens(data []byte) []wireTextToken {
	var tokens []wireTextToken
	for offset := 0; offset+2 <= len(data); {
		length := int(binary.BigEndian.Uint16(data[offset:]))
		if length < 2 || length > 8192 || offset+2+length > len(data) {
			offset++
			continue
		}
		value := data[offset+2 : offset+2+length]
		printable, alnum, valid := 0, 0, true
		for _, c := range value {
			switch {
			case c >= 0x20 && c < 0x7f:
				printable++
				if c >= '0' && c <= '9' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' {
					alnum++
				}
			case c == 0:
			default:
				valid = false
			}
		}
		if !valid || alnum == 0 || printable*5 < len(value)*4 {
			offset++
			continue
		}
		tokens = append(tokens, wireTextToken{Offset: offset, Size: 2 + length,
			Text: strings.TrimRight(string(value), " \x00")})
		offset += 2 + length
	}
	return tokens
}

// A candidate is only repeated text geometry. Its grouping phase is unproven:
// groups can straddle GUI rows. Widget identity and actions remain unknown.
type wireTableCandidate struct {
	ID            string             `json:"id"`
	Kind          string             `json:"kind"`
	Rows          int                `json:"groups"`
	Columns       int                `json:"fields_per_group"`
	StrideBytes   int                `json:"stride_bytes"`
	StartOffset   int                `json:"start_offset"`
	FieldProfiles []wireFieldProfile `json:"field_profiles"`
	Confidence    string             `json:"confidence"`
	PhaseKnown    bool               `json:"phase_known"`
	Reason        string             `json:"reason"`
	startToken    int
}

// Field profiles describe repeated wire geometry and printable token shapes.
// They do not assign GUI columns, business roles, or a row boundary.
type wireFieldProfile struct {
	Index        int `json:"index"`
	OffsetBytes  int `json:"offset_bytes"`
	MinTextBytes int `json:"min_text_bytes"`
	MaxTextBytes int `json:"max_text_bytes"`
	Digits       int `json:"digits"`
	Identifiers  int `json:"identifiers"`
	Text         int `json:"text"`
}

func classifyWireField(value string) string {
	if value == "" {
		return "text"
	}
	digits, identifier := true, len(value) <= 64
	for _, b := range []byte(value) {
		if b < '0' || b > '9' {
			digits = false
		}
		if !((b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_') {
			identifier = false
		}
	}
	if digits {
		return "digits"
	}
	if identifier {
		return "identifier"
	}
	return "text"
}

func profileWireFields(candidate *wireTableCandidate, tokens []wireTextToken) {
	candidate.FieldProfiles = make([]wireFieldProfile, candidate.Columns)
	for column := 0; column < candidate.Columns; column++ {
		profile := &candidate.FieldProfiles[column]
		profile.Index = column
		profile.OffsetBytes = tokens[candidate.startToken+column].Offset - candidate.StartOffset
		profile.MinTextBytes = len(tokens[candidate.startToken+column].Text)
		for row := 0; row < candidate.Rows; row++ {
			value := tokens[candidate.startToken+row*candidate.Columns+column].Text
			length := len(value)
			if length < profile.MinTextBytes {
				profile.MinTextBytes = length
			}
			if length > profile.MaxTextBytes {
				profile.MaxTextBytes = length
			}
			switch classifyWireField(value) {
			case "digits":
				profile.Digits++
			case "identifier":
				profile.Identifiers++
			default:
				profile.Text++
			}
		}
	}
}

type wireTableRowsArgs struct {
	ID               string `json:"id" jsonschema:"Candidate ID returned by diag_list_controls"`
	ExpectedRevision string `json:"expected_revision" jsonschema:"Revision returned by diag_list_controls"`
	Start            int    `json:"start" jsonschema:"Zero-based first structural group"`
	Limit            int    `json:"limit" jsonschema:"Number of groups to read, 1 through 100"`
}

type wireTablePage struct {
	Candidate wireTableCandidate `json:"candidate"`
	Start     int                `json:"start"`
	Rows      [][]string         `json:"groups"`
	HasMore   bool               `json:"has_more"`
}

func detectWireTableCandidate(chunks [][]byte) (*wireTableCandidate, []wireTextToken, error) {
	joined, err := joinRFCTRChunks(chunks)
	if err != nil || len(joined) == 0 {
		return nil, nil, err
	}
	tokens := scanRFCTRTextTokens(joined)
	reference := diag.SplitRFCTR(joined).Strings
	if len(tokens) != len(reference) {
		return nil, nil, nil
	}
	for i, token := range tokens {
		if token.Text != reference[i] {
			return nil, nil, nil
		}
	}
	bestScore := 0
	var best *wireTableCandidate
	for columns := 2; columns <= 8; columns++ {
		runRows := make([]int, len(tokens))
		runStride := make([]int, len(tokens))
		for start := len(tokens) - 2*columns; start >= 0; start-- {
			stride := tokens[start+columns].Offset - tokens[start].Offset
			if stride < 32 || stride > 8192 {
				continue
			}
			match := true
			for column := 0; column < columns; column++ {
				if tokens[start+columns+column].Offset-tokens[start+column].Offset != stride ||
					tokens[start+column].Offset-tokens[start].Offset >= stride {
					match = false
					break
				}
			}
			if !match {
				continue
			}
			rows := 2
			if runStride[start+columns] == stride && runRows[start+columns] >= 2 {
				rows = 1 + runRows[start+columns]
			}
			runRows[start], runStride[start] = rows, stride
			score := rows * columns
			if rows >= 5 && score >= 20 && score > bestScore {
				bestScore = score
				best = &wireTableCandidate{ID: "wire_groups:0", Kind: "repeated_text_groups",
					Rows: rows, Columns: columns, StrideBytes: stride,
					StartOffset: tokens[start].Offset, Confidence: "structural_only",
					PhaseKnown: false,
					Reason:     "Repeated fixed-stride text fields; groups may cross GUI rows and widget identity, column names, and actions are unknown",
					startToken: start}
			}
		}
	}
	if best != nil {
		profileWireFields(best, tokens)
	}
	return best, tokens, nil
}

func (s *liveSession) readWireTableRows(args wireTableRowsArgs) (wireTablePage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conn == nil {
		return wireTablePage{}, errors.New("no DIAG session is open")
	}
	if args.Start < 0 || args.Limit < 1 || args.Limit > 100 {
		return wireTablePage{}, errors.New("start must be nonnegative and limit must be 1 through 100")
	}
	snapshot, err := controlsFromItems(s.state.screenItems, s.state.screen, s.state.bulkItems, s.state.recentItems)
	if err != nil {
		return wireTablePage{}, err
	}
	if args.ExpectedRevision == "" || args.ExpectedRevision != snapshot.Revision {
		return wireTablePage{}, errors.New("screen revision changed; call diag_list_controls again")
	}
	if snapshot.WireTable == nil || args.ID != snapshot.WireTable.ID {
		return wireTablePage{}, fmt.Errorf("wire record candidate %q is not available on this screen", args.ID)
	}
	candidate, tokens, err := detectWireTableCandidate(s.state.bulkItems)
	if err != nil {
		return wireTablePage{}, err
	}
	if candidate == nil || args.Start > candidate.Rows {
		return wireTablePage{}, errors.New("candidate groups are no longer available")
	}
	end := args.Start + args.Limit
	if end > candidate.Rows {
		end = candidate.Rows
	}
	page := wireTablePage{Candidate: *candidate, Start: args.Start, Rows: make([][]string, 0, end-args.Start),
		HasMore: end < candidate.Rows}
	for row := args.Start; row < end; row++ {
		cells := make([]string, candidate.Columns)
		for column := range cells {
			cells[column] = tokens[candidate.startToken+row*candidate.Columns+column].Text
		}
		page.Rows = append(page.Rows, cells)
	}
	return page, nil
}
