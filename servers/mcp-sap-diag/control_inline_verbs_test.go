package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"testing"
)

func TestParseInlineControlVerbs(t *testing.T) {
	value := []byte("other table VERBS inside text")
	value = append(value, []byte("VERBS")...)
	value = append(value, 3, 1, 3, 2, 0, 8, 0, 0, 0, 53)
	value = binary.BigEndian.AppendUint32(value, 2)
	for i, entry := range []struct{ object, name string }{
		{"1", "CreateObject"}, {"4", "GetGuiFeatures"},
	} {
		marker := []byte{3, 4, 3, 4, 0, 53}
		if i == 0 {
			marker[1] = 2
		}
		value = append(value, marker...)
		value = append(value, []byte(fmt.Sprintf("%-10s%-42sG", entry.object, entry.name))...)
	}
	value = append(value, 3, 4, 2, 19, 0, 4)
	verbs := parseInlineControlVerbs(value)
	if len(verbs) != 2 || verbs[0].Name != "CreateObject" ||
		verbs[1].Name != "GetGuiFeatures" || verbs[1].ObjectID != "4" {
		t.Fatalf("inline verbs = %+v", verbs)
	}
	request, err := decodeControlRequest(value)
	if err != nil || len(request.verbs) != 2 {
		t.Fatalf("decoded inline verbs = %+v, %v", request.verbs, err)
	}
	bad := bytes.Clone(value)
	bad[len(bad)-1] = 0
	if verbs := parseInlineControlVerbs(bad); len(verbs) != 0 {
		t.Fatalf("malformed inline terminator was accepted: %+v", verbs)
	}
}
