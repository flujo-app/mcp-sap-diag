package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/oisee/open-diag-go/pkg/diag"
)

type menuItemArgs struct {
	Menu string `json:"menu" jsonschema:"Exact visible menu title"`
	Item string `json:"item" jsonschema:"Exact visible item text within that menu"`
}

func buildMenuPathPAI(state dialogState, path [4]byte) ([]byte, error) {
	if path[0] == 0 || path[1] == 0 || (path[3] != 0 && path[2] == 0) {
		return nil, errors.New("menu path has an invalid position")
	}
	pai, err := state.buildPAIWithAction(nil, "", -4)
	if err != nil {
		return nil, err
	}
	parsed, err := diag.ParseMessage(pai, false)
	if err != nil {
		return nil, err
	}
	items := diag.ParseItems(parsed.Body)
	for i := range items {
		if items[i].Type == diag.ItemSES && len(items[i].Value) == 16 {
			copy(items[i].Value[1:5], path[:])
			return diag.EncodeMessage(parsed.Header, items, false)
		}
	}
	return nil, errors.New("menu PAI has no session item")
}

// selectMenuItemResearch emits the SAP GUI menu-selection PAI observed for
// Program > Activate. The menu number and one-based item position come from
// the live MNUENTRY state, including separator positions.
func (s *liveSession) selectMenuItemResearch(ctx context.Context, args menuItemArgs) (screen, error) {
	return s.selectMenuItemWithExpected(ctx, args, "")
}

func (s *liveSession) selectMenuItemWithExpected(ctx context.Context, args menuItemArgs, expected string) (screen, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := checkExpectedRevision(s.state, expected); err != nil {
		return screen{}, err
	}
	if s.conn == nil {
		return screen{}, errors.New("no DIAG session is open")
	}
	if s.state.screen.ControlPending {
		return screen{}, errors.New("a Control Framework request is pending")
	}
	if s.bulkOnly {
		return screen{}, errors.New("bulk transfer completed without a new dynpro; the previous menu is no longer actionable")
	}
	menuTitle := strings.TrimSpace(args.Menu)
	itemTitle := strings.TrimSpace(args.Item)
	if menuTitle == "" || itemTitle == "" {
		return screen{}, errors.New("menu and item titles are required")
	}
	var menuNumber, itemPosition int
	menuItems := s.state.screenItems
	if expected != "" {
		menuItems = activeScreenItems(menuItems)
	}
	for _, menu := range diag.ParseMenus(menuItems) {
		if menu.Title != menuTitle {
			continue
		}
		for i, item := range menu.Items {
			if item.Text == itemTitle && !item.Separator && !item.HasSub {
				if itemPosition != 0 {
					return screen{}, fmt.Errorf("menu item %q is ambiguous", itemTitle)
				}
				menuNumber, itemPosition = menu.Num, i+1
			}
		}
	}
	if menuNumber <= 0 || menuNumber > 255 || itemPosition <= 0 || itemPosition > 255 {
		return screen{}, fmt.Errorf("menu item %q > %q is not advertised on this screen", menuTitle, itemTitle)
	}
	return s.sendMenuPathLocked(ctx, [4]byte{byte(menuNumber), byte(itemPosition)},
		menuTitle, itemTitle)
}

// Select a nested menu leaf from the repeated MNUENTRY.02 position bytes.
// The generic inventory offers click only for an enabled, unambiguous leaf.
func (s *liveSession) selectMenuTreeEntryWithExpected(ctx context.Context, args uiControlIDArgs) (screen, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conn == nil {
		return screen{}, errors.New("no DIAG session is open")
	}
	if s.state.screen.ControlPending || s.bulkOnly {
		return screen{}, errors.New("a menu-tree event cannot be sent while a callback or bulk-only result is active")
	}
	snapshot, err := s.controlsFromCurrentLocked()
	if err != nil {
		return screen{}, err
	}
	control, err := lookupUIControl(snapshot, args, "click")
	if err != nil {
		return screen{}, err
	}
	if control.Source != "menu_tree" || control.ParentID == "" ||
		len(control.MenuPath) < 3 || len(control.MenuPath) > 4 || snapshot.DialogLayers > 1 {
		return screen{}, errors.New("menu-tree entry has no unambiguous active position path")
	}
	var path [4]byte
	for i, position := range control.MenuPath {
		if position <= 0 || position > 255 {
			return screen{}, errors.New("menu-tree position is outside the DIAG byte range")
		}
		path[i] = byte(position)
	}
	chunks, err := wireRegionChunks(s.state, control.WireSource)
	if err != nil {
		return screen{}, err
	}
	var wire []byte
	for _, chunk := range chunks {
		wire = append(wire, chunk...)
	}
	if control.WireOffset < 0 || control.WireBytes < 20 ||
		control.WireOffset+control.WireBytes > len(wire) {
		return screen{}, errors.New("menu-tree entry has no current wire span")
	}
	record := wire[control.WireOffset : control.WireOffset+control.WireBytes]
	observed, valid := observedMenuPath(record)
	if !valid || observed != path || record[6]&0x02 == 0 || record[6]&0x04 != 0 {
		return screen{}, errors.New("menu-tree entry is not an observed enabled leaf")
	}
	return s.sendMenuPathLocked(ctx, path, control.Menu, control.Item)
}

func (s *liveSession) sendMenuPathLocked(ctx context.Context, path [4]byte,
	menuTitle, itemTitle string) (screen, error) {
	pai, err := buildMenuPathPAI(s.state, path)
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
	s.state.bulkItems = nil
	s.state.bulkBytes = 0
	s.state.bulkComplete = false
	if err := writeNI(s.conn, pai); err != nil {
		s.conn.Close()
		s.conn = nil
		return screen{}, err
	}
	current, err := s.readResponse(false)
	if err != nil {
		return screen{}, err
	}
	s.lastReplyProfile = ""
	s.pendingOrigin = pendingActionOrigin{}
	if current.ControlPending {
		s.pendingOrigin = pendingActionOrigin{Kind: "menu", Menu: menuTitle, Item: itemTitle}
	}
	return current, nil
}
