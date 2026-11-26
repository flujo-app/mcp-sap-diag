package main

import (
	"errors"
	"fmt"
	"strings"
)

// buildCreateA4HResults models the compact frontend object call observed
// immediately after SE38 Create. Its result is a new GUI object handle.
func buildCreateA4HResults(request controlRequest, handles *controlHandleState) ([]byte, []byte, error) {
	if handles == nil || (len(request.verbs) != 0 && (len(request.verbs) != 1 ||
		request.verbs[0].Name != "CreateObject")) ||
		len(request.resultDescriptor) != 3*controlDescriptorRecordBytes ||
		len(request.valuePool) != 4*controlValueRecordBytes {
		return nil, nil, errors.New("create control reply requires the observed three-parameter object call")
	}
	rows := make([]string, 3)
	for i := range rows {
		rows[i] = strings.Join(strings.Fields(string(request.resultDescriptor[i*controlDescriptorRecordBytes:(i+1)*controlDescriptorRecordBytes])), " ")
	}
	if rows[0] != "1 12 #1 2" || rows[1] != "1 3 #2 3" || rows[2] != "1 12 _RESULT 4" {
		return nil, nil, fmt.Errorf("create control descriptors are not the observed object call")
	}
	if _, err := controlHandleFromValue(request.valuePool[:controlValueRecordBytes]); err != nil {
		return nil, nil, err
	}
	value := func(index int) string {
		record := request.valuePool[index*controlValueRecordBytes : (index+1)*controlValueRecordBytes]
		return strings.TrimSpace(string(record[32:]))
	}
	if value(1) != "000000000 {83658045-6571-3232-7082-797884697868}" ||
		value(2) != "000000000 1033" {
		return nil, nil, errors.New("create control object identifier or locale differs from the observed A4H call")
	}
	params, err := buildControlReplyDescriptor(request.resultDescriptor, map[int]int{2: 9})
	if err != nil {
		return nil, nil, err
	}
	result, err := buildControlHandleResultRecord(request.valuePool[3*controlValueRecordBytes:], handles.allocate())
	if err != nil {
		return nil, nil, err
	}
	values, err := buildControlReplyValuePool(request.valuePool, map[int][]byte{3: result})
	return params, values, err
}

// buildCompactObjectInlineParams encodes the three-descriptor OLE object call
// as the inline PARAMS result seen in the native GUI answer. Only its result
// row is transmitted; the two input rows become one-byte blanks.
func buildCompactObjectInlineParams(params []byte) ([]byte, error) {
	if len(params) != 3*controlDescriptorRecordBytes ||
		strings.TrimSpace(string(params[:2*controlDescriptorRecordBytes])) != "" ||
		!strings.Contains(string(params[2*controlDescriptorRecordBytes:]), "_RESULT") {
		return nil, errors.New("compact object reply needs two blank rows and one result descriptor")
	}
	out := []byte("PARAMS")
	out = append(out, 3, 1, 3, 2, 0, 8, 0, 0, 0, 44, 0, 0, 0, 3)
	for i := 0; i < 3; i++ {
		marker := []byte{3, 4, 3, 4, 0, 1}
		if i == 0 {
			marker[1] = 2
		}
		if i == 2 {
			marker[5] = 44
		}
		out = append(out, marker...)
		if i == 2 {
			out = append(out, params[2*controlDescriptorRecordBytes:]...)
		} else {
			out = append(out, ' ')
		}
	}
	out = append(out, 3, 4, 3, 1, 0, 4)
	return out, nil
}
