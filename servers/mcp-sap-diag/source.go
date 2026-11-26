package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"unicode/utf16"

	"github.com/oisee/open-diag-go/pkg/alv"
	"github.com/oisee/open-diag-go/pkg/diag"
	"github.com/oisee/vibing-steampunk/pkg/sapcompress"
)

const maxSourceStream = 8 << 20

type reportSource struct {
	Program  string `json:"program"`
	Source   string `json:"source"`
	Encoding string `json:"encoding"`
}

type reportSourceArgs struct {
	Program string `json:"program" jsonschema:"ABAP report name currently being displayed in the editor"`
}

// sourceStreamProbe reports marker positions and a bounded preview. It helps
// distinguish a missing stream from an unsupported source layout when testing
// another program or SAP release.
type sourceStreamProbe struct {
	Depth               int    `json:"depth"`
	PlainBytes          int    `json:"plain_bytes"`
	UTF16ProgramOffset  int    `json:"utf16_program_offset"`
	UTF16ReportOffset   int    `json:"utf16_report_offset"`
	ASCIIProgramOffset  int    `json:"ascii_program_offset"`
	ASCIIReportOffset   int    `json:"ascii_report_offset"`
	UTF16Preview        string `json:"utf16_preview,omitempty"`
	UTF16PreviewOffset  int    `json:"utf16_preview_offset,omitempty"`
	UTF16ProgramContext string `json:"utf16_program_context,omitempty"`
	FirstNULPairOffset  int    `json:"first_nul_pair_offset"`
}

type sourceProbeResult struct {
	Program string              `json:"program"`
	Streams []sourceStreamProbe `json:"streams"`
}

func utf16LEBytes(s string) []byte {
	out := make([]byte, 0, 2*len(s))
	for _, c := range s {
		if c > 0x7f {
			continue
		}
		out = append(out, byte(c), 0)
	}
	return out
}

func probeReportSource(items []diag.Item, program string) (sourceProbeResult, error) {
	name, err := normalizeReportName(program)
	if err != nil {
		return sourceProbeResult{}, err
	}
	result := sourceProbeResult{Program: name, Streams: []sourceStreamProbe{}}
	add := func(depth int, decoded []byte) {
		probe := sourceStreamProbe{
			Depth: depth, PlainBytes: len(decoded),
			UTF16ProgramOffset: bytes.Index(decoded, utf16LEBytes(name)),
			UTF16ReportOffset:  bytes.Index(decoded, utf16LEBytes("REPORT ")),
			ASCIIProgramOffset: bytes.Index(decoded, []byte(name)),
			ASCIIReportOffset:  bytes.Index(decoded, []byte("REPORT ")),
			FirstNULPairOffset: bytes.Index(decoded, []byte{0, 0}),
		}
		if probe.UTF16ProgramOffset >= 0 {
			start := probe.UTF16ProgramOffset - 80
			if start < 0 {
				start = 0
			}
			start -= start % 2
			end := start + 360
			if end > len(decoded) {
				end = len(decoded)
			}
			end -= (end - start) % 2
			units := make([]uint16, 0, (end-start)/2)
			for i := start; i+1 < end; i += 2 {
				units = append(units, uint16(decoded[i])|uint16(decoded[i+1])<<8)
			}
			probe.UTF16ProgramContext = string(utf16.Decode(units))
		}
		if depth >= 2 && len(decoded) <= 1<<20 {
			best, bestOffset := []uint16(nil), 0
			for alignment := 0; alignment < 2; alignment++ {
				run, start := []uint16(nil), alignment
				for i := alignment; i+1 < len(decoded); i += 2 {
					unit := uint16(decoded[i]) | uint16(decoded[i+1])<<8
					if unit >= 0x20 && unit <= 0x7e || unit == '\r' || unit == '\n' || unit == '\t' {
						if len(run) == 0 {
							start = i
						}
						run = append(run, unit)
					} else {
						if len(run) > len(best) {
							best, bestOffset = run, start
						}
						run = nil
					}
				}
				if len(run) > len(best) {
					best, bestOffset = run, start
				}
			}
			if len(best) >= 10 {
				if len(best) > 200 {
					best = best[:200]
				}
				probe.UTF16Preview = string(utf16.Decode(best))
				probe.UTF16PreviewOffset = bestOffset
			}
		}
		result.Streams = append(result.Streams, probe)
	}
	for _, it := range items {
		if (it.Type != diag.ItemAPPL && it.Type != diag.ItemAPPL4) || it.ID != 0x08 || it.SID != 0x00 {
			continue
		}
		for _, outer := range alv.ExtractLZHStreams(it.Value) {
			decoded, err := decompressBounded(outer)
			if err != nil {
				continue
			}
			add(1, decoded)
			for _, inner := range alv.ExtractLZHStreams(decoded) {
				text, err := decompressBounded(inner)
				if err == nil {
					add(2, text)
				}
			}
			if len(decoded) >= 1853 && len(decoded)%1853 == 0 {
				joined := make([]byte, 0, len(decoded))
				for off := 0; off < len(decoded); off += 1853 {
					joined = append(joined, decoded[off+68:off+1853]...)
				}
				add(2, joined)
				for _, inner := range alv.ExtractLZHStreams(joined) {
					text, err := decompressBounded(inner)
					if err == nil {
						add(3, text)
					}
				}
			}
		}
	}
	return result, nil
}

func (s *liveSession) inspectSourceResearch(program string) (sourceProbeResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conn == nil || !s.state.screen.ControlPending {
		return sourceProbeResult{}, errors.New("no pending editor Control Framework call to inspect")
	}
	return probeReportSource(s.state.recentItems, program)
}

func normalizeReportName(name string) (string, error) {
	name = strings.ToUpper(strings.TrimSpace(name))
	if name == "" || len(name) > 40 {
		return "", errors.New("report name must contain 1 to 40 characters")
	}
	for _, c := range name {
		if c < 'A' || c > 'Z' {
			if c < '0' || c > '9' {
				if c != '_' && c != '/' {
					return "", fmt.Errorf("report name contains unsupported character %q", c)
				}
			}
		}
	}
	return name, nil
}

func decompressBounded(stream []byte) ([]byte, error) {
	header, err := sapcompress.ParseHeader(stream)
	if err != nil {
		return nil, err
	}
	if header.Length <= 0 || header.Length > maxSourceStream {
		return nil, fmt.Errorf("compressed stream promises %d bytes, outside source decoder limit", header.Length)
	}
	return sapcompress.Decompress(stream)
}

func utf16LEReport(data []byte, program string) (string, bool) {
	if len(data)%2 != 0 || len(data) < len(program)*2 {
		return "", false
	}
	end := len(data)
	for i := 0; i+1 < len(data); i += 2 {
		if data[i] == 0 && data[i+1] == 0 {
			end = i
			break
		}
	}
	if end == 0 {
		return "", false
	}
	units := make([]uint16, end/2)
	for i := range units {
		units[i] = uint16(data[2*i]) | uint16(data[2*i+1])<<8
	}
	for i := 0; i < len(units); i++ {
		switch {
		case units[i] >= 0xd800 && units[i] <= 0xdbff:
			if i+1 >= len(units) || units[i+1] < 0xdc00 || units[i+1] > 0xdfff {
				return "", false
			}
			i++
		case units[i] >= 0xdc00 && units[i] <= 0xdfff:
			return "", false
		}
	}
	source := string(utf16.Decode(units))
	source = strings.ReplaceAll(strings.ReplaceAll(source, "\r\n", "\n"), "\r", "\n")
	upper := strings.ToUpper(source)
	if !strings.Contains(upper, program) {
		return "", false
	}
	for _, c := range source {
		if c < 0x20 && c != '\n' && c != '\t' {
			return "", false
		}
	}
	if !strings.Contains(source, "\n") {
		// A one-line report is valid ABAP. With no line boundary to help
		// distinguish source from other UTF-16 callback values, require its
		// report declaration at the start of the document.
		trimmed := strings.TrimSpace(upper)
		if !strings.HasPrefix(trimmed, "REPORT "+program+".") &&
			!strings.HasPrefix(trimmed, "PROGRAM "+program+".") {
			return "", false
		}
	}
	looksLikeABAP := false
	for _, marker := range []string{"REPORT ", "PROGRAM ", "CLASS ", "FORM ", "DATA ", "SELECT ",
		"TYPES ", "INCLUDE ", "PARAMETERS ", "START-OF-SELECTION", "WRITE "} {
		if strings.Contains(upper, marker) {
			looksLikeABAP = true
			break
		}
	}
	if !looksLikeABAP {
		return "", false
	}
	return source, true
}

// sourceDATABIN extracts the uncompressed row table observed in a live A4H
// SE38 editor callback for a short report. Longer reports in that callback
// may instead use a nested compressed stream. Every length and row marker is
// checked before the bytes are considered source; an unrecognized shape is
// left for the other decoders or reported as unsupported.
func sourceDATABIN(data []byte) ([]byte, bool) {
	const tableName = "DATABIN"
	for search := 0; search < len(data); {
		rel := bytes.Index(data[search:], []byte(tableName))
		if rel < 0 {
			return nil, false
		}
		at := search + rel
		search = at + len(tableName)
		if at+len(tableName)+14 > len(data) ||
			!bytes.Equal(data[search:search+6], []byte{3, 1, 3, 2, 0, 8}) {
			continue
		}
		rowWidth := uint64(binary.BigEndian.Uint32(data[search+6:]))
		rowCount := uint64(binary.BigEndian.Uint32(data[search+10:]))
		if rowWidth == 0 || rowWidth > 4096 || rowCount == 0 ||
			rowCount > uint64(maxSourceStream)/rowWidth+1 {
			continue
		}
		// TOTALSIZE is a scalar in the same transfer envelope. The observed
		// marker is 02 01 02 03 00 04 followed by a little-endian uint32.
		before := at - 512
		if before < 0 {
			before = 0
		}
		sizeAt := bytes.LastIndex(data[before:at], []byte("TOTALSIZE"))
		if sizeAt < 0 {
			continue
		}
		sizeAt += before + len("TOTALSIZE")
		if sizeAt+10 > at ||
			!bytes.Equal(data[sizeAt:sizeAt+6], []byte{2, 1, 2, 3, 0, 4}) {
			continue
		}
		total := uint64(binary.LittleEndian.Uint32(data[sizeAt+6:]))
		if total == 0 || total > maxSourceStream || total > rowWidth*rowCount ||
			total <= rowWidth*(rowCount-1) {
			continue
		}
		result := make([]byte, 0, int(total))
		position := search + 14
		valid := true
		for row := uint64(0); row < rowCount; row++ {
			want := rowWidth
			if left := total - uint64(len(result)); left < want {
				want = left
			}
			prefix := byte(4)
			if row == 0 {
				prefix = 2
			}
			if position+6+int(want) > len(data) ||
				!bytes.Equal(data[position:position+4], []byte{3, prefix, 3, 4}) ||
				uint64(binary.BigEndian.Uint16(data[position+4:])) != want {
				valid = false
				break
			}
			position += 6
			result = append(result, data[position:position+int(want)]...)
			position += int(want)
		}
		if valid && uint64(len(result)) == total {
			return result, true
		}
	}
	return nil, false
}

// decodeReportSource descends the editor's RFC_TR.00 compressed streams. The
// final setup call contains nested UTF-16LE source for the displayed report.
// Larger reports can split the compressed source across fixed RFC_QUEUE
// records. This does not depend on the lexer-data RFC_TR.04 transfer.
func decodeReportSource(items []diag.Item, program string) (reportSource, error) {
	name, err := normalizeReportName(program)
	if err != nil {
		return reportSource{}, err
	}
	for _, it := range items {
		if (it.Type != diag.ItemAPPL && it.Type != diag.ItemAPPL4) || it.ID != 0x08 || it.SID != 0x00 {
			continue
		}
		for _, outer := range alv.ExtractLZHStreams(it.Value) {
			decoded, err := decompressBounded(outer)
			if err != nil {
				continue
			}
			if table, ok := sourceDATABIN(decoded); ok {
				if source, ok := utf16LEReport(table, name); ok {
					return reportSource{Program: name, Source: source, Encoding: "UTF-16LE on DIAG; UTF-8 in MCP"}, nil
				}
			}
			if source, ok := utf16LEReport(decoded, name); ok {
				return reportSource{Program: name, Source: source, Encoding: "UTF-16LE on DIAG; UTF-8 in MCP"}, nil
			}
			for _, inner := range alv.ExtractLZHStreams(decoded) {
				text, err := decompressBounded(inner)
				if err != nil {
					continue
				}
				if source, ok := utf16LEReport(text, name); ok {
					return reportSource{Program: name, Source: source, Encoding: "UTF-16LE on DIAG; UTF-8 in MCP"}, nil
				}
			}
			// Larger editor documents can be carried inside RFC_QUEUE as 1,853-byte
			// fixed records. The 68-byte frontend header in each record interrupts
			// the nested SAP-LZH stream, so remove those headers before inflating it.
			if len(decoded) >= 1853 && len(decoded)%1853 == 0 {
				joined := make([]byte, 0, len(decoded))
				for off := 0; off < len(decoded); off += 1853 {
					joined = append(joined, decoded[off+68:off+1853]...)
				}
				for _, inner := range alv.ExtractLZHStreams(joined) {
					text, err := decompressBounded(inner)
					if err != nil {
						continue
					}
					if source, ok := utf16LEReport(text, name); ok {
						return reportSource{Program: name, Source: source, Encoding: "UTF-16LE on DIAG; UTF-8 in MCP"}, nil
					}
				}
			}
		}
	}
	return reportSource{}, fmt.Errorf("no UTF-16LE source for report %s in the pending Control Framework call", name)
}

func (s *liveSession) readReportSource(program string) (reportSource, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conn == nil || !s.state.screen.ControlPending {
		return reportSource{}, errors.New("no pending editor Control Framework call to decode")
	}
	return decodeReportSource(s.state.recentItems, program)
}
