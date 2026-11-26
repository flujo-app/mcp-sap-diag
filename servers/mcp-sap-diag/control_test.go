package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"testing"

	"github.com/oisee/open-diag-go/pkg/alv"
)

func TestControlTableFramingRoundTripsThroughIndependentDecoder(t *testing.T) {
	for _, length := range []int{56, 242, 386, 569, 1467} {
		compressed := bytes.Repeat([]byte{'a'}, length)
		copy(compressed[:8], []byte{1, 0, 0, 0, 0x12, 0x1f, 0x9d, 2})
		framed, err := frameControlTableStream(compressed)
		if err != nil {
			t.Fatalf("length %d: %v", length, err)
		}
		decoded := alv.ExtractLZHStreams(framed)
		if len(decoded) != 1 || len(decoded[0]) < length ||
			!bytes.Equal(decoded[0][:length], compressed) {
			t.Fatalf("length %d did not survive RFC row framing", length)
		}
	}
}

func TestControlInspectionAccountsForFiveByteTableTrailer(t *testing.T) {
	pool := bytes.Repeat([]byte{' '}, 337)
	copy(pool[32:], "000000000")
	compressed, err := alv.Compress(pool)
	if err != nil {
		t.Fatal(err)
	}
	framed, err := frameControlTableStream(compressed)
	if err != nil {
		t.Fatal(err)
	}
	metadata := make([]byte, 28)
	binary.BigEndian.PutUint32(metadata[24:], uint32(len(alv.ExtractLZHStreams(framed)[0])+5))
	value := append([]byte("VARS"), metadata...)
	value = append(value, framed...)
	request, err := decodeControlRequest(value)
	if err != nil {
		t.Fatal(err)
	}
	if len(request.streams) != 1 || request.streams[0].LengthMismatch ||
		request.streams[0].EffectiveBytes != len(alv.ExtractLZHStreams(framed)[0]) ||
		request.streams[0].Table != "VARS" || request.streams[0].Role != "value_pool" {
		t.Fatalf("unexpected stream summary: %+v", request.streams)
	}
	binary.BigEndian.PutUint32(value[len("VARS")+24:], uint32(len(alv.ExtractLZHStreams(framed)[0])+6))
	request, err = decodeControlRequest(value)
	if err != nil || len(request.streams) != 1 || !request.streams[0].LengthMismatch {
		t.Fatalf("expected nonfatal adjusted length mismatch: %+v, %v", request.streams, err)
	}
}

func TestControlTableHeaderPairsNameWithDeclaredLength(t *testing.T) {
	value := append(make([]byte, 20), []byte("VARS")...)
	header := make([]byte, 28)
	binary.BigEndian.PutUint32(header[24:], 56)
	value = append(value, header...)
	value = append(value, []byte{0, 0, 0, 0, 0x12, 0x1f, 0x9d, 2}...)
	headers := locateControlTableHeaders(value)
	if len(headers) != 1 || headers[0].name != "VARS" || headers[0].declared != 56 {
		t.Fatalf("table metadata: %+v", headers)
	}
}

func TestControlVerbParserAcceptsCallsWithoutCreateObject(t *testing.T) {
	var data []byte
	for i, entry := range []struct {
		name string
		flag byte
	}{
		{"GetContainer", 'G'},
		{"SetGrid", 'S'},
		{"FreeObject", 'C'},
	} {
		data = append(data, []byte(fmt.Sprintf("%9d %-42s%c", i+1, entry.name, entry.flag))...)
	}
	verbs := parseControlVerbs(data)
	if len(verbs) != 3 || verbs[0].ObjectID != "1" ||
		verbs[1].Name != "SetGrid" || verbs[2].Flag != 'C' {
		t.Fatalf("parsed verbs: %+v", verbs)
	}
	data[52] = 'X'
	if got := parseControlVerbs(data); got != nil {
		t.Fatalf("accepted invalid verb flag: %+v", got)
	}
}

func TestControlReplyValuePoolClearsInputsAndKeepsHandles(t *testing.T) {
	handle := bytes.Repeat([]byte{' '}, controlValueRecordBytes)
	copy(handle[32:], "000000000O12-")
	input := bytes.Repeat([]byte{' '}, controlValueRecordBytes)
	copy(input[32:], "000000000sensitive-input")
	result := bytes.Repeat([]byte{' '}, controlValueRecordBytes)
	copy(result[:32], "_RESULT")
	request := append(append(append([]byte{}, handle...), input...), result...)
	answerRecord, err := buildControlHandleResultRecord(result, 13)
	if err != nil {
		t.Fatal(err)
	}
	answer, err := buildControlReplyValuePool(request, map[int][]byte{2: answerRecord})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(answer[:controlValueRecordBytes], handle) ||
		!bytes.Equal(answer[controlValueRecordBytes:2*controlValueRecordBytes], bytes.Repeat([]byte{' '}, controlValueRecordBytes)) ||
		!bytes.Equal(answer[2*controlValueRecordBytes:], answerRecord) {
		t.Fatal("reply pool did not preserve the handle, clear the input, and write the result")
	}
	if _, err := buildControlReplyValuePool(request, nil); err == nil {
		t.Fatal("accepted a reply without a frontend result")
	}
}
