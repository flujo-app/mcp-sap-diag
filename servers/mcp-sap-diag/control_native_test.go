package main

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/oisee/open-diag-go/pkg/alv"
	"github.com/oisee/open-diag-go/pkg/diag"
	"github.com/oisee/vibing-steampunk/pkg/sapcompress"
)

func nativeControlTablePlain(t *testing.T, value []byte, name string) []byte {
	t.Helper()
	for pos := 0; pos < len(value); {
		j := bytes.Index(value[pos:], []byte(name))
		if j < 0 {
			break
		}
		at := pos + j
		start := at + len(name) + 28
		if start+8 <= len(value) && bytes.Equal(value[start+4:start+7], []byte{0x12, 0x1f, 0x9d}) {
			streams := alv.ExtractLZHStreams(value[start:])
			declared := int(binary.BigEndian.Uint32(value[start-4:])) - 5
			if len(streams) == 0 || declared < 8 || declared > len(streams[0]) {
				t.Fatalf("invalid %s stream length", name)
			}
			plain, err := sapcompress.Decompress(streams[0][:declared])
			if err != nil {
				t.Fatal(err)
			}
			return plain
		}
		pos = at + len(name)
	}
	t.Fatalf("missing %s table", name)
	return nil
}

func nativeControlTableCompressed(t *testing.T, value []byte, name string) []byte {
	t.Helper()
	for pos := 0; pos < len(value); {
		j := bytes.Index(value[pos:], []byte(name))
		if j < 0 {
			break
		}
		at := pos + j
		start := at + len(name) + 28
		if start+8 <= len(value) && bytes.Equal(value[start+4:start+7], []byte{0x12, 0x1f, 0x9d}) {
			streams := alv.ExtractLZHStreams(value[start:])
			declared := int(binary.BigEndian.Uint32(value[start-4:])) - 5
			if len(streams) == 0 || declared < 8 || declared > len(streams[0]) {
				t.Fatalf("invalid %s compressed table length", name)
			}
			return streams[0][:declared]
		}
		pos = at + len(name)
	}
	t.Fatalf("missing compressed %s table", name)
	return nil
}

func TestNativeControlReplyWithExportXML(t *testing.T) {
	dir := os.Getenv("SAP_DIAG_CAPTURE_DIR")
	if dir == "" {
		t.Skip("set SAP_DIAG_CAPTURE_DIR for native A4H EXPORT_XML reply comparison")
	}
	for _, pair := range [][2]string{
		{"diag-study-009.bin", "diag-study-010.bin"},
		{"diag-study-098.bin", "diag-study-099.bin"},
		{"diag-study-128.bin", "diag-study-129.bin"},
	} {
		request := nativeControlValue(t, filepath.Join(dir, pair[0]), 0)
		answer := nativeControlValue(t, filepath.Join(dir, pair[1]), 1)
		headers := map[string]controlTableHeader{}
		for _, header := range locateControlTableHeaders(request) {
			headers[header.name] = header
		}
		exportAt := bytes.Index(answer, []byte("EXPORT_XML"))
		if exportAt != 145 || exportAt+16 > len(answer) {
			t.Fatalf("%s lacks observed EXPORT_XML framing", pair[1])
		}
		length := int(binary.BigEndian.Uint16(answer[exportAt+14 : exportAt+16]))
		start := exportAt + 16
		if length < 2 || start+length > len(answer) || answer[start+length-1] != 0 {
			t.Fatalf("%s has invalid EXPORT_XML length", pair[1])
		}
		xml := answer[start : start+length-1]
		extractedXML, err := extractControlExportXML(answer)
		if err != nil || !bytes.Equal(extractedXML, xml) {
			t.Fatalf("%s EXPORT_XML extraction differs", pair[1])
		}
		for _, name := range []string{"PARAMS", "VARS"} {
			extracted, err := extractControlCompressedTable(answer, name)
			if err != nil || !bytes.Equal(extracted, nativeControlTableCompressed(t, answer, name)) {
				t.Fatalf("%s %s compressed table extraction differs", pair[1], name)
			}
		}
		built, err := buildControlReplyWithExportXML(string(answer[45:60]), xml,
			nativeControlTableCompressed(t, answer, "PARAMS"),
			nativeControlTableCompressed(t, answer, "VARS"), headers)
		if err != nil {
			t.Fatal(err)
		}
		native := append([]byte(nil), answer...)
		for i := len(native) - 12; i < len(native)-8; i++ {
			native[i] = 0 // frontend elapsed-time float
		}
		if !bytes.Equal(built, native) {
			t.Fatalf("%s generated EXPORT_XML reply envelope differs from native", pair[1])
		}
		frame, err := os.ReadFile(filepath.Join(dir, pair[1]))
		if err != nil {
			t.Fatal(err)
		}
		parsed, err := diag.ParseMessage(frame, false)
		if err != nil {
			t.Fatal(err)
		}
		items := diag.ParseItems(parsed.Body)
		if len(items) != 4 || items[0].ID != 0x04 || items[0].SID != 0x26 {
			t.Fatalf("%s has an unexpected answer item shape", pair[1])
		}
		generated, err := buildControlReplyFrameWithExportXML(items[0], string(answer[45:60]), xml,
			nativeControlTableCompressed(t, answer, "PARAMS"),
			nativeControlTableCompressed(t, answer, "VARS"), headers)
		if err != nil {
			t.Fatal(err)
		}
		items[1].Value = native
		expected, err := diag.EncodeMessage(parsed.Header, items, false)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(generated, expected) {
			t.Fatalf("%s generated RFC_TR.01 frame differs from native with zero elapsed time", pair[1])
		}
	}
}

func TestNativeControlReplyDescriptor(t *testing.T) {
	dir := os.Getenv("SAP_DIAG_CAPTURE_DIR")
	if dir == "" {
		t.Skip("set SAP_DIAG_CAPTURE_DIR for native A4H descriptor comparison")
	}
	for _, pair := range [][2]string{
		{"diag-study-009.bin", "diag-study-010.bin"},
		{"diag-study-076.bin", "diag-study-077.bin"},
		{"diag-study-098.bin", "diag-study-099.bin"},
		{"diag-study-128.bin", "diag-study-129.bin"},
	} {
		requestValue := nativeControlValue(t, filepath.Join(dir, pair[0]), 0)
		decoded, err := decodeControlRequest(requestValue)
		if err != nil {
			t.Fatal(err)
		}
		request := nativeControlTablePlain(t, requestValue, "PARAMS")
		answer := nativeControlTablePlain(t, nativeControlValue(t, filepath.Join(dir, pair[1]), 1), "PARAMS")
		if len(request) != len(answer) || len(request)%controlDescriptorRecordBytes != 0 {
			t.Fatalf("%s/%s descriptor widths differ", pair[0], pair[1])
		}
		types, err := inferControlResultTypes(decoded.resultDescriptor, decoded.verbs)
		if err != nil {
			t.Fatal(err)
		}
		built, err := buildControlReplyDescriptor(request, types)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(built, answer) {
			t.Fatalf("%s generated descriptor differs from native reply", pair[1])
		}
	}
}

func TestNativeControlReplyValuePool(t *testing.T) {
	dir := os.Getenv("SAP_DIAG_CAPTURE_DIR")
	if dir == "" {
		t.Skip("set SAP_DIAG_CAPTURE_DIR for native A4H value-pool comparison")
	}
	for _, pair := range [][2]string{
		{"diag-study-009.bin", "diag-study-010.bin"},
		{"diag-study-013.bin", "diag-study-014.bin"},
		{"diag-study-076.bin", "diag-study-077.bin"},
		{"diag-study-098.bin", "diag-study-099.bin"},
		{"diag-study-128.bin", "diag-study-129.bin"},
	} {
		request := nativeControlTablePlain(t, nativeControlValue(t, filepath.Join(dir, pair[0]), 0), "VARS")
		answer := nativeControlTablePlain(t, nativeControlValue(t, filepath.Join(dir, pair[1]), 1), "VARS")
		if len(request) != len(answer) || len(request)%controlValueRecordBytes != 0 {
			t.Fatalf("%s/%s value-pool widths differ", pair[0], pair[1])
		}
		results := map[int][]byte{}
		for off := 0; off < len(request); off += controlValueRecordBytes {
			marker := strings.TrimSpace(string(request[off : off+32]))
			if strings.HasPrefix(marker, "_RESULT") {
				results[off/controlValueRecordBytes] = answer[off : off+controlValueRecordBytes]
			}
		}
		built, err := buildControlReplyValuePool(request, results)
		if err != nil {
			t.Fatalf("%s: %v", pair[1], err)
		}
		if !bytes.Equal(built, answer) {
			t.Fatalf("%s generated value-pool skeleton differs from native reply", pair[1])
		}
	}
}

func TestNativeControlHandleResults(t *testing.T) {
	dir := os.Getenv("SAP_DIAG_CAPTURE_DIR")
	if dir == "" {
		t.Skip("set SAP_DIAG_CAPTURE_DIR for native A4H handle comparison")
	}
	count := 0
	for _, pair := range [][2]string{
		{"diag-study-009.bin", "diag-study-010.bin"},
		{"diag-study-076.bin", "diag-study-077.bin"},
		{"diag-study-098.bin", "diag-study-099.bin"},
		{"diag-study-128.bin", "diag-study-129.bin"},
	} {
		request := nativeControlTablePlain(t, nativeControlValue(t, filepath.Join(dir, pair[0]), 0), "VARS")
		answer := nativeControlTablePlain(t, nativeControlValue(t, filepath.Join(dir, pair[1]), 1), "VARS")
		if len(request) != len(answer) || len(request)%controlValueRecordBytes != 0 {
			t.Fatalf("%s/%s value-pool widths differ", pair[0], pair[1])
		}
		for off := 0; off < len(request); off += controlValueRecordBytes {
			r := request[off : off+controlValueRecordBytes]
			a := answer[off : off+controlValueRecordBytes]
			if !strings.HasPrefix(strings.TrimSpace(string(r[:32])), "_RESULT") {
				continue
			}
			value := strings.TrimSpace(string(a[32:]))
			if !strings.HasPrefix(value, "000000000O") {
				continue
			}
			id, err := strconv.ParseUint(value[10:], 10, 64)
			if err != nil {
				t.Fatalf("%s invalid handle result at record %d", pair[1], off/controlValueRecordBytes)
			}
			built, err := buildControlHandleResultRecord(r, id)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(built, a) {
				t.Fatalf("%s generated handle differs at record %d", pair[1], off/controlValueRecordBytes)
			}
			count++
		}
	}
	if count == 0 {
		t.Fatal("native capture had no handle results to compare")
	}
}

func TestNativeFirstControlHandleLifecycle(t *testing.T) {
	dir := os.Getenv("SAP_DIAG_CAPTURE_DIR")
	if dir == "" {
		t.Skip("set SAP_DIAG_CAPTURE_DIR for native A4H handle lifecycle comparison")
	}
	request, err := decodeControlRequest(nativeControlValue(t, filepath.Join(dir, "diag-study-009.bin"), 0))
	if err != nil {
		t.Fatal(err)
	}
	state := newControlHandleState()
	results, err := state.executeControlHandles(request)
	if err != nil {
		t.Fatal(err)
	}
	answer := nativeControlTablePlain(t, nativeControlValue(t, filepath.Join(dir, "diag-study-010.bin"), 1), "VARS")
	observed := 0
	for off := 0; off < len(answer); off += controlValueRecordBytes {
		if !strings.HasPrefix(strings.TrimSpace(string(request.valuePool[off:off+32])), "_RESULT") {
			continue
		}
		value := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(string(answer[off+32:off+controlValueRecordBytes])), "000000000"))
		if strings.HasPrefix(value, "O") {
			observed++
			if _, ok := results[off/controlValueRecordBytes]; !ok {
				t.Fatalf("first-call handle result %d was not generated", off/controlValueRecordBytes)
			}
		}
	}
	if observed < 10 || len(results) != observed {
		t.Fatalf("generated %d first-call handles, native answer has %d", len(results), observed)
	}
	for index, id := range results {
		record := answer[index*controlValueRecordBytes : (index+1)*controlValueRecordBytes]
		got := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(string(record[32:])), "000000000"))
		if got != "O"+strconv.FormatUint(id, 10) {
			t.Fatalf("first-call handle result %d differs from executed verb sequence", index)
		}
	}
}

func TestNativeFirstControlScalarResults(t *testing.T) {
	dir := os.Getenv("SAP_DIAG_CAPTURE_DIR")
	if dir == "" {
		t.Skip("set SAP_DIAG_CAPTURE_DIR for native A4H scalar result comparison")
	}
	request, err := decodeControlRequest(nativeControlValue(t, filepath.Join(dir, "diag-study-009.bin"), 0))
	if err != nil {
		t.Fatal(err)
	}
	types, err := inferControlResultTypes(request.resultDescriptor, request.verbs)
	if err != nil {
		t.Fatal(err)
	}
	results, err := buildFirstA4HScalarResults(request, types)
	if err != nil {
		t.Fatal(err)
	}
	answer := nativeControlTablePlain(t, nativeControlValue(t, filepath.Join(dir, "diag-study-010.bin"), 1), "VARS")
	for index, generated := range results {
		observed := answer[index*controlValueRecordBytes : (index+1)*controlValueRecordBytes]
		if !bytes.Equal(generated, observed) {
			t.Fatalf("first-call scalar result at slot %d differs from native answer", index+1)
		}
	}
}

func TestNativeFirstControlExportXML(t *testing.T) {
	dir := os.Getenv("SAP_DIAG_CAPTURE_DIR")
	if dir == "" {
		t.Skip("set SAP_DIAG_CAPTURE_DIR for native A4H first EXPORT_XML comparison")
	}
	request, err := decodeControlRequest(nativeControlValue(t, filepath.Join(dir, "diag-study-009.bin"), 0))
	if err != nil {
		t.Fatal(err)
	}
	built, err := buildFirstA4HExportXML(request)
	if err != nil {
		t.Fatal(err)
	}
	observed, err := extractControlExportXML(nativeControlValue(t, filepath.Join(dir, "diag-study-010.bin"), 1))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(built, observed) {
		t.Fatalf("first A4H generated EXPORT_XML differs from native answer: generated %d bytes, observed %d", len(built), len(observed))
	}
}

func TestNativeSecondA4HControlReply(t *testing.T) {
	dir := os.Getenv("SAP_DIAG_CAPTURE_DIR")
	if dir == "" {
		t.Skip("set SAP_DIAG_CAPTURE_DIR for native A4H second control comparison")
	}
	requestValue := nativeControlValue(t, filepath.Join(dir, "diag-study-013.bin"), 0)
	answerValue := nativeControlValue(t, filepath.Join(dir, "diag-study-014.bin"), 1)
	request, err := decodeControlRequest(requestValue)
	if err != nil {
		t.Fatal(err)
	}
	params, err := buildSecondA4HInlineParams(requestValue)
	if err != nil {
		t.Fatal(err)
	}
	paramsAt, valuesAt := bytes.Index(answerValue, []byte("PARAMS")), bytes.Index(answerValue, []byte("VARS"))
	if paramsAt < 0 || valuesAt < paramsAt || !bytes.Equal(params, answerValue[paramsAt:valuesAt]) {
		t.Fatal("generated second inline PARAMS differs from the native answer")
	}
	values, err := buildSecondA4HValuePool(request)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(values, nativeControlTablePlain(t, answerValue, "VARS")) {
		t.Fatal("generated second VARS differs from the native answer")
	}
	compressed := nativeControlTableCompressed(t, answerValue, "VARS")
	built, err := buildSecondA4HReply(string(answerValue[45:60]), params, compressed, request.tables)
	if err != nil {
		t.Fatal(err)
	}
	native := append([]byte(nil), answerValue...)
	for i := len(native) - 12; i < len(native)-8; i++ {
		native[i] = 0
	}
	if !bytes.Equal(built, native) {
		t.Fatal("generated second RFC_TR.01 envelope differs from the native answer")
	}
}

func TestNativeThirdA4HControlReply(t *testing.T) {
	dir := os.Getenv("SAP_DIAG_CAPTURE_DIR")
	if dir == "" {
		t.Skip("set SAP_DIAG_CAPTURE_DIR for native A4H third control comparison")
	}
	req, err := decodeControlRequest(nativeControlValue(t, filepath.Join(dir, "diag-study-076.bin"), 0))
	if err != nil {
		t.Fatal(err)
	}
	answerWire := nativeControlValue(t, filepath.Join(dir, "diag-study-077.bin"), 1)
	state := newControlHandleState()
	first, err := decodeControlRequest(nativeControlValue(t, filepath.Join(dir, "diag-study-009.bin"), 0))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = state.executeControlHandles(first); err != nil {
		t.Fatal(err)
	}
	paramsPlain, valuesPlain, err := buildThirdA4HResults(req, state)
	if err != nil {
		t.Fatal(err)
	}
	if nativeParams := nativeControlTablePlain(t, answerWire, "PARAMS"); !bytes.Equal(paramsPlain, nativeParams) {
		t.Fatal("generated third PARAMS differs from the native answer")
	}
	if nativeValues := nativeControlTablePlain(t, answerWire, "VARS"); !bytes.Equal(valuesPlain, nativeValues) {
		for i := range valuesPlain {
			if valuesPlain[i] != nativeValues[i] {
				at := (i / controlValueRecordBytes) * controlValueRecordBytes
				t.Logf("third VARS first difference at slot %d offset %d generated marker=%q native marker=%q", i/controlValueRecordBytes+1, i%controlValueRecordBytes, string(bytes.TrimSpace(valuesPlain[at:at+32])), string(bytes.TrimSpace(nativeValues[at:at+32])))
				break
			}
		}
		t.Fatal("generated third VARS differs from the native answer")
	}
	xmlAt := bytes.Index(answerWire, []byte("<SVARS>"))
	xmlEnd := bytes.Index(answerWire, []byte("</SVARS>")) + len("</SVARS>")
	if xmlAt < 0 || xmlEnd < xmlAt {
		t.Fatal("third native answer has no SVARS XML")
	}
	built, err := buildThirdA4HReply(string(answerWire[45:60]), answerWire[xmlAt:xmlEnd],
		nativeControlTableCompressed(t, answerWire, "PARAMS"),
		nativeControlTableCompressed(t, answerWire, "VARS"), req.tables)
	if err != nil {
		t.Fatal(err)
	}
	native := append([]byte(nil), answerWire...)
	for i := len(native) - 12; i < len(native)-8; i++ {
		native[i] = 0
	}
	if !bytes.Equal(built, native) {
		t.Fatal("generated third RFC_TR.01 envelope differs from native with zero elapsed time")
	}
}

func TestNativeFourthControlHandleLifecycle(t *testing.T) {
	dir := os.Getenv("SAP_DIAG_CAPTURE_DIR")
	if dir == "" {
		t.Skip("set SAP_DIAG_CAPTURE_DIR for native A4H fourth handle comparison")
	}
	state := newControlHandleState()
	for _, file := range []string{"diag-study-009.bin", "diag-study-076.bin"} {
		request, err := decodeControlRequest(nativeControlValue(t, filepath.Join(dir, file), 0))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := state.executeControlHandles(request); err != nil {
			t.Fatal(err)
		}
	}
	request, err := decodeControlRequest(nativeControlValue(t, filepath.Join(dir, "diag-study-098.bin"), 0))
	if err != nil {
		t.Fatal(err)
	}
	results, err := state.executeControlHandles(request)
	if err != nil {
		t.Fatal(err)
	}
	answer := nativeControlTablePlain(t, nativeControlValue(t, filepath.Join(dir, "diag-study-099.bin"), 1), "VARS")
	observed := 0
	for off := 0; off < len(answer); off += controlValueRecordBytes {
		index := off / controlValueRecordBytes
		record := answer[off : off+controlValueRecordBytes]
		if !strings.HasPrefix(strings.TrimSpace(string(request.valuePool[off:off+32])), "_RESULT") {
			continue
		}
		value := strings.TrimSpace(string(record[32:]))
		if !strings.HasPrefix(value, "000000000O") {
			continue
		}
		observed++
		id, ok := results[index]
		if !ok || value != "000000000O"+strconv.FormatUint(id, 10) {
			t.Fatalf("fourth handle result slot %d differs from executed verb sequence", index+1)
		}
	}
	if len(results) != observed {
		t.Fatalf("fourth handle policy generated %d slots but native has %d", len(results), observed)
	}
}

func TestNativeFourthControlScalarResultsAndXML(t *testing.T) {
	dir := os.Getenv("SAP_DIAG_CAPTURE_DIR")
	if dir == "" {
		t.Skip("set SAP_DIAG_CAPTURE_DIR for native A4H fourth scalar and XML comparison")
	}
	request, err := decodeControlRequest(nativeControlValue(t, filepath.Join(dir, "diag-study-098.bin"), 0))
	if err != nil {
		t.Fatal(err)
	}
	types, err := inferControlResultTypes(request.resultDescriptor, request.verbs)
	if err != nil {
		t.Fatal(err)
	}
	scalars, err := buildFourthA4HScalarResults(request, types)
	if err != nil {
		t.Fatal(err)
	}
	answerValue := nativeControlValue(t, filepath.Join(dir, "diag-study-099.bin"), 1)
	answerPool := nativeControlTablePlain(t, answerValue, "VARS")
	for index, generated := range scalars {
		observed := answerPool[index*controlValueRecordBytes : (index+1)*controlValueRecordBytes]
		if !bytes.Equal(generated, observed) {
			t.Fatalf("fourth scalar result at VARS slot %d differs from native", index+1)
		}
	}
	xml, err := buildFourthA4HExportXML(request)
	if err != nil {
		t.Fatal(err)
	}
	observedXML, err := extractControlExportXML(answerValue)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(xml, observedXML) {
		t.Fatalf("fourth generated XML differs from native: %d versus %d bytes", len(xml), len(observedXML))
	}
	state := newControlHandleState()
	for _, file := range []string{"diag-study-009.bin", "diag-study-076.bin"} {
		prior, err := decodeControlRequest(nativeControlValue(t, filepath.Join(dir, file), 0))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := state.executeControlHandles(prior); err != nil {
			t.Fatal(err)
		}
	}
	handles, err := state.executeControlHandles(request)
	if err != nil {
		t.Fatal(err)
	}
	resultRecords := map[int][]byte{}
	for off := 0; off < len(request.valuePool); off += controlValueRecordBytes {
		index := off / controlValueRecordBytes
		record := request.valuePool[off : off+controlValueRecordBytes]
		if !strings.HasPrefix(strings.TrimSpace(string(record[:32])), "_RESULT") {
			continue
		}
		if id, ok := handles[index]; ok {
			resultRecords[index], err = buildControlHandleResultRecord(record, id)
			if err != nil {
				t.Fatal(err)
			}
		} else if scalar, ok := scalars[index]; ok {
			resultRecords[index] = scalar
		} else {
			t.Fatalf("fourth result at VARS slot %d is unmodeled", index+1)
		}
	}
	generatedPool, err := buildControlReplyValuePool(request.valuePool, resultRecords)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(generatedPool, answerPool) {
		t.Fatal("fully generated fourth VARS differs from native")
	}
}

func TestNativeSixthControlHandleLifecycle(t *testing.T) {
	dir := os.Getenv("SAP_DIAG_CAPTURE_DIR")
	if dir == "" {
		t.Skip("set SAP_DIAG_CAPTURE_DIR for native A4H sixth handle comparison")
	}
	state := newControlHandleState()
	for _, file := range []string{"diag-study-009.bin", "diag-study-076.bin", "diag-study-098.bin"} {
		request, err := decodeControlRequest(nativeControlValue(t, filepath.Join(dir, file), 0))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := state.executeControlHandles(request); err != nil {
			t.Fatal(err)
		}
	}
	request, err := decodeControlRequest(nativeControlValue(t, filepath.Join(dir, "diag-study-128.bin"), 0))
	if err != nil {
		t.Fatal(err)
	}
	results, err := state.executeControlHandles(request)
	if err != nil {
		t.Fatal(err)
	}
	answer := nativeControlTablePlain(t, nativeControlValue(t, filepath.Join(dir, "diag-study-129.bin"), 1), "VARS")
	observed := 0
	for off := 0; off < len(answer); off += controlValueRecordBytes {
		index := off / controlValueRecordBytes
		record := answer[off : off+controlValueRecordBytes]
		if !strings.HasPrefix(strings.TrimSpace(string(request.valuePool[off:off+32])), "_RESULT") {
			continue
		}
		value := strings.TrimSpace(string(record[32:]))
		if !strings.HasPrefix(value, "000000000O") {
			continue
		}
		observed++
		id, ok := results[index]
		if !ok || value != "000000000O"+strconv.FormatUint(id, 10) {
			t.Fatalf("sixth handle result slot %d differs from executed verb sequence: generated O%d, native %q", index+1, id, value)
		}
	}
	if len(results) != observed {
		t.Fatalf("sixth handle policy generated %d slots but native has %d", len(results), observed)
	}
}

func TestNativeSixthControlResults(t *testing.T) {
	dir := os.Getenv("SAP_DIAG_CAPTURE_DIR")
	if dir == "" {
		t.Skip("set SAP_DIAG_CAPTURE_DIR for native A4H sixth result comparison")
	}
	state := newControlHandleState()
	for _, file := range []string{"diag-study-009.bin", "diag-study-076.bin", "diag-study-098.bin"} {
		prior, err := decodeControlRequest(nativeControlValue(t, filepath.Join(dir, file), 0))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := state.executeControlHandles(prior); err != nil {
			t.Fatal(err)
		}
	}
	request, err := decodeControlRequest(nativeControlValue(t, filepath.Join(dir, "diag-study-128.bin"), 0))
	if err != nil {
		t.Fatal(err)
	}
	params, values, err := buildSixthA4HResults(request, state)
	if err != nil {
		t.Fatal(err)
	}
	answerValue := nativeControlValue(t, filepath.Join(dir, "diag-study-129.bin"), 1)
	if !bytes.Equal(params, nativeControlTablePlain(t, answerValue, "PARAMS")) ||
		!bytes.Equal(values, nativeControlTablePlain(t, answerValue, "VARS")) {
		t.Fatal("fully generated sixth result tables differ from native")
	}
}

func TestNativeSixthExportXML(t *testing.T) {
	dir := os.Getenv("SAP_DIAG_CAPTURE_DIR")
	if dir == "" {
		t.Skip("set SAP_DIAG_CAPTURE_DIR for native A4H sixth XML comparison")
	}
	frame, err := os.ReadFile(filepath.Join(dir, "diag-study-128.bin"))
	if err != nil {
		t.Fatal(err)
	}
	msg, err := diag.ParseMessage(frame, false)
	if err != nil {
		t.Fatal(err)
	}
	source, err := decodeReportSource(diag.ParseItems(msg.Body), "RSPARAM")
	if err != nil {
		t.Fatal(err)
	}
	request, err := decodeControlRequest(nativeControlValue(t, filepath.Join(dir, "diag-study-128.bin"), 0))
	if err != nil {
		t.Fatal(err)
	}
	built, err := buildSixthA4HExportXML(request, source.Source)
	if err != nil {
		t.Fatal(err)
	}
	observed, err := extractControlExportXML(nativeControlValue(t, filepath.Join(dir, "diag-study-129.bin"), 1))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(built, observed) {
		t.Fatalf("sixth XML differs from native: source lines=%d generated bytes=%d native bytes=%d", len(strings.Split(strings.TrimRight(source.Source, "\n"), "\n")), len(built), len(observed))
	}
}

func TestNativeControlReplyExceptionAndNoTableFrame(t *testing.T) {
	dir := os.Getenv("SAP_DIAG_CAPTURE_DIR")
	if dir == "" {
		t.Skip("set SAP_DIAG_CAPTURE_DIR for native A4H reply-envelope comparison")
	}
	for _, file := range []string{
		"diag-study-010.bin", "diag-study-014.bin", "diag-study-077.bin",
		"diag-study-099.bin", "diag-study-123.bin", "diag-study-129.bin",
	} {
		value := nativeControlValue(t, filepath.Join(dir, file), 1)
		exceptionAt := bytes.Index(value, []byte("EXCEPT_DESCRIPT"))
		if exceptionAt < 0 || exceptionAt+283 > len(value) {
			t.Fatalf("%s lacks the exception segment", file)
		}
		want := buildControlExceptionSegment(file == "diag-study-123.bin")
		if !bytes.Equal(value[exceptionAt:exceptionAt+len(want)], want) {
			t.Fatalf("%s exception segment differs from generated form", file)
		}
		if len(value) < 141 || len(value) < 60 {
			t.Fatalf("%s lacks the frontend identity block", file)
		}
		lead, err := buildControlReplyLeadIn(string(value[45:60]))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(value[:141], lead) {
			t.Fatalf("%s frontend identity block differs from generated form", file)
		}
	}
	path := filepath.Join(dir, "diag-study-123.bin")
	frame, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	msg, err := diag.ParseMessage(frame, false)
	if err != nil {
		t.Fatal(err)
	}
	items := diag.ParseItems(msg.Body)
	if len(items) != 4 || items[0].ID != 0x04 || items[0].SID != 0x26 || items[1].ID != 0x08 || items[1].SID != 0x01 {
		t.Fatal("unexpected native no-table answer item shape")
	}
	value := items[1].Value
	generated, err := buildControlNoTableFrame(items[0], string(value[45:60]))
	if err != nil {
		t.Fatal(err)
	}
	zeroed := append([]byte(nil), value...)
	for i := len(zeroed) - 12; i < len(zeroed)-8; i++ {
		zeroed[i] = 0 // frontend elapsed-time float, accepted as zero by A4H
	}
	items[1].Value = zeroed
	expected, err := diag.EncodeMessage(msg.Header, items, false)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(generated, expected) {
		t.Fatal("generated no-table DIAG frame differs from native reply with zero elapsed time")
	}
}

func nativeControlValue(t *testing.T, path string, sid byte) []byte {
	t.Helper()
	frame, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	msg, err := diag.ParseMessage(frame, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range diag.ParseItems(msg.Body) {
		if item.ID == 0x08 && item.SID == sid {
			return item.Value
		}
	}
	t.Fatalf("%s lacks RFC_TR.%02x", filepath.Base(path), sid)
	return nil
}

func TestNativeControlReplyTables(t *testing.T) {
	dir := os.Getenv("SAP_DIAG_CAPTURE_DIR")
	if dir == "" {
		t.Skip("set SAP_DIAG_CAPTURE_DIR for native A4H table comparison")
	}
	for _, pair := range [][2]string{
		{"diag-study-009.bin", "diag-study-010.bin"},
		{"diag-study-076.bin", "diag-study-077.bin"},
		{"diag-study-098.bin", "diag-study-099.bin"},
		{"diag-study-128.bin", "diag-study-129.bin"},
	} {
		request := nativeControlValue(t, filepath.Join(dir, pair[0]), 0)
		answer := nativeControlValue(t, filepath.Join(dir, pair[1]), 1)
		requestHeaders := map[string]controlTableHeader{}
		for _, h := range locateControlTableHeaders(request) {
			requestHeaders[h.name] = h
		}
		for _, name := range []string{"PARAMS", "VARS"} {
			var at, streamStart int
			found := false
			for pos := 0; pos < len(answer); {
				j := bytes.Index(answer[pos:], []byte(name))
				if j < 0 {
					break
				}
				at = pos + j
				streamStart = at + len(name) + 28
				if streamStart+8 <= len(answer) &&
					bytes.Equal(answer[streamStart+4:streamStart+7], []byte{0x12, 0x1f, 0x9d}) {
					found = true
					break
				}
				pos = at + len(name)
			}
			if !found {
				t.Fatalf("%s missing %s table", pair[1], name)
			}
			declared := int(binary.BigEndian.Uint32(answer[streamStart-4 : streamStart]))
			streams := alv.ExtractLZHStreams(answer[streamStart:])
			if len(streams) == 0 || declared < 13 || declared-5 > len(streams[0]) {
				t.Fatalf("%s invalid %s stream length", pair[1], name)
			}
			built, err := buildControlReplyTable(requestHeaders[name], streams[0][:declared-5])
			if err != nil {
				t.Fatal(err)
			}
			if at+len(built) > len(answer) || !bytes.Equal(built, answer[at:at+len(built)]) {
				t.Fatalf("%s generated %s table differs from native reply", pair[1], name)
			}
		}
	}
}

func TestNativeControlLZHEncoder(t *testing.T) {
	dir := os.Getenv("SAP_DIAG_CAPTURE_DIR")
	if dir == "" {
		t.Skip("set SAP_DIAG_CAPTURE_DIR for native A4H table recompression")
	}
	for _, tc := range []struct {
		request string
		answer  string
		name    string
		slack   int
	}{
		{"diag-study-009.bin", "diag-study-010.bin", "PARAMS", 0},
		{"diag-study-009.bin", "diag-study-010.bin", "VARS", 0},
		{"diag-study-013.bin", "diag-study-014.bin", "VARS", 0},
		{"diag-study-076.bin", "diag-study-077.bin", "PARAMS", 0},
		{"diag-study-076.bin", "diag-study-077.bin", "VARS", 0},
		{"diag-study-098.bin", "diag-study-099.bin", "PARAMS", 0},
		{"diag-study-098.bin", "diag-study-099.bin", "VARS", 2},
		{"diag-study-128.bin", "diag-study-129.bin", "PARAMS", 0},
		{"diag-study-128.bin", "diag-study-129.bin", "VARS", 0},
	} {
		value := nativeControlValue(t, filepath.Join(dir, tc.answer), 1)
		plain := nativeControlTablePlain(t, value, tc.name)
		encoded, err := compressControlLZH(plain)
		if err != nil {
			t.Fatalf("%s %s: %v", tc.answer, tc.name, err)
		}
		decoded, err := sapcompress.Decompress(encoded)
		if err != nil || !bytes.Equal(decoded, plain) {
			t.Fatalf("%s %s recompression differs", tc.answer, tc.name)
		}
		requestValue := nativeControlValue(t, filepath.Join(dir, tc.request), 0)
		var requestHeader controlTableHeader
		for _, header := range locateControlTableHeaders(requestValue) {
			if header.name == tc.name {
				requestHeader = header
			}
		}
		built, err := buildControlReplyTableFromPlain(requestHeader, plain, tc.slack)
		if err != nil {
			t.Fatalf("%s %s table: %v", tc.answer, tc.name, err)
		}
		streamStart := len(tc.name) + 28
		declared := int(binary.BigEndian.Uint32(built[streamStart-4 : streamStart]))
		streams := alv.ExtractLZHStreams(built[streamStart:])
		if len(streams) == 0 || declared-5 != len(encoded)+tc.slack {
			t.Fatalf("%s %s generated table length differs", tc.answer, tc.name)
		}
		decoded, err = sapcompress.Decompress(streams[0][:declared-5])
		if err != nil || !bytes.Equal(decoded, plain) {
			t.Fatalf("%s %s generated table differs", tc.answer, tc.name)
		}
	}
}

// Run with SAP_DIAG_CAPTURE_DIR pointing to locally extracted, sensitive A4H
// study frames. No capture data belongs in this repository or test output.
func TestNativeControlReplyFooter(t *testing.T) {
	dir := os.Getenv("SAP_DIAG_CAPTURE_DIR")
	if dir == "" {
		t.Skip("set SAP_DIAG_CAPTURE_DIR for native A4H footer comparison")
	}
	for _, tc := range []struct {
		file       string
		afterTable bool
	}{
		{"diag-study-010.bin", true},
		{"diag-study-014.bin", true},
		{"diag-study-077.bin", true},
		{"diag-study-099.bin", true},
		{"diag-study-123.bin", false},
		{"diag-study-129.bin", true},
	} {
		frame, err := os.ReadFile(filepath.Join(dir, tc.file))
		if err != nil {
			t.Fatalf("reading %s: %v", tc.file, err)
		}
		msg, err := diag.ParseMessage(frame, false)
		if err != nil {
			t.Fatalf("parsing %s: %v", tc.file, err)
		}
		var value []byte
		for _, item := range diag.ParseItems(msg.Body) {
			if item.ID == 0x08 && item.SID == 0x01 {
				value = item.Value
				break
			}
		}
		if len(value) < 57 {
			t.Fatalf("%s lacks RFC_TR.01 footer", tc.file)
		}
		got := append([]byte(nil), value[len(value)-57:]...)
		for i := 45; i < 49; i++ {
			got[i] = 0 // observed frontend elapsed-time field
		}
		if !bytes.Equal(got, buildControlReplyFooter(tc.afterTable)) {
			t.Fatalf("%s footer differs from generated form", tc.file)
		}
	}
}
