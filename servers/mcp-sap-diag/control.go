package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/oisee/open-diag-go/pkg/alv"
	"github.com/oisee/open-diag-go/pkg/diag"
	"github.com/oisee/vibing-steampunk/pkg/sapcompress"
)

// controlRequest retains the decoded parts needed to build a future
// RFC_TR.01 answer. The summary sent over MCP contains counts only.
type controlRequest struct {
	resultDescriptor []byte
	valuePool        []byte
	verbs            []controlVerb
	streams          []controlStreamSummary
	plainStreams     [][]byte
	tables           map[string]controlTableHeader
}

type controlVerb struct {
	ObjectID string
	Name     string
	Flag     byte
}

func parseControlVerbs(data []byte) []controlVerb {
	if len(data) == 0 || len(data)%53 != 0 {
		return nil
	}
	var verbs []controlVerb
	for i := 0; i+53 <= len(data); i += 53 {
		rec := data[i : i+53]
		name := strings.TrimSpace(string(rec[10:52]))
		objectID := strings.TrimSpace(string(rec[:10]))
		if name == "" || objectID == "" ||
			(rec[52] != 'C' && rec[52] != 'S' && rec[52] != 'G') {
			return nil
		}
		for _, b := range rec[:52] {
			if b < 0x20 || b > 0x7e {
				return nil
			}
		}
		verbs = append(verbs, controlVerb{ObjectID: objectID, Name: name, Flag: rec[52]})
	}
	return verbs
}

// Some compact OLE calls carry VERBS as fixed-width inline RFC rows instead
// of a compressed table. Accept only the observed table header, row markers,
// and terminator; a matching word inside a value must not become an action.
func parseInlineControlVerbs(value []byte) []controlVerb {
	const name = "VERBS"
	header := []byte{3, 1, 3, 2, 0, 8, 0, 0, 0, 53}
	for search := 0; search < len(value); {
		rel := bytes.Index(value[search:], []byte(name))
		if rel < 0 {
			return nil
		}
		at := search + rel
		search = at + len(name)
		if at+len(name)+len(header)+4 > len(value) ||
			!bytes.Equal(value[search:search+len(header)], header) {
			continue
		}
		count := int(binary.BigEndian.Uint32(value[search+len(header) : search+len(header)+4]))
		if count < 1 || count > 4096 {
			continue
		}
		pos := search + len(header) + 4
		if count > (len(value)-pos-6)/(6+53) {
			continue
		}
		rows := make([]byte, 0, count*53)
		valid := true
		for i := 0; i < count; i++ {
			marker := []byte{3, 4, 3, 4, 0, 53}
			if i == 0 {
				marker[1] = 2
			}
			if !bytes.Equal(value[pos:pos+6], marker) {
				valid = false
				break
			}
			pos += 6
			rows = append(rows, value[pos:pos+53]...)
			pos += 53
		}
		if valid && bytes.Equal(value[pos:pos+6], []byte{3, 4, 2, 19, 0, 4}) {
			if verbs := parseControlVerbs(rows); len(verbs) == count {
				return verbs
			}
		}
	}
	return nil
}

type controlStreamSummary struct {
	Role            string `json:"role"`
	Table           string `json:"table,omitempty"`
	DeclaredBytes   int    `json:"declared_bytes,omitempty"`
	EffectiveBytes  int    `json:"effective_bytes,omitempty"`
	LengthMismatch  bool   `json:"length_mismatch,omitempty"`
	CompressedBytes int    `json:"compressed_bytes"`
	PlainBytes      int    `json:"plain_bytes"`
}

type controlTableHeader struct {
	name     string
	declared int
	wire     [28]byte
}

// RFC_TR table names are followed by 28 bytes of row metadata and then an
// eight-byte SAP-LZH header. The final four metadata bytes count the stream
// span supplied to the decompressor, which may itself contain zero slack,
// plus five zero trailer bytes. This shape matched PARAMS, VARS, VERBS, and
// RFC_QUEUE in the local A4H request/answer pairs.
func locateControlTableHeaders(value []byte) []controlTableHeader {
	var headers []controlTableHeader
	magic := []byte{0x12, 0x1f, 0x9d}
	for pos := 0; pos < len(value); {
		j := bytes.Index(value[pos:], magic)
		if j < 0 {
			break
		}
		start := pos + j - 4
		pos += j + len(magic)
		if start < 4 {
			continue
		}
		for _, name := range []string{"PARAMS", "VARS", "VERBS", "RFC_QUEUE"} {
			nameStart := start - 28 - len(name)
			if nameStart < 0 || !bytes.Equal(value[nameStart:nameStart+len(name)], []byte(name)) {
				continue
			}
			declared := int(binary.BigEndian.Uint32(value[start-4 : start]))
			header := controlTableHeader{name: name, declared: declared}
			copy(header.wire[:], value[start-28:start])
			headers = append(headers, header)
			break
		}
	}
	return headers
}

type controlVerbCount struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

type controlSummary struct {
	ControlBytes int                    `json:"control_item_bytes"`
	Streams      []controlStreamSummary `json:"streams"`
	VerbCount    int                    `json:"verb_count"`
	Verbs        []controlVerbCount     `json:"verbs"`
	InputSlots   int                    `json:"input_slots"`
	// ResultSlots is the count of PARAMS result descriptors, which may share VARS slots.
	ResultSlots                    int      `json:"result_slots"`
	NativeA4HResultTypeDescriptors int      `json:"native_a4h_result_type_descriptors"`
	UnknownResultTypeVerbs         []string `json:"unknown_result_type_verbs,omitempty"`
	ValueRecords                   int      `json:"value_records"`
	MissingPieces                  []string `json:"missing_pieces,omitempty"`
}

type controlSmallValue struct {
	Marker string `json:"marker"`
	Value  string `json:"value"`
}

type controlSmallProbe struct {
	Values          []controlSmallValue `json:"values"`
	DescriptorRows  []string            `json:"descriptor_rows,omitempty"`
	InlineParamsHex string              `json:"inline_params_hex,omitempty"`
}

// inspectSmallControl exposes only up to four fixed value records of a
// pending value-only call. The larger result-bearing calls are intentionally
// excluded to avoid returning an entire source or frontend value pool.
func (s *liveSession) inspectSmallControl() (controlSmallProbe, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conn == nil || !s.state.screen.ControlPending {
		return controlSmallProbe{}, errors.New("no Control Framework request is pending")
	}
	requestItem, ok := s.state.latest(diag.ItemAPPL, 0x08, 0x00)
	if !ok {
		return controlSmallProbe{}, errors.New("pending frame has no RFC_TR.00 item")
	}
	request, err := decodeControlRequest(requestItem.Value)
	if err != nil {
		return controlSmallProbe{}, err
	}
	if len(request.verbs) != 0 || len(request.valuePool) == 0 ||
		len(request.valuePool) > 4*controlValueRecordBytes ||
		len(request.resultDescriptor) > 4*controlDescriptorRecordBytes {
		return controlSmallProbe{}, errors.New("pending call is not a small Control Framework request")
	}
	out := controlSmallProbe{Values: []controlSmallValue{}}
	for off := 0; off < len(request.resultDescriptor); off += controlDescriptorRecordBytes {
		out.DescriptorRows = append(out.DescriptorRows,
			strings.TrimSpace(string(request.resultDescriptor[off:off+controlDescriptorRecordBytes])))
	}
	for off := 0; off < len(request.valuePool); off += controlValueRecordBytes {
		record := request.valuePool[off : off+controlValueRecordBytes]
		value := strings.TrimSpace(string(record[32:]))
		if len(value) > 100 {
			value = value[:100]
		}
		out.Values = append(out.Values, controlSmallValue{
			Marker: strings.TrimSpace(string(record[:32])), Value: value,
		})
	}
	if at := bytes.Index(requestItem.Value, []byte("PARAMS")); at >= 0 {
		end := at + 200
		if end > len(requestItem.Value) {
			end = len(requestItem.Value)
		}
		out.InlineParamsHex = fmt.Sprintf("%x", requestItem.Value[at:end])
	}
	return out, nil
}

func decodeControlRequest(value []byte) (controlRequest, error) {
	out := controlRequest{tables: map[string]controlTableHeader{}}
	streams := alv.ExtractLZHStreams(value)
	headers := locateControlTableHeaders(value)
	for i, compressed := range streams {
		if len(compressed) > maxFrame {
			return out, errors.New("Control Framework compressed stream exceeds 16 MiB")
		}
		paddedBytes := len(compressed)
		metadata := controlTableHeader{}
		lengthMismatch := false
		effectiveBytes := 0
		if len(headers) == len(streams) {
			metadata = headers[i]
			effectiveBytes = metadata.declared - 5
			if effectiveBytes >= 8 && effectiveBytes <= len(compressed) {
				compressed = compressed[:effectiveBytes]
			} else {
				// The table metadata is useful for identification even when the
				// dechunker yields fewer bytes than the adjusted declared size.
				lengthMismatch = true
			}
			out.tables[metadata.name] = metadata
		}
		header, err := sapcompress.ParseHeader(compressed)
		if err != nil {
			return out, fmt.Errorf("Control Framework stream header: %w", err)
		}
		if header.Length > maxFrame {
			return out, errors.New("Control Framework plain stream exceeds 16 MiB")
		}
		plain, err := sapcompress.Decompress(compressed)
		if err != nil {
			return out, fmt.Errorf("Control Framework decompression: %w", err)
		}
		role := "other"
		switch {
		case metadata.name == "PARAMS" && len(plain)%44 == 0 && out.resultDescriptor == nil:
			role = "result_descriptor"
			out.resultDescriptor = plain
		case metadata.name == "VARS" && len(plain)%337 == 0 && out.valuePool == nil:
			role = "value_pool"
			out.valuePool = plain
		case metadata.name == "VERBS" && len(out.verbs) == 0:
			if verbs := parseControlVerbs(plain); len(verbs) > 0 {
				role = "verbs"
				out.verbs = verbs
			}
		case metadata.name == "RFC_QUEUE":
			role = "rfc_queue"
		case metadata.name == "":
			switch {
			case len(plain)%44 == 0 && strings.Contains(string(plain), "_RESULT") && out.resultDescriptor == nil:
				role = "result_descriptor"
				out.resultDescriptor = plain
			case len(plain)%337 == 0 && strings.Contains(string(plain), "000000000") && out.valuePool == nil:
				role = "value_pool"
				out.valuePool = plain
			default:
				if verbs := parseControlVerbs(plain); len(verbs) > 0 && len(out.verbs) == 0 {
					role = "verbs"
					out.verbs = verbs
				}
			}
		}
		out.streams = append(out.streams, controlStreamSummary{
			Role: role, Table: metadata.name, DeclaredBytes: metadata.declared,
			EffectiveBytes:  effectiveBytes,
			LengthMismatch:  lengthMismatch,
			CompressedBytes: paddedBytes, PlainBytes: len(plain),
		})
		out.plainStreams = append(out.plainStreams, plain)
	}
	if len(out.verbs) == 0 {
		out.verbs = parseInlineControlVerbs(value)
	}
	return out, nil
}

func (r controlRequest) summary(itemBytes int) controlSummary {
	out := controlSummary{ControlBytes: itemBytes, Streams: r.streams,
		VerbCount: len(r.verbs), Verbs: []controlVerbCount{}}
	if r.resultDescriptor == nil {
		out.MissingPieces = append(out.MissingPieces, "result_descriptor")
	}
	if r.valuePool == nil {
		out.MissingPieces = append(out.MissingPieces, "value_pool")
	} else {
		out.ValueRecords = len(r.valuePool) / 337
	}
	if len(r.verbs) == 0 {
		out.MissingPieces = append(out.MissingPieces, "verbs")
	}
	counts := map[string]int{}
	unknownResultVerbs := map[string]bool{}
	for _, verb := range r.verbs {
		counts[verb.Name]++
	}
	for name, count := range counts {
		out.Verbs = append(out.Verbs, controlVerbCount{Name: name, Count: count})
	}
	sort.Slice(out.Verbs, func(i, j int) bool { return out.Verbs[i].Name < out.Verbs[j].Name })
	for i := 0; i+44 <= len(r.resultDescriptor); i += 44 {
		parts := strings.Fields(string(r.resultDescriptor[i : i+44]))
		if len(parts) < 4 {
			continue
		}
		switch {
		case strings.HasPrefix(parts[2], "_RESULT"):
			out.ResultSlots++
			group, err := strconv.Atoi(parts[0])
			if err != nil || group < 1 || group > len(r.verbs) {
				unknownResultVerbs["<invalid verb group>"] = true
			} else if _, known := observedControlResultTypes[r.verbs[group-1].Name]; known {
				out.NativeA4HResultTypeDescriptors++
			} else {
				unknownResultVerbs[r.verbs[group-1].Name] = true
			}
		case strings.HasPrefix(parts[2], "#"):
			out.InputSlots++
		}
	}
	for name := range unknownResultVerbs {
		out.UnknownResultTypeVerbs = append(out.UnknownResultTypeVerbs, name)
	}
	sort.Strings(out.UnknownResultTypeVerbs)
	return out
}

func (s *liveSession) inspectControl() (controlSummary, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conn == nil || !s.state.screen.ControlPending {
		return controlSummary{}, errors.New("no Control Framework request is pending")
	}
	for _, it := range s.state.recentItems {
		if (it.Type == diag.ItemAPPL || it.Type == diag.ItemAPPL4) && it.ID == 0x08 && it.SID == 0x00 {
			request, err := decodeControlRequest(it.Value)
			if err != nil {
				return controlSummary{}, err
			}
			return request.summary(len(it.Value)), nil
		}
	}
	return controlSummary{}, errors.New("pending frame has no RFC_TR.00 item")
}
