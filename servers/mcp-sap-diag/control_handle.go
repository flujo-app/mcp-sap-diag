package main

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// controlHandleState is the frontend's small OLE-handle registry. The native
// first A4H call allocates increasing O<n> values and reuses the lowest value
// released by FreeObject. Other releases and object kinds need validation.
type controlHandleState struct {
	next     uint64
	released map[uint64]bool
}

func newControlHandleState() *controlHandleState {
	return &controlHandleState{next: 1, released: map[uint64]bool{}}
}

func (s *controlHandleState) clone() *controlHandleState {
	if s == nil {
		return nil
	}
	copyState := &controlHandleState{next: s.next, released: make(map[uint64]bool, len(s.released))}
	for id, released := range s.released {
		copyState.released[id] = released
	}
	return copyState
}

func (s *controlHandleState) allocate() uint64 {
	for id := uint64(1); id < s.next; id++ {
		if s.released[id] {
			delete(s.released, id)
			return id
		}
	}
	id := s.next
	s.next++
	return id
}

func (s *controlHandleState) release(id uint64) error {
	if id == 0 || id >= s.next || s.released[id] {
		return fmt.Errorf("Control Framework tried to free an unknown handle")
	}
	s.released[id] = true
	return nil
}

// controlHandleFromValue reads a pre-existing frontend handle from one VARS
// record. FreeObject usually refers to an earlier result slot in the same
// call; this also covers a handle supplied by the server from a prior call.
func controlHandleFromValue(record []byte) (uint64, error) {
	if len(record) != controlValueRecordBytes {
		return 0, errors.New("Control Framework handle input has an invalid record width")
	}
	value := strings.TrimSpace(string(record[32:]))
	value = strings.TrimSpace(strings.TrimPrefix(value, "000000000"))
	if !strings.HasPrefix(value, "O") {
		return 0, errors.New("Control Framework handle input is not an OLE handle")
	}
	value = strings.TrimSuffix(value[1:], "-")
	id, err := strconv.ParseUint(value, 10, 64)
	if err != nil || id == 0 {
		return 0, errors.New("Control Framework handle input is malformed")
	}
	return id, nil
}

// Some FreeObject calls carry the same handle number without the O prefix.
// The sixth A4H call frees 12 in this form and then reuses O12.
func controlNumericReference(record []byte) (uint64, bool) {
	if len(record) != controlValueRecordBytes {
		return 0, false
	}
	value := strings.TrimSpace(string(record[32:]))
	if !strings.HasPrefix(value, "000000000 ") {
		return 0, false
	}
	id, err := strconv.ParseUint(strings.TrimSpace(strings.TrimPrefix(value, "000000000 ")), 10, 64)
	return id, err == nil && id > 0
}

// executeControlHandles walks the actual verb order, resolves each group's
// _RESULT and FreeObject #1 pointers through PARAMS, and returns the final
// O<n> value for every handle-bearing VARS result slot. A freed result value
// remains in the outgoing table even when the handle number is reused later.
func (s *controlHandleState) executeControlHandles(request controlRequest) (map[int]uint64, error) {
	if len(request.resultDescriptor) == 0 || len(request.resultDescriptor)%controlDescriptorRecordBytes != 0 ||
		len(request.valuePool) == 0 || len(request.valuePool)%controlValueRecordBytes != 0 ||
		len(request.verbs) == 0 {
		return nil, errors.New("Control Framework handle execution needs complete fixed-width request tables")
	}
	valueCount := len(request.valuePool) / controlValueRecordBytes
	resultSlot := map[int]int{}
	freeInputSlot := map[int]int{}
	for off := 0; off < len(request.resultDescriptor); off += controlDescriptorRecordBytes {
		fields := strings.Fields(string(request.resultDescriptor[off : off+controlDescriptorRecordBytes]))
		if len(fields) < 4 {
			continue
		}
		group, groupErr := strconv.Atoi(fields[0])
		pointer, pointerErr := strconv.Atoi(fields[3])
		if groupErr != nil || pointerErr != nil || group < 1 || group > len(request.verbs) ||
			pointer < 1 || pointer > valueCount {
			return nil, fmt.Errorf("Control Framework descriptor record %d has an invalid group or value pointer", off/controlDescriptorRecordBytes)
		}
		switch {
		case strings.HasPrefix(fields[2], "_RESULT"):
			resultSlot[group] = pointer - 1
		case fields[2] == "#1" && request.verbs[group-1].Name == "FreeObject":
			freeInputSlot[group] = pointer - 1
		}
	}
	activeSlot := map[int]uint64{}
	results := map[int]uint64{}
	for index, verb := range request.verbs {
		group := index + 1
		if verb.Name == "FreeObject" {
			pointer, ok := freeInputSlot[group]
			if !ok {
				return nil, fmt.Errorf("FreeObject group %d lacks its #1 handle pointer", group)
			}
			id, ok := activeSlot[pointer]
			if ok {
				delete(activeSlot, pointer)
			} else {
				var err error
				record := request.valuePool[pointer*controlValueRecordBytes : (pointer+1)*controlValueRecordBytes]
				id, err = controlHandleFromValue(record)
				if err != nil {
					var numeric bool
					id, numeric = controlNumericReference(record)
					if !numeric {
						return nil, fmt.Errorf("FreeObject group %d: %w", group, err)
					}
				}
			}
			if err := s.release(id); err != nil {
				return nil, fmt.Errorf("FreeObject group %d: %w", group, err)
			}
			continue
		}
		if observedControlResultTypes[verb.Name] != 9 {
			continue
		}
		pointer, ok := resultSlot[group]
		if !ok {
			continue
		}
		id := s.allocate()
		activeSlot[pointer] = id
		results[pointer] = id
	}
	return results, nil
}
