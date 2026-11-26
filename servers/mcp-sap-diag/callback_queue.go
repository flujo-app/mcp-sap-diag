package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

const (
	callbackQueueRowBytes      = 1853
	callbackQueueHeaderBytes   = 64
	callbackQueueSequenceBytes = 4
	callbackQueuePayloadBytes  = callbackQueueRowBytes - callbackQueueHeaderBytes - callbackQueueSequenceBytes
)

var callbackSAPR3Reference = regexp.MustCompile(`(?i)SAPR3://[0-9a-f]{32}`)

type callbackQueueReference struct {
	Operation int    `json:"operation"`
	Verb      string `json:"verb"`
	Parameter string `json:"parameter"`
	ValueSlot int    `json:"value_slot"`
}

type callbackQueueObject struct {
	Index               int                      `json:"index"`
	StartRow            int                      `json:"start_row"`
	RowCount            int                      `json:"row_count"`
	PayloadBytes        int                      `json:"payload_bytes"`
	HeaderSHA256        string                   `json:"header_sha256"`
	SAPR3Reference      string                   `json:"sap_r3_reference,omitempty"`
	SAPR3ReferenceCount int                      `json:"sap_r3_reference_count"`
	ReferencedBy        []callbackQueueReference `json:"referenced_by"`
	Interpretation      string                   `json:"interpretation"`
}

type callbackQueueListArgs struct {
	ExpectedRevision string `json:"expected_revision" jsonschema:"Revision returned by diag_list_controls"`
	Start            int    `json:"start" jsonschema:"Zero-based first queue object"`
	Limit            int    `json:"limit" jsonschema:"Number of objects, 1 through 50"`
}

type callbackQueueList struct {
	Start       int                   `json:"start"`
	Total       int                   `json:"total"`
	Objects     []callbackQueueObject `json:"objects"`
	HasMore     bool                  `json:"has_more"`
	Description string                `json:"description"`
}

type callbackQueueReadArgs struct {
	ExpectedRevision string `json:"expected_revision" jsonschema:"Revision returned by diag_list_controls"`
	Object           int    `json:"object" jsonschema:"Zero-based queue object index"`
	Offset           int    `json:"offset" jsonschema:"Zero-based byte offset in the joined row payload"`
	Limit            int    `json:"limit" jsonschema:"Maximum bytes to read, 1 through 4096"`
}

type callbackQueuePage struct {
	Object      int    `json:"object"`
	Offset      int    `json:"offset"`
	TotalBytes  int    `json:"total_bytes"`
	Hex         string `json:"hex"`
	SHA256      string `json:"sha256"`
	HasMore     bool   `json:"has_more"`
	Description string `json:"description"`
}

type parsedQueueObject struct {
	info    callbackQueueObject
	payload []byte
}

func callbackURLReferences(request controlRequest) map[string][]callbackQueueReference {
	out := map[string][]callbackQueueReference{}
	if len(request.resultDescriptor)%controlDescriptorRecordBytes != 0 ||
		len(request.valuePool)%controlValueRecordBytes != 0 {
		return out
	}
	for offset := 0; offset < len(request.resultDescriptor); offset += controlDescriptorRecordBytes {
		fields := strings.Fields(string(request.resultDescriptor[offset : offset+controlDescriptorRecordBytes]))
		if len(fields) < 4 {
			continue
		}
		group, groupErr := strconv.Atoi(fields[0])
		slot, slotErr := strconv.Atoi(fields[3])
		if groupErr != nil || slotErr != nil || group < 1 || group > len(request.verbs) ||
			slot < 1 || slot > len(request.valuePool)/controlValueRecordBytes {
			continue
		}
		value := request.valuePool[(slot-1)*controlValueRecordBytes : slot*controlValueRecordBytes]
		for _, match := range callbackSAPR3Reference.FindAll(value, -1) {
			url := strings.ToUpper(string(match))
			out[url] = append(out[url], callbackQueueReference{
				Operation: group - 1, Verb: request.verbs[group-1].Name,
				Parameter: fields[2], ValueSlot: slot,
			})
		}
	}
	return out
}

// The native 262- and 311-verb A4H calls and the headless 205-verb call all
// used 1853-byte RFC_QUEUE rows: 64 opaque header bytes, a big-endian row
// sequence, and 1785 payload bytes. No inner object format is assumed here.
func parseCallbackQueueObjects(request controlRequest) ([]parsedQueueObject, error) {
	var queue []byte
	for index, summary := range request.streams {
		if summary.Table == "RFC_QUEUE" && index < len(request.plainStreams) {
			if queue != nil {
				return nil, errors.New("pending callback has multiple RFC_QUEUE streams")
			}
			queue = request.plainStreams[index]
		}
	}
	if len(queue) == 0 || len(queue)%callbackQueueRowBytes != 0 {
		return nil, errors.New("RFC_QUEUE does not match the observed 1853-byte row layout; use diag_read_callback_stream")
	}
	var objects []parsedQueueObject
	seenHeaders := map[string]bool{}
	var current *parsedQueueObject
	var currentHeader []byte
	for row := 0; row < len(queue)/callbackQueueRowBytes; row++ {
		record := queue[row*callbackQueueRowBytes : (row+1)*callbackQueueRowBytes]
		header := record[:callbackQueueHeaderBytes]
		sequence := binary.BigEndian.Uint32(record[callbackQueueHeaderBytes : callbackQueueHeaderBytes+callbackQueueSequenceBytes])
		if current == nil || !bytes.Equal(header, currentHeader) {
			if sequence != 1 || seenHeaders[string(header)] {
				return nil, fmt.Errorf("RFC_QUEUE row %d has an unrecognized object boundary or sequence", row)
			}
			seenHeaders[string(header)] = true
			digest := sha256.Sum256(header)
			objects = append(objects, parsedQueueObject{info: callbackQueueObject{
				Index: len(objects), StartRow: row, HeaderSHA256: hex.EncodeToString(digest[:]),
				ReferencedBy: []callbackQueueReference{},
			}})
			current = &objects[len(objects)-1]
			currentHeader = header
		} else if sequence != uint32(current.info.RowCount)+1 {
			return nil, fmt.Errorf("RFC_QUEUE row %d has a nonconsecutive sequence", row)
		}
		current.info.RowCount++
		current.payload = append(current.payload, record[callbackQueueHeaderBytes+callbackQueueSequenceBytes:]...)
	}
	references := callbackURLReferences(request)
	for index := range objects {
		object := &objects[index]
		object.info.PayloadBytes = len(object.payload)
		urls := map[string]bool{}
		for _, match := range callbackSAPR3Reference.FindAll(object.payload, -1) {
			urls[strings.ToUpper(string(match))] = true
		}
		object.info.SAPR3ReferenceCount = len(urls)
		switch len(urls) {
		case 0:
			object.info.Interpretation = "Framed queue object; no SAPR3 reference found, inner payload is uninterpreted"
		case 1:
			for url := range urls {
				object.info.SAPR3Reference = url
				object.info.ReferencedBy = append(object.info.ReferencedBy, references[url]...)
			}
			object.info.Interpretation = "Framed queue object linked by an observed SAPR3 reference; inner payload is uninterpreted"
		default:
			object.info.Interpretation = "Framed queue object with multiple SAPR3 references; association is ambiguous"
		}
		sort.Slice(object.info.ReferencedBy, func(i, j int) bool {
			if object.info.ReferencedBy[i].Operation != object.info.ReferencedBy[j].Operation {
				return object.info.ReferencedBy[i].Operation < object.info.ReferencedBy[j].Operation
			}
			return object.info.ReferencedBy[i].Parameter < object.info.ReferencedBy[j].Parameter
		})
	}
	return objects, nil
}

func listCallbackQueueObjectsFromRequest(request controlRequest, start, limit int) (callbackQueueList, error) {
	if start < 0 || limit < 1 || limit > 50 {
		return callbackQueueList{}, errors.New("start must be nonnegative and limit must be 1 through 50")
	}
	objects, err := parseCallbackQueueObjects(request)
	if err != nil {
		return callbackQueueList{}, err
	}
	if start > len(objects) {
		return callbackQueueList{}, fmt.Errorf("start %d exceeds %d queue objects", start, len(objects))
	}
	end := start + limit
	if end > len(objects) {
		end = len(objects)
	}
	page := callbackQueueList{Start: start, Total: len(objects),
		Objects: make([]callbackQueueObject, 0, end-start), HasMore: end < len(objects),
		Description: "Observed RFC_QUEUE row groups and SAPR3 references; no ALV rows, cells, or frontend execution are inferred"}
	for _, object := range objects[start:end] {
		page.Objects = append(page.Objects, object.info)
	}
	return page, nil
}

func readCallbackQueueObjectFromRequest(request controlRequest, object, offset, limit int) (callbackQueuePage, error) {
	if offset < 0 || limit < 1 || limit > 4096 {
		return callbackQueuePage{}, errors.New("offset must be nonnegative and limit must be 1 through 4096")
	}
	objects, err := parseCallbackQueueObjects(request)
	if err != nil {
		return callbackQueuePage{}, err
	}
	if object < 0 || object >= len(objects) {
		return callbackQueuePage{}, errors.New("queue object index is outside the pending callback")
	}
	payload := objects[object].payload
	if offset > len(payload) {
		return callbackQueuePage{}, fmt.Errorf("offset %d exceeds %d queue payload bytes", offset, len(payload))
	}
	end := offset + limit
	if end > len(payload) {
		end = len(payload)
	}
	digest := sha256.Sum256(payload)
	return callbackQueuePage{Object: object, Offset: offset, TotalBytes: len(payload),
		Hex: hex.EncodeToString(payload[offset:end]), SHA256: hex.EncodeToString(digest[:]),
		HasMore:     end < len(payload),
		Description: "Joined RFC_QUEUE row payload bytes, including padding; inner object format is uninterpreted"}, nil
}

func (s *liveSession) listCallbackQueueObjects(args callbackQueueListArgs) (callbackQueueList, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conn == nil {
		return callbackQueueList{}, errors.New("no DIAG session is open")
	}
	request, err := pendingControlRequestFromState(s.state, args.ExpectedRevision)
	if err != nil {
		return callbackQueueList{}, err
	}
	return listCallbackQueueObjectsFromRequest(request, args.Start, args.Limit)
}

func (s *liveSession) readCallbackQueueObject(args callbackQueueReadArgs) (callbackQueuePage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conn == nil {
		return callbackQueuePage{}, errors.New("no DIAG session is open")
	}
	request, err := pendingControlRequestFromState(s.state, args.ExpectedRevision)
	if err != nil {
		return callbackQueuePage{}, err
	}
	return readCallbackQueueObjectFromRequest(request, args.Object, args.Offset, args.Limit)
}
