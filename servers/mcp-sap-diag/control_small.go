package main

import (
	"bytes"
	"errors"
	"strings"
)

// buildSmallA4HInlineParams reduces the one input-only PARAMS row seen after
// an editor function event to one blank frontend row. It has no result slot.
func buildSmallA4HInlineParams(requestValue []byte) ([]byte, error) {
	at := bytes.Index(requestValue, []byte("PARAMS"))
	if at < 0 || at+20+6+controlDescriptorRecordBytes > len(requestValue) {
		return nil, errors.New("small A4H call has no one-row inline PARAMS table")
	}
	header := requestValue[at : at+20]
	wantHeader := append([]byte("PARAMS"),
		0x03, 0x01, 0x03, 0x02, 0x00, 0x08,
		0x00, 0x00, 0x00, 0x2c, 0x00, 0x00, 0x00, 0x01)
	if !bytes.Equal(header, wantHeader) ||
		!bytes.Equal(requestValue[at+20:at+26], []byte{3, 2, 3, 4, 0, 44}) {
		return nil, errors.New("small A4H inline PARAMS header differs from the observed shape")
	}
	row := requestValue[at+26 : at+26+controlDescriptorRecordBytes]
	if strings.Contains(string(row), "_RESULT") || !strings.Contains(string(row), "#1") {
		return nil, errors.New("small A4H inline PARAMS row is not an input descriptor")
	}
	out := make([]byte, 0, 20+7+6)
	out = append(out, header...)
	out = append(out, 3, 2, 3, 4, 0, 1, ' ')
	out = append(out, 3, 4, 3, 1, 0, 4)
	return out, nil
}

func buildSmallA4HValuePool(request controlRequest) ([]byte, error) {
	if len(request.verbs) != 0 || len(request.resultDescriptor) != 0 ||
		len(request.valuePool) != 2*controlValueRecordBytes {
		return nil, errors.New("small A4H value policy requires the observed two-record event call")
	}
	if _, err := controlHandleFromValue(request.valuePool[:controlValueRecordBytes]); err != nil {
		return nil, err
	}
	second := request.valuePool[controlValueRecordBytes:]
	if strings.TrimSpace(string(second[32:])) != "000000000 0" {
		return nil, errors.New("small A4H event call has an unexpected second value")
	}
	return buildControlReplyValuePool(request.valuePool, map[int][]byte{})
}
