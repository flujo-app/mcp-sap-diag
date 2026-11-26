package main

import (
	"bytes"
	"errors"
	"fmt"
	"strings"

	"github.com/oisee/open-diag-go/pkg/diag"
)

// buildSecondA4HInlineParams turns the two uncompressed PARAMS rows in the
// observed SE38-entry request into the frontend's one-space input row and
// type-2 _RESULT row. The table header and result record come from the live
// request; no answer capture is needed.
func buildSecondA4HInlineParams(requestValue []byte) ([]byte, error) {
	at := bytes.Index(requestValue, []byte("PARAMS"))
	if at < 0 || at+20+6+controlDescriptorRecordBytes+6+controlDescriptorRecordBytes > len(requestValue) {
		return nil, errors.New("second A4H Control Framework request has no two-row inline PARAMS table")
	}
	header := requestValue[at : at+20]
	wantHeader := append([]byte("PARAMS"),
		0x03, 0x01, 0x03, 0x02, 0x00, 0x08,
		0x00, 0x00, 0x00, 0x2c, 0x00, 0x00, 0x00, 0x02)
	if !bytes.Equal(header, wantHeader) {
		return nil, errors.New("second A4H inline PARAMS header differs from the observed two-row shape")
	}
	firstAt := at + 20
	secondAt := firstAt + 6 + controlDescriptorRecordBytes
	if !bytes.Equal(requestValue[firstAt:firstAt+6], []byte{3, 2, 3, 4, 0, 44}) ||
		!bytes.Equal(requestValue[secondAt:secondAt+6], []byte{3, 4, 3, 4, 0, 44}) {
		return nil, errors.New("second A4H inline PARAMS row markers differ from the observed shape")
	}
	first := requestValue[firstAt+6 : firstAt+6+controlDescriptorRecordBytes]
	second := requestValue[secondAt+6 : secondAt+6+controlDescriptorRecordBytes]
	if strings.Contains(string(first), "_RESULT") || !strings.Contains(string(second), "_RESULT") {
		return nil, errors.New("second A4H inline PARAMS result row is not in the observed position")
	}
	result, err := buildControlReplyDescriptor(second, map[int]int{0: 2})
	if err != nil {
		return nil, err
	}
	out := make([]byte, 0, 83)
	out = append(out, header...)
	out = append(out, 3, 2, 3, 4, 0, 1, ' ')
	out = append(out, 3, 4, 3, 4, 0, controlDescriptorRecordBytes)
	out = append(out, result...)
	out = append(out, 3, 4, 3, 1, 0, 4)
	return out, nil
}

// buildSecondA4HValuePool models the first value-only call after /nSE38.
// Its scalar 40 is the observed GUI 7.40 frontend property result.
func buildSecondA4HValuePool(request controlRequest) ([]byte, error) {
	if (len(request.verbs) != 0 && (len(request.verbs) != 1 ||
		request.verbs[0].Name != "GetColumnWidth")) || len(request.resultDescriptor) != 0 ||
		len(request.valuePool) != 3*controlValueRecordBytes {
		return nil, errors.New("second A4H value policy requires the observed three-record value-only call")
	}
	if _, err := controlHandleFromValue(request.valuePool[:controlValueRecordBytes]); err != nil {
		return nil, fmt.Errorf("second A4H control input: %w", err)
	}
	resultRequest := request.valuePool[2*controlValueRecordBytes : 3*controlValueRecordBytes]
	result, err := buildControlScalarResultRecord(resultRequest, "40")
	if err != nil {
		return nil, err
	}
	return buildControlReplyValuePool(request.valuePool, map[int][]byte{2: result})
}

// buildSecondA4HReply assembles the value-only RFC_TR.01 shape with an
// uncompressed inline PARAMS table and a compressed VARS table.
func buildSecondA4HReply(address string, inlineParams, compressedValues []byte,
	requestHeaders map[string]controlTableHeader) ([]byte, error) {
	lead, err := buildControlReplyLeadIn(address)
	if err != nil {
		return nil, err
	}
	header, ok := requestHeaders["VARS"]
	if !ok {
		return nil, errors.New("second A4H Control Framework request has no VARS table header")
	}
	values, err := buildControlReplyTable(header, compressedValues)
	if err != nil {
		return nil, err
	}
	out := make([]byte, 0, len(lead)+4+283+len(inlineParams)+len(values)+57)
	out = append(out, lead...)
	out = append(out, 2, 1, 0, 15)
	out = append(out, buildControlExceptionSegment(false)...)
	out = append(out, inlineParams...)
	out = append(out, values...)
	out = append(out, buildControlReplyFooter(true)...)
	return out, nil
}

func buildSecondA4HReplyFrame(counter diag.Item, address string, inlineParams,
	compressedValues []byte, requestHeaders map[string]controlTableHeader) ([]byte, error) {
	if counter.Type != diag.ItemAPPL || counter.ID != 0x04 || counter.SID != 0x26 || len(counter.Value) != 4 {
		return nil, errors.New("second A4H control reply needs a 4-byte ST_USER counter")
	}
	value, err := buildSecondA4HReply(address, inlineParams, compressedValues, requestHeaders)
	if err != nil {
		return nil, err
	}
	return diag.EncodeMessage(diag.Header{ModeStat: 0}, []diag.Item{
		counter,
		{Type: diag.ItemAPPL, ID: 0x08, SID: 0x01, Value: value},
		{Type: diag.ItemEOM},
		{Type: diag.ItemEOM},
	}, false)
}
