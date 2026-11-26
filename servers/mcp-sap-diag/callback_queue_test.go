package main

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"strings"
	"testing"
)

func callbackQueueTestRow(header string, sequence uint32) []byte {
	record := bytes.Repeat([]byte{' '}, callbackQueueRowBytes)
	copy(record[:callbackQueueHeaderBytes], header)
	binary.BigEndian.PutUint32(record[callbackQueueHeaderBytes:], sequence)
	return record
}

func TestCallbackQueueGroupsRowsAndLinksParameterURLs(t *testing.T) {
	firstURL := "SAPR3://11111111111111111111111111111111"
	secondURL := "SAPR3://22222222222222222222222222222222"
	first := callbackQueueTestRow("first opaque header", 1)
	second := callbackQueueTestRow("first opaque header", 2)
	third := callbackQueueTestRow("second opaque header", 1)
	// A URL crossing a physical row header must still be found in the joined payload.
	copy(first[callbackQueueRowBytes-20:], firstURL[:20])
	copy(second[callbackQueueHeaderBytes+callbackQueueSequenceBytes:], firstURL[20:])
	copy(third[callbackQueueHeaderBytes+callbackQueueSequenceBytes+40:], secondURL)
	queue := append(append(first, second...), third...)
	values := bytes.Repeat([]byte{' '}, 2*controlValueRecordBytes)
	copy(values[32:], "000000000 "+firstURL)
	copy(values[controlValueRecordBytes+32:], "000000000 "+secondURL)
	request := controlRequest{
		streams:      []controlStreamSummary{{Table: "RFC_QUEUE", Role: "rfc_queue"}},
		plainStreams: [][]byte{queue},
		verbs: []controlVerb{{Name: "SetDataFromUrl", ObjectID: "O1", Flag: 'C'},
			{Name: "SaveDataToUrl", ObjectID: "O2", Flag: 'C'}},
		resultDescriptor: []byte(fmt.Sprintf("%-44s%-44s", "1 12 #3 1", "2 12 #3 2")),
		valuePool:        values,
	}
	page, err := listCallbackQueueObjectsFromRequest(request, 0, 2)
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 2 || len(page.Objects) != 2 || page.HasMore ||
		page.Objects[0].RowCount != 2 || page.Objects[0].PayloadBytes != 2*callbackQueuePayloadBytes ||
		page.Objects[0].SAPR3Reference != firstURL || page.Objects[0].SAPR3ReferenceCount != 1 ||
		len(page.Objects[0].ReferencedBy) != 1 || page.Objects[0].ReferencedBy[0].Verb != "SetDataFromUrl" ||
		page.Objects[0].ReferencedBy[0].Parameter != "#3" ||
		page.Objects[1].SAPR3Reference != secondURL || page.Objects[1].ReferencedBy[0].Verb != "SaveDataToUrl" {
		t.Fatalf("queue framing or VARS link changed: %+v", page)
	}
	read, err := readCallbackQueueObjectFromRequest(request, 0, callbackQueuePayloadBytes-20, 40)
	if err != nil {
		t.Fatal(err)
	}
	joined, err := hex.DecodeString(read.Hex)
	if err != nil || !bytes.Equal(joined, []byte(firstURL)) {
		t.Fatalf("joined queue payload lost a URL across row headers: %x, %v", joined, err)
	}
	bad := request
	badQueue := append([]byte(nil), queue...)
	binary.BigEndian.PutUint32(badQueue[callbackQueueRowBytes+callbackQueueHeaderBytes:], 3)
	bad.plainStreams = [][]byte{badQueue}
	if _, err := listCallbackQueueObjectsFromRequest(bad, 0, 2); err == nil ||
		!strings.Contains(err.Error(), "nonconsecutive") {
		t.Fatalf("nonconsecutive queue row was accepted: %v", err)
	}
}
