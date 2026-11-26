package main

import (
	"bufio"
	"encoding/hex"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/oisee/open-diag-go/pkg/diag"
)

// Optional structural audit of a protected, already accepted SE09 transfer.
// The caller decrypts its JSONL in memory and pipes it to stdin. This test
// logs geometry and token classes only, never request IDs or descriptions.
func TestAcceptedSE09BulkGeometryFromStdin(t *testing.T) {
	if os.Getenv("SAP_DIAG_ACCEPTED_SE09_BULK_SCAN") != "1" {
		t.Skip("set SAP_DIAG_ACCEPTED_SE09_BULK_SCAN and pipe an accepted protected SE09 capture")
	}
	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 1<<16), 64<<20)
	var chunks [][]byte
	var sids []byte
	var lengths []int
	seenBulk := false
	for scanner.Scan() {
		var record struct {
			Direction string `json:"direction"`
			Dir       string `json:"dir"`
			Hex       string `json:"hex"`
		}
		if err := json.Unmarshal(scanner.Bytes(), &record); err != nil {
			t.Fatal(err)
		}
		if record.Direction == "gui_to_sap" || record.Dir == "C->S" || record.Hex == "" {
			continue
		}
		wire, err := hex.DecodeString(record.Hex)
		if err != nil {
			t.Fatal(err)
		}
		message, err := diag.ParseMessage(wire, false)
		if err != nil {
			continue // NI control and connection setup frames are not DIAG messages.
		}
		for _, item := range diag.ParseItems(message.Body) {
			if (item.Type == diag.ItemAPPL || item.Type == diag.ItemAPPL4) &&
				item.ID == 0x08 && (item.SID == 0x04 || item.SID == 0x06) && len(item.Value) > 0 {
				if item.SID == 0x04 {
					if !seenBulk {
						chunks, sids, lengths = nil, nil, nil
					}
					seenBulk = true
				} else if !seenBulk {
					continue // Earlier frontend context is not part of the displayed list.
				}
				chunks = append(chunks, append([]byte(nil), item.Value...))
				sids = append(sids, item.SID)
				lengths = append(lengths, len(item.Value))
			}
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	candidate, tokens, err := detectWireTableCandidate(chunks)
	if err != nil || candidate == nil {
		t.Fatalf("accepted SE09 trace has no structural candidate: %v", err)
	}
	classes := make([]map[string]int, candidate.Columns)
	offsets := make([]int, candidate.Columns)
	for column := range classes {
		classes[column] = map[string]int{}
		offsets[column] = tokens[candidate.startToken+column].Offset - candidate.StartOffset
	}
	for row := 0; row < candidate.Rows; row++ {
		for column := 0; column < candidate.Columns; column++ {
			value := tokens[candidate.startToken+row*candidate.Columns+column].Text
			kind := "other"
			switch {
			case transportIDPattern.MatchString(value):
				kind = "transport_id_shape"
			case value != "" && strings.Trim(value, "0123456789") == "":
				kind = "digits"
			case transportOwnerPattern.MatchString(value):
				kind = "short_identifier"
			case strings.Contains(value, " "):
				kind = "spaced_text"
			}
			classes[column][kind]++
		}
	}
	var outsideIDOffsets []int
	for index, token := range tokens {
		if !transportIDPattern.MatchString(token.Text) {
			continue
		}
		if index < candidate.startToken ||
			index >= candidate.startToken+candidate.Rows*candidate.Columns {
			outsideIDOffsets = append(outsideIDOffsets, token.Offset)
		}
	}
	parsed, err := parseObservedTransportChunks(chunks, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("bulk items=%d sids=%v lengths=%v bytes=%d tokens=%d structural_groups=%d fields=%d stride=%d start=%d start_token=%d field_offsets=%v field_profiles=%+v column_classes=%v outside_id_offsets=%v heuristic_requests=%d heuristic_incomplete=%d",
		len(chunks), sids, lengths, totalWireChunkBytes(chunks), len(tokens), candidate.Rows,
		candidate.Columns, candidate.StrideBytes, candidate.StartOffset,
		candidate.startToken, offsets, candidate.FieldProfiles, classes, outsideIDOffsets,
		parsed.ObservedCount, parsed.IncompleteRows)
}

func totalWireChunkBytes(chunks [][]byte) int {
	total := 0
	for _, chunk := range chunks {
		total += len(chunk)
	}
	return total
}
