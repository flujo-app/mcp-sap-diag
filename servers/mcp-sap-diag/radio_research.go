package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/oisee/open-diag-go/pkg/diag"
)

type radioArgs struct {
	Name string `json:"name" jsonschema:"ABAP field name of a visible radio button"`
}

// selectRadioResearch sends changed atoms for one radio group on the topmost
// dynpro. The experiment is limited to ordinary, unprotected radio controls.
func (s *liveSession) selectRadioResearch(ctx context.Context, args radioArgs) (screen, error) {
	return s.selectRadioWithExpected(ctx, args, "")
}

func (s *liveSession) selectRadioWithExpected(ctx context.Context, args radioArgs, expected string) (screen, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := checkExpectedRevision(s.state, expected); err != nil {
		return screen{}, err
	}
	if s.conn == nil || s.state.screen.ControlPending {
		return screen{}, errors.New("radio selection requires an open, non-pending DIAG dynpro")
	}
	if s.bulkOnly {
		return screen{}, errors.New("bulk transfer completed without a new dynpro; the previous radio is no longer actionable")
	}
	name := strings.ToUpper(strings.TrimSpace(args.Name))
	if name == "" {
		return screen{}, errors.New("radio field name is required")
	}
	if dynproFieldNameCounts(activeScreenItems(s.state.screenItems))[name] > 1 {
		return screen{}, fmt.Errorf("radio field %s repeats on the active dynpro; row-specific selection is not validated", name)
	}
	var group []diag.Atom
	found := false
	activeItems := activeScreenItems(s.state.screenItems)
	for i := len(activeItems) - 1; i >= 0; i-- {
		item := activeItems[i]
		if (item.Type != diag.ItemAPPL && item.Type != diag.ItemAPPL4) || item.ID != 0x09 || item.SID != 0x02 {
			continue
		}
		atoms, byName := diag.FieldIndex(item.Value)
		index, ok := byName[name]
		if !ok {
			continue
		}
		target := atoms[index]
		if target.EType != diag.AtomRadioButton || target.Attr&diag.AttrProtected != 0 {
			return screen{}, fmt.Errorf("field %s is not an editable radio button", name)
		}
		found = true
		for j, atom := range atoms {
			if atom.EType != diag.AtomRadioButton || atom.Area != target.Area ||
				atom.Block != target.Block || atom.Group != target.Group {
				continue
			}
			wanted := byte(' ')
			if j == index {
				wanted = 'X'
			}
			if atom.State == wanted {
				continue
			}
			atom.State = wanted
			atom.Flags[1] |= 0x01
			if wanted == 'X' {
				atom.Flags[1] |= 0x80
			} else {
				atom.Flags[1] &^= 0x80
			}
			atom.Text = "" // client radio atoms carry state, without the label
			atom.Rest = nil
			group = append(group, atom)
		}
		break
	}
	if !found {
		return screen{}, fmt.Errorf("radio field %s is not on the current dynpro", name)
	}
	if len(group) == 0 {
		return s.state.screen, nil
	}
	pai, err := s.state.buildPAIWithAction(group, "", -1)
	if err != nil {
		return screen{}, err
	}
	deadline := time.Now().Add(15 * time.Second)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	if err := s.conn.SetDeadline(deadline); err != nil {
		return screen{}, err
	}
	defer s.conn.SetDeadline(time.Time{})
	if err := writeNI(s.conn, pai); err != nil {
		s.conn.Close()
		s.conn = nil
		return screen{}, err
	}
	s.state.bulkItems = nil
	s.state.bulkBytes = 0
	s.state.bulkComplete = false
	current, err := s.readResponse(false)
	if err != nil {
		return screen{}, err
	}
	s.lastReplyProfile = ""
	s.pendingOrigin = pendingActionOrigin{}
	if current.ControlPending {
		s.pendingOrigin = pendingActionOrigin{Kind: "radio", RadioName: name}
	}
	return current, nil
}
