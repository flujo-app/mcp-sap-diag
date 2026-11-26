package main

import (
	"bytes"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// buildControlScalarResultRecord writes one observed A4H scalar VARS result.
// The caller is responsible for choosing a value with the frontend semantics
// required by the verb; this function only writes the fixed-width record.
func buildControlScalarResultRecord(request []byte, value string) ([]byte, error) {
	if len(request) != controlValueRecordBytes ||
		!strings.HasPrefix(strings.TrimSpace(string(request[:32])), "_RESULT") ||
		len(value) == 0 || len(value) > controlValueRecordBytes-32-10 {
		return nil, errors.New("scalar result needs a result record and a nonempty value within the VARS width")
	}
	for _, c := range []byte(value) {
		if c < 0x20 || c > 0x7e {
			return nil, errors.New("Control Framework scalar result must be printable ASCII")
		}
	}
	out := bytes.Repeat([]byte{' '}, controlValueRecordBytes)
	copy(out[:32], request[:32])
	copy(out[32:], "000000000 "+value)
	return out, nil
}

// Type-8 frontend strings change the outgoing VARS marker to _SRESULT while
// keeping the same fixed-width scalar payload convention.
func buildControlStringResultRecord(request []byte, value string) ([]byte, error) {
	out, err := buildControlScalarResultRecord(request, value)
	if err != nil {
		return nil, err
	}
	copy(out[:32], bytes.Repeat([]byte{' '}, 32))
	copy(out[:], "_SRESULT")
	return out, nil
}

// The first A4H GUI 7.40 result table returns three distinct scalar slots.
// These values describe the virtual frontend chosen for this research path;
// they are not inferred as universal SAP GUI behavior. The descriptor may
// refer several verbs to the same slot, with the final verb's value retained.
var firstA4HScalarByVerb = map[string]string{
	"SetGrid":        "-100",
	"AddControl":     "-100",
	"GetContainer":   "201596",
	"SetColumnWidth": "0",
}

func buildFirstA4HScalarResults(request controlRequest, resultTypes map[int]int) (map[int][]byte, error) {
	if len(request.verbs) != 152 || len(request.valuePool) != 257*controlValueRecordBytes ||
		len(request.resultDescriptor) != 285*controlDescriptorRecordBytes {
		return nil, errors.New("first A4H scalar policy requires the observed 152-verb result layout")
	}
	results := map[int][]byte{}
	for off := 0; off < len(request.resultDescriptor); off += controlDescriptorRecordBytes {
		index := off / controlDescriptorRecordBytes
		typeID, ok := resultTypes[index]
		if !ok || typeID == 9 {
			continue
		}
		fields := strings.Fields(string(request.resultDescriptor[off : off+controlDescriptorRecordBytes]))
		if len(fields) < 4 || !strings.HasPrefix(fields[2], "_RESULT") {
			return nil, fmt.Errorf("scalar result descriptor %d is malformed", index)
		}
		group, groupErr := strconv.Atoi(fields[0])
		pointer, pointerErr := strconv.Atoi(fields[3])
		if groupErr != nil || pointerErr != nil || group < 1 || group > len(request.verbs) ||
			pointer < 1 || pointer > 257 {
			return nil, fmt.Errorf("scalar result descriptor %d has an invalid group or value pointer", index)
		}
		name := request.verbs[group-1].Name
		value, known := firstA4HScalarByVerb[name]
		if !known {
			return nil, fmt.Errorf("first A4H scalar result for verb %q is not modeled", name)
		}
		record := request.valuePool[(pointer-1)*controlValueRecordBytes : pointer*controlValueRecordBytes]
		result, err := buildControlScalarResultRecord(record, value)
		if err != nil {
			return nil, err
		}
		results[pointer-1] = result
	}
	if len(results) != 3 {
		return nil, fmt.Errorf("first A4H scalar policy produced %d distinct slots instead of three", len(results))
	}
	return results, nil
}

// These values model the observed GUI 7.40 Signature theme and Tahoma editor
// font. Color results follow the order of the server's BackColor, ForeColor,
// and Color requests, rather than being copied from a native answer.
var fourthA4HColors = map[string][]string{
	"BackColor": {"16183786", "15657669", "16777215", "12582399", "14934988", "12712390", "9214207", "13166072", "16183786", "16049574", "15720404", "4454655", "15385506", "9427092", "5793791", "7453693"},
	"ForeColor": {"8666368", "15066597", "9997132", "6710886", "5735814", "6699043", "2843648", "262325", "3110577"},
	"Color":     {"16183786", "16051166", "16777215"},
}

func buildFourthA4HScalarResults(request controlRequest, resultTypes map[int]int) (map[int][]byte, error) {
	if len(request.verbs) != 65 || len(request.valuePool) != 164*controlValueRecordBytes ||
		len(request.resultDescriptor) != 143*controlDescriptorRecordBytes {
		return nil, errors.New("fourth A4H scalar policy requires the observed 65-verb editor layout")
	}
	counts := map[string]int{}
	results := map[int][]byte{}
	for off := 0; off < len(request.resultDescriptor); off += controlDescriptorRecordBytes {
		index := off / controlDescriptorRecordBytes
		typeID, ok := resultTypes[index]
		if !ok || typeID == 9 {
			continue
		}
		fields := strings.Fields(string(request.resultDescriptor[off : off+controlDescriptorRecordBytes]))
		if len(fields) < 4 || !strings.HasPrefix(fields[2], "_RESULT") {
			return nil, fmt.Errorf("fourth A4H scalar descriptor %d is malformed", index)
		}
		group, groupErr := strconv.Atoi(fields[0])
		pointer, pointerErr := strconv.Atoi(fields[3])
		if groupErr != nil || pointerErr != nil || group < 1 || group > len(request.verbs) ||
			pointer < 1 || pointer > 164 {
			return nil, fmt.Errorf("fourth A4H scalar descriptor %d has an invalid pointer", index)
		}
		name := request.verbs[group-1].Name
		var value string
		switch name {
		case "ThemeName":
			value = "Signature"
		case "FontSize":
			value = "90000"
		case "FontName":
			value = "Tahoma"
		default:
			palette, found := fourthA4HColors[name]
			if !found || counts[name] >= len(palette) {
				return nil, fmt.Errorf("fourth A4H scalar result for %q is not modeled", name)
			}
			value = palette[counts[name]]
			counts[name]++
		}
		record := request.valuePool[(pointer-1)*controlValueRecordBytes : pointer*controlValueRecordBytes]
		result, err := buildControlScalarResultRecord(record, value)
		if err != nil {
			return nil, err
		}
		results[pointer-1] = result
	}
	for name, palette := range fourthA4HColors {
		if counts[name] != len(palette) {
			return nil, fmt.Errorf("fourth A4H scalar policy saw %d %s colors instead of %d", counts[name], name, len(palette))
		}
	}
	return results, nil
}
