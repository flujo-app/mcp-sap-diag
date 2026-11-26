// mcp-sap-diag is an experimental, headless SAP GUI DIAG client.
// It currently exposes experimental retained DIAG sessions and dialog actions.
package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/oisee/open-diag-go/pkg/diag"
)

const maxFrame = 16 << 20

type screenField struct {
	Name      string `json:"name,omitempty"`
	Type      string `json:"type"`
	Row       int    `json:"row"`
	Column    int    `json:"column"`
	Text      string `json:"text,omitempty"`
	Protected bool   `json:"protected,omitempty"`
	Invisible bool   `json:"invisible,omitempty"`
}

type screen struct {
	Address        string        `json:"address"`
	Title          string        `json:"title,omitempty"`
	Fields         []screenField `json:"fields"`
	Menus          []diag.Menu   `json:"menus,omitempty"`
	ClassicList    bool          `json:"classic_list,omitempty"`
	ListRuns       int           `json:"list_runs,omitempty"`
	ListLines      int           `json:"list_lines,omitempty"`
	FrameCount     int           `json:"frame_count"`
	Diagnostic     string        `json:"diagnostic,omitempty"`
	ControlPending bool          `json:"control_pending,omitempty"`
	ControlBytes   int           `json:"control_item_bytes,omitempty"`
	BulkBytes      int           `json:"bulk_item_bytes,omitempty"`
	Incomplete     bool          `json:"incomplete,omitempty"`
	Limitations    []string      `json:"limitations,omitempty"`
}

// readNI limits peer-controlled lengths before allocating. A deadline bounds
// both the length read and body read when the dispatcher does not answer.
func readNI(conn net.Conn) ([]byte, error) {
	var h [4]byte
	if _, err := io.ReadFull(conn, h[:]); err != nil {
		return nil, err
	}
	n := binary.BigEndian.Uint32(h[:])
	if n == 0 || n > maxFrame {
		return nil, fmt.Errorf("NI frame length %d outside supported range", n)
	}
	p := make([]byte, n)
	_, err := io.ReadFull(conn, p)
	return p, err
}

func writeNI(conn net.Conn, p []byte) error {
	if len(p) > maxFrame {
		return fmt.Errorf("NI frame too large: %d", len(p))
	}
	var h [4]byte
	binary.BigEndian.PutUint32(h[:], uint32(len(p)))
	for _, chunk := range [][]byte{h[:], p} {
		for len(chunk) > 0 {
			n, err := conn.Write(chunk)
			if err != nil {
				return err
			}
			if n == 0 {
				return io.ErrShortWrite
			}
			chunk = chunk[n:]
		}
	}
	return nil
}

func decodeScreen(items []diag.Item) (screen, bool, error) {
	out := screen{Fields: []screenField{}}
	out.Menus = diag.ParseMenus(items)
	var atomGroups [][]diag.Atom
	hasDynpro := false
	for _, it := range items {
		if it.Type == diag.ItemAPPL && it.ID == 0x05 && it.SID == 0x01 {
			hasDynpro = true
		}
		if it.Type == diag.ItemAPPL && it.ID == 0x0c && it.SID == 0x0a {
			out.Title = strings.Trim(string(it.Value), " \x00")
		}
		if it.Type == diag.ItemAPPL4 && it.ID == 0x09 && it.SID == 0x02 {
			parsed, err := diag.ParseDyntAtoms(it.Value)
			if err != nil {
				out.Incomplete = true
				out.Limitations = append(out.Limitations,
					fmt.Sprintf("DYNT_ATOM group %d is partial: %v", len(atomGroups), err))
			}
			atomGroups = append(atomGroups, parsed)
		}
	}
	if len(atomGroups) == 0 && !hasDynpro {
		segments := classicListSegments(items)
		if len(segments) == 0 {
			return out, false, nil
		}
		out.ClassicList = true
		out.ListRuns = len(segments)
		out.ListLines = len(diag.GroupListLines(segments))
		return out, true, nil
	}
	origins := diag.AreaOrigins(items)
	for _, group := range atomGroups {
		lastField := -1
		for _, a := range diag.OffsetAtomsByArea(group, origins) {
			if a.EType == diag.AtomFieldName {
				if lastField >= 0 {
					out.Fields[lastField].Name = a.Value()
					lastField = -1
				}
				continue
			}
			if a.EType == diag.AtomXMLProperty {
				continue // may contain machine/session metadata
			}
			attr := a.Attr
			typeName := a.TypeName()
			if a.EType == 0x7e && len(a.Rest) > 0 {
				attr = a.Rest[0]
				typeName = "dropdown"
			}
			field := screenField{Type: typeName, Row: a.Row, Column: a.Col,
				Protected: attr&diag.AttrProtected != 0,
				Invisible: attr&diag.AttrInvisible != 0}
			if !field.Invisible {
				field.Text = a.Value()
			}
			out.Fields = append(out.Fields, field)
			if a.EType == 0x7e || a.EType == diag.AtomInputField || a.EType == diag.AtomOutputField ||
				a.EType == diag.AtomCheckbox || a.EType == diag.AtomRadioButton {
				lastField = len(out.Fields) - 1
			} else {
				lastField = -1
			}
		}
	}
	return out, true, nil
}

type dialogState struct {
	screen          screen
	screenItems     []diag.Item
	recentItems     []diag.Item
	stat            byte
	frontendSession [2]byte
	bulkItems       [][]byte
	bulkBytes       int
	bulkComplete    bool
}

func connect(ctx context.Context, addr string) (net.Conn, dialogState, error) {
	var out dialogState
	out.screen.Address = addr
	for out.frontendSession == [2]byte{} {
		if _, err := rand.Read(out.frontendSession[:]); err != nil {
			return nil, out, fmt.Errorf("generating frontend session suffix: %w", err)
		}
	}
	dialer := net.Dialer{Timeout: 5 * time.Second}
	conn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, out, err
	}
	ok := false
	defer func() {
		if !ok {
			conn.Close()
		}
	}()
	deadline := time.Now().Add(15 * time.Second)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	if err := conn.SetDeadline(deadline); err != nil {
		return nil, out, err
	}
	hello, err := buildGUI740Hello("", "EN")
	if err != nil {
		return nil, out, fmt.Errorf("building DIAG hello: %w", err)
	}
	if err := writeNI(conn, hello); err != nil {
		return nil, out, fmt.Errorf("DIAG hello: %w", err)
	}
	for frames := 1; frames <= 32; frames++ {
		p, err := readNI(conn)
		if err != nil {
			return nil, out, fmt.Errorf("DIAG response after %d frames: %w", frames-1, err)
		}
		if control, ok := diag.NIControl(p); ok {
			if control == "NI_PING" {
				if err := writeNI(conn, []byte("NI_PONG\x00")); err != nil {
					return nil, out, err
				}
			}
			continue
		}
		msg, err := diag.ParseMessage(p, false)
		if err != nil {
			return nil, out, fmt.Errorf("parsing DIAG frame: %w", err)
		}
		s, drawn, err := decodeScreen(diag.ParseItems(msg.Body))
		if err != nil {
			return nil, out, err
		}
		if drawn {
			s.Address = addr
			s.FrameCount = frames
			if err := conn.SetDeadline(time.Time{}); err != nil {
				return nil, out, err
			}
			out.screen = s
			out.screenItems = diag.ParseItems(msg.Body)
			out.recentItems = out.screenItems
			out.stat = msg.Header.ModeStat
			ok = true
			return conn, out, nil
		}
	}
	return nil, out, errors.New("no dynpro screen in first 32 DIAG frames")
}

func probe(ctx context.Context, addr string) (screen, error) {
	conn, state, err := connect(ctx, addr)
	if err != nil {
		return state.screen, err
	}
	defer conn.Close()
	return state.screen, nil
}

type probeArgs struct{}

// One stdio MCP process owns one live DIAG connection. Later dialog actions
// must use the same socket and server-issued session state.
type pendingActionOrigin struct {
	Kind            string
	OKCode          string
	Function        int
	Menu            string
	Item            string
	ProgramField    bool
	ClassicListBack bool
	RadioName       string
}

type liveSession struct {
	mu                 sync.Mutex
	conn               net.Conn
	state              dialogState
	logonAttempted     bool
	controlReplayCount int
	lastReplyProfile   string
	controlHandles     *controlHandleState
	gridState          *frontendGridState
	editorState        *frontendEditorState
	pendingOrigin      pendingActionOrigin
	bulkOnly           bool
}

func (s *liveSession) open(ctx context.Context, addr string) (screen, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conn != nil {
		return screen{}, errors.New("a DIAG session is already open; close it before opening another")
	}
	conn, current, err := connect(ctx, addr)
	if err != nil {
		return current.screen, err
	}
	s.conn, s.state = conn, current
	s.logonAttempted = false
	s.controlReplayCount = 0
	s.lastReplyProfile = ""
	s.controlHandles = newControlHandleState()
	s.gridState = nil
	s.editorState = nil
	s.pendingOrigin = pendingActionOrigin{}
	s.bulkOnly = false
	return current.screen, nil
}

func (s *liveSession) current() (screen, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conn == nil {
		return screen{}, errors.New("no DIAG session is open")
	}
	return s.state.screen, nil
}

func (s *liveSession) close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conn == nil {
		return errors.New("no DIAG session is open")
	}
	err := s.conn.Close()
	s.conn = nil
	s.state = dialogState{}
	s.logonAttempted = false
	s.controlReplayCount = 0
	s.lastReplyProfile = ""
	s.controlHandles = nil
	s.gridState = nil
	s.editorState = nil
	s.pendingOrigin = pendingActionOrigin{}
	s.bulkOnly = false
	return err
}

func findItem(items []diag.Item, typ, id, sid byte) (diag.Item, bool) {
	for _, it := range items {
		if it.Type == typ && it.ID == id && it.SID == sid {
			return it, true
		}
	}
	return diag.Item{}, false
}

func (s dialogState) latest(typ, id, sid byte) (diag.Item, bool) {
	if it, ok := findItem(s.recentItems, typ, id, sid); ok {
		return it, true
	}
	return findItem(s.screenItems, typ, id, sid)
}

// A PAI echoes server-issued state and optionally submits changed dynpro
// atoms. A4H accepted the empty form with a normal status response.
func (s dialogState) buildPAI(changed []diag.Atom) ([]byte, error) {
	return s.buildPAIWithOK(changed, "")
}

func (s dialogState) buildPAIWithOK(changed []diag.Atom, okCode string) ([]byte, error) {
	return s.buildPAIWithAction(changed, okCode, -1)
}

func (s dialogState) buildPAIWithFunction(function int) ([]byte, error) {
	return s.buildPAIWithAction(nil, "", function)
}

// The declared GUI 7.40 virtual window rectangle used in native A4H PAI.
// It describes frontend geometry, not a server-issued or captured frame.
func gui740WindowRectItem() diag.Item {
	window := make([]byte, 16)
	for at, dimension := range []uint32{901, 1769, 901, 1769} {
		binary.BigEndian.PutUint32(window[at*4:], dimension)
	}
	return diag.Item{Type: diag.ItemAPPL, ID: 0x0c, SID: 0x08, Value: window}
}

func (s dialogState) buildPAIWithAction(changed []diag.Atom, okCode string, function int) ([]byte, error) {
	if s.screen.Incomplete {
		return nil, errors.New("dynpro atom parsing is incomplete; close or reopen the DIAG session before sending PAI")
	}
	if function == 7 && dialogLayerCount(s.screenItems) > 1 &&
		strings.EqualFold(strings.TrimSpace(statusFunctionLabels(activeScreenItems(s.screenItems))[7]), "Local Object") &&
		dynproFieldNameCounts(activeScreenItems(s.screenItems))["KO007-L_DEVCLASS"] == 1 {
		// Native KO007 Local Object uses a full modal dynpro and package-field
		// cursor, unlike the blank-dynpro session-function PAI for Save/Cancel.
		function = -2
	}
	if function >= 0 && (function > 99 || okCode != "" || len(changed) != 0) {
		return nil, errors.New("function event must be 0..99 and cannot include an OK-code or changed fields")
	}
	if function >= 0 && len(classicListSegments(activeScreenItems(s.screenItems))) > 0 {
		return s.buildClassicListFunctionPAI(function)
	}
	if function >= 0 && dynproFieldNameCounts(activeScreenItems(s.screenItems))["ABDBG-CURRLINE"] > 0 {
		// The classic debugger uses the same session-function event shape as
		// SE38 Execute. A4H moved from MODULE exit to the next source line on
		// function 5; UI_EVENT_SOURCE redrew the same debugger fields.
		return s.buildSessionFunctionPAI(function)
	}
	if function >= 0 && (dialogLayerCount(s.screenItems) > 1 ||
		(function == 8 && strings.EqualFold(strings.TrimSpace(
			diag.FunctionLabels(activeScreenItems(s.screenItems))[8]), "Execute"))) {
		// The saved native SE38 debugger trace sends Execute as SES 50 08
		// with a blank dynpro descriptor. A UI_EVENT_SOURCE or =STRT PAI
		// reaches a different path. Modal toolbar functions use this shape too.
		return s.buildSessionFunctionPAI(function)
	}
	var items []diag.Item
	for _, key := range [][3]byte{
		{diag.ItemAPPL, 0x04, 0x26}, // ST_USER counter
		{diag.ItemSES, 0, 0},        // session token
		{diag.ItemAPPL, 0x06, 0x23}, // system name
	} {
		it, ok := s.latest(key[0], key[1], key[2])
		if !ok {
			return nil, fmt.Errorf("DIAG screen lacks required PAI item %02x/%02x/%02x", key[0], key[1], key[2])
		}
		items = append(items, it)
	}
	if function >= -1 && dialogLayerCount(s.screenItems) > 1 {
		if modalSession, ok := findItem(activeScreenItems(s.screenItems), diag.ItemSES, 0, 0); ok {
			items[1] = modalSession
		}
	}
	if function == -2 || function == -3 || function == -4 || function == -5 {
		if len(items[1].Value) != 16 {
			return nil, fmt.Errorf("toolbar PAI requires a 16-byte SAP GUI session item, got %d", len(items[1].Value))
		}
		session := append([]byte(nil), items[1].Value...)
		session[0] = 0x50 // native GUI function-selection mode
		session[1] = 7    // native KO007 Local Object toolbar function
		if function == -3 {
			session[1] = 11 // native editor Save toolbar function
		}
		if function == -4 {
			session[0], session[1], session[2], session[3] = 0x41, 0x01, 0x09, 0x00 // Program > Activate menu
		}
		if function == -5 {
			session[1] = 0 // inactive-objects popup Activate button
		}
		items[1].Value = session
	}
	if okCode == "/h" {
		if len(items[1].Value) != 16 {
			return nil, errors.New("debugger-enable PAI requires a 16-byte session item")
		}
		session := append([]byte(nil), items[1].Value...)
		session[6], session[10], session[11] = 0, 0, 0
		if s.frontendSession != [2]byte{} {
			copy(session[14:16], s.frontendSession[:])
		}
		items[1].Value = session
	}
	if function == -4 {
		for _, key := range [][3]byte{
			{diag.ItemAPPL, 0x04, 0x09}, {diag.ItemAPPL, 0x04, 0x1d},
			{diag.ItemAPPL, 0x04, 0x0f}, {diag.ItemAPPL, 0x04, 0x19},
			{diag.ItemAPPL, 0x05, 0x01}, {diag.ItemAPPL, 0x0c, 0x08},
			{diag.ItemAPPL, 0x0c, 0x06},
		} {
			if it, ok := s.latest(key[0], key[1], key[2]); ok {
				items = append(items, it)
			}
		}
		items = append(items, diag.Item{Type: diag.ItemAPPL, ID: 0x09, SID: 0x0a})
		if marker, ok := s.latest(diag.ItemAPPL, 0x09, 0x12); ok {
			items = append(items, marker)
		}
		items = append(items, diag.Item{Type: diag.ItemEOM})
		return diag.EncodeMessage(diag.Header{ModeStat: s.stat}, items, false)
	}
	if function == -5 {
		// A modal dynpro is appended after the editor dynpro in the server frame.
		// Select its own session token and descriptor, not the underlying editor's.
		for i := len(s.screenItems) - 1; i >= 0; i-- {
			if s.screenItems[i].Type == diag.ItemSES {
				session := append([]byte(nil), s.screenItems[i].Value...)
				if len(session) != 16 {
					return nil, errors.New("activation popup has no 16-byte session token")
				}
				session[0], session[1] = 0x50, 0
				items[1].Value = session
				break
			}
		}
		for _, key := range [][3]byte{
			{diag.ItemAPPL, 0x04, 0x09}, {diag.ItemAPPL, 0x04, 0x1d},
			{diag.ItemAPPL, 0x04, 0x0f}, {diag.ItemAPPL, 0x04, 0x19},
			{diag.ItemAPPL, 0x05, 0x01}, {diag.ItemAPPL, 0x0c, 0x06},
			{diag.ItemAPPL, 0x09, 0x0b},
		} {
			for i := len(s.screenItems) - 1; i >= 0; i-- {
				it := s.screenItems[i]
				if it.Type == key[0] && it.ID == key[1] && it.SID == key[2] {
					items = append(items, it)
					break
				}
			}
		}
		items = append(items, diag.Item{Type: diag.ItemEOM})
		return diag.EncodeMessage(diag.Header{ModeStat: s.stat}, items, false)
	}
	if okCode != "" {
		if len(okCode) > 80 {
			return nil, errors.New("OK-code exceeds 80 bytes")
		}
		for _, b := range []byte(okCode) {
			if b < 0x20 || b > 0x7e {
				return nil, errors.New("OK-code contains a character outside the supported ASCII codepage")
			}
		}
		items = append(items, diag.Item{Type: diag.ItemAPPL, ID: 0x0c, SID: 0x04, Value: []byte(okCode)})
	}
	if okCode == "/h" {
		// Native GUI includes the frontend ST_USER block on debugger-enable
		// PAI. The final byte of .0f changes across native PAI frames;
		// zero is the declared headless value until its meaning is known.
		items = append(items,
			diag.Item{Type: diag.ItemAPPL, ID: 0x04, SID: 0x09, Value: []byte("740")},
			diag.Item{Type: diag.ItemAPPL, ID: 0x04, SID: 0x1d, Value: []byte("0")},
			diag.Item{Type: diag.ItemAPPL, ID: 0x04, SID: 0x0f, Value: make([]byte, 4)},
			diag.Item{Type: diag.ItemAPPL, ID: 0x04, SID: 0x19, Value: make([]byte, 2)})
	}
	dynpro, ok := s.latest(diag.ItemAPPL, 0x05, 0x01)
	if function >= -1 && dialogLayerCount(s.screenItems) > 1 {
		dynpro, ok = findItem(activeScreenItems(s.screenItems), diag.ItemAPPL, 0x05, 0x01)
	}
	if !ok {
		return nil, errors.New("DIAG screen lacks dynpro descriptor")
	}
	if okCode == "/h" {
		if len(dynpro.Value) != 22 {
			return nil, errors.New("debugger-enable PAI requires the observed 22-byte dynpro descriptor")
		}
		dynpro.Value = append([]byte(nil), dynpro.Value...)
		dynpro.Value[1] |= 4 // native GUI marks the changed-field PAI
		dynpro.Value[10], dynpro.Value[11] = 0, 0
	}
	items = append(items, dynpro)
	if okCode == "/h" {
		// VARINFO.08 is the virtual GUI window rectangle, not a server
		// value. Native A4H GUI 7.40 sent this same 901 x 1769 rectangle
		// on every observed dynpro PAI in the saved debugger trace.
		items = append(items, gui740WindowRectItem())
	}
	optional := [][3]byte{{diag.ItemAPPL, 0x0c, 0x06}, {diag.ItemAPPL, 0x0a, 0x01}}
	if function == -2 { // native Local Object popup PAI omits CONTAINER.01
		optional = optional[:1]
	}
	for _, key := range optional {
		if it, ok := s.latest(key[0], key[1], key[2]); ok {
			items = append(items, it)
		}
	}
	if function == -2 {
		for itemIndex := len(s.screenItems) - 1; itemIndex >= 0; itemIndex-- {
			it := s.screenItems[itemIndex]
			if (it.Type != diag.ItemAPPL && it.Type != diag.ItemAPPL4) || it.ID != 0x09 || it.SID != 0x02 {
				continue
			}
			atoms, byName := diag.FieldIndex(it.Value)
			if index, ok := byName["KO007-L_DEVCLASS"]; ok {
				atom := atoms[index]
				cursor := make([]byte, 10)
				cursor[0] = 1
				binary.BigEndian.PutUint16(cursor[1:], uint16(atom.Row))
				binary.BigEndian.PutUint16(cursor[3:], uint16(atom.Col))
				items = append(items, diag.Item{Type: diag.ItemAPPL, ID: 0x09, SID: 0x0b, Value: cursor}, diag.Item{Type: diag.ItemEOM})
				return diag.EncodeMessage(diag.Header{ModeStat: s.stat}, items, false)
			}
		}
		return nil, errors.New("Local Object PAI requires the KO007 package popup")
	}
	if function == -3 {
		items = append(items, diag.Item{Type: diag.ItemAPPL, ID: 0x09, SID: 0x0a})
		if marker, ok := s.latest(diag.ItemAPPL, 0x09, 0x12); ok {
			items = append(items, marker)
		}
		items = append(items, diag.Item{Type: diag.ItemEOM})
		return diag.EncodeMessage(diag.Header{ModeStat: s.stat}, items, false)
	}
	var cursor *diag.Atom
	if function >= 0 {
		// The last DYNT_ATOM group is the topmost modal dynpro. Its first
		// editable field is the GUI cursor used by toolbar function events.
		for itemIndex := len(s.screenItems) - 1; itemIndex >= 0; itemIndex-- {
			it := s.screenItems[itemIndex]
			if (it.Type != diag.ItemAPPL && it.Type != diag.ItemAPPL4) || it.ID != 0x09 || it.SID != 0x02 {
				continue
			}
			atoms, _ := diag.ParseDyntAtoms(it.Value)
			for _, atom := range atoms {
				if atom.EType == diag.AtomInputField && atom.Attr&diag.AttrProtected == 0 {
					cursor = &atom
					break
				}
			}
			if cursor != nil {
				break
			}
		}
		if cursor == nil {
			items = append(items, diag.Item{Type: diag.ItemAPPL, ID: 0x09, SID: 0x0a})
		} else {
			cursor.Rest = nil
			items = append(items, diag.Item{Type: diag.ItemAPPL, ID: 0x09, SID: 0x02,
				Value: diag.EncodeDyntAtoms([]diag.Atom{*cursor})})
		}
	} else if len(changed) == 0 {
		items = append(items, diag.Item{Type: diag.ItemAPPL, ID: 0x09, SID: 0x0a})
	} else {
		if okCode == "/h" {
			// Native debugger-enable PAI carries the focused field's
			// current value without the ordinary edited-field flag. Keep
			// the caller's value but follow that observed atom state.
			unmarked := make([]diag.Atom, len(changed))
			copy(unmarked, changed)
			for i := range unmarked {
				unmarked[i].Flags[1] &^= 0x01
			}
			changed = unmarked
		}
		items = append(items, diag.Item{Type: diag.ItemAPPL, ID: 0x09, SID: 0x02,
			Value: diag.EncodeDyntAtoms(changed)})
		cursorAtom := changed[0]
		if okCode == "=DROPDOWN_ENTER_SC" {
			foundDropdown := false
			for _, atom := range changed {
				if atom.EType == 0x79 {
					cursorAtom = atom
					foundDropdown = true
					break
				}
			}
			if !foundDropdown {
				return nil, errors.New("dropdown Enter requires a changed dropdown field")
			}
			event := []byte{0x02, 0x00, 0x0a, 0x00, 0x01, 0x00, 0, 0, 0, 0, 0, 0, 0, 0, 0x01, 0x00}
			binary.LittleEndian.PutUint16(event[10:], uint16(cursorAtom.Row))
			binary.LittleEndian.PutUint16(event[12:], uint16(cursorAtom.Col))
			items = append(items, diag.Item{Type: diag.ItemAPPL, ID: 0x0f, SID: 0x01, Value: event})
		}
		cursor := make([]byte, 10)
		cursor[0] = 1
		binary.BigEndian.PutUint16(cursor[1:], uint16(cursorAtom.Row))
		binary.BigEndian.PutUint16(cursor[3:], uint16(cursorAtom.Col))
		if okCode != "/h" {
			binary.BigEndian.PutUint16(cursor[7:], uint16(len(cursorAtom.Text)))
		}
		items = append(items, diag.Item{Type: diag.ItemAPPL, ID: 0x09, SID: 0x0b, Value: cursor})
	}
	if function >= 0 {
		event := []byte{0x0a, 0x00, 0x07, 0x00, 0x01, byte(function), 0, 0, 0, 0, 0, 0, 0, 0, 0x01, 0x00}
		if cursor != nil {
			binary.LittleEndian.PutUint16(event[10:], uint16(cursor.Row))
			binary.LittleEndian.PutUint16(event[12:], uint16(cursor.Col))
		}
		items = append(items, diag.Item{Type: diag.ItemAPPL, ID: 0x0f, SID: 0x01, Value: event})
		if cursor != nil {
			cursorItem := make([]byte, 10)
			cursorItem[0] = 1
			binary.BigEndian.PutUint16(cursorItem[1:], uint16(cursor.Row))
			binary.BigEndian.PutUint16(cursorItem[3:], uint16(cursor.Col))
			binary.BigEndian.PutUint16(cursorItem[7:], uint16(len(cursor.Text)))
			items = append(items, diag.Item{Type: diag.ItemAPPL, ID: 0x09, SID: 0x0b, Value: cursorItem})
		}
	}
	if okCode == "/h" {
		// Native A4H GUI 7.40 sends this declared frontend metrics XML
		// on debugger-enable PAI. Its bytes match the profile already used
		// for accepted Control Framework replies; it contains no server data.
		items = append(items, diag.Item{Type: diag.ItemXML, Value: []byte(observedGuiMetricsOnlyXML)})
	}
	items = append(items, diag.Item{Type: diag.ItemEOM})
	return diag.EncodeMessage(diag.Header{ModeStat: s.stat}, items, false)
}

// Some native GUI status actions use function-selection SES mode. The saved
// SE09 modal Cancel and SE38 main-dynpro Execute events both send a blank DYNN
// descriptor and the active layer's cursor, with no UI_EVENT_SOURCE.
func (s dialogState) buildSessionFunctionPAI(function int) ([]byte, error) {
	active := activeScreenItems(s.screenItems)
	modal, ok := findItem(active, diag.ItemSES, 0, 0)
	if !ok || len(modal.Value) != 16 {
		return nil, errors.New("session function requires a 16-byte active session")
	}
	session := append([]byte(nil), modal.Value...)
	session[0], session[1], session[6], session[10] = 0x50, byte(function), 0, 0
	if function == 8 && dialogLayerCount(s.screenItems) == 1 {
		session[11] = 0
		if s.frontendSession != [2]byte{} {
			copy(session[14:16], s.frontendSession[:])
		}
	}
	items := []diag.Item{}
	for _, key := range [][3]byte{
		{diag.ItemAPPL, 0x04, 0x26}, // ST_USER counter
	} {
		it, found := s.latest(key[0], key[1], key[2])
		if !found {
			return nil, fmt.Errorf("session function lacks PAI item %02x/%02x/%02x", key[0], key[1], key[2])
		}
		items = append(items, it)
	}
	items = append(items, diag.Item{Type: diag.ItemSES, Value: session})
	system, found := s.latest(diag.ItemAPPL, 0x06, 0x23)
	if !found {
		return nil, errors.New("session function lacks system name")
	}
	items = append(items, system,
		diag.Item{Type: diag.ItemAPPL, ID: 0x04, SID: 0x09, Value: []byte("740")},
		diag.Item{Type: diag.ItemAPPL, ID: 0x04, SID: 0x1d, Value: []byte("0")},
		diag.Item{Type: diag.ItemAPPL, ID: 0x04, SID: 0x0f, Value: make([]byte, 4)},
		diag.Item{Type: diag.ItemAPPL, ID: 0x04, SID: 0x19, Value: make([]byte, 2)})
	items = append(items, diag.Item{Type: diag.ItemAPPL, ID: 0x05, SID: 0x01, Value: make([]byte, 22)})
	items[len(items)-1].Value[1] = 5
	if dialogLayerCount(s.screenItems) == 1 {
		// The native main-window SE38 Execute event keeps VARINFO.08;
		// the observed stacked-dialog Cancel event omits it.
		if context, found := findItem(active, diag.ItemAPPL, 0x0c, 0x08); found {
			items = append(items, context)
		} else if function == 8 {
			items = append(items, gui740WindowRectItem())
		}
	}
	for _, key := range [][3]byte{
		{diag.ItemAPPL, 0x0c, 0x06}, // active layer display geometry
		{diag.ItemAPPL, 0x09, 0x0b}, // active layer cursor
	} {
		it, found := findItem(active, key[0], key[1], key[2])
		if !found {
			return nil, fmt.Errorf("session function lacks active PAI item %02x/%02x/%02x", key[0], key[1], key[2])
		}
		items = append(items, it)
	}
	items = append(items, diag.Item{Type: diag.ItemEOM})
	return diag.EncodeMessage(diag.Header{ModeStat: s.stat}, items, false)
}

// buildBulkPoll acknowledges one RFC_TR.04 transfer chunk. The native GUI
// echoes the server's ST_USER.26 counter and sends an empty RFC_TR.04 item.
func buildBulkPoll(items []diag.Item, stat byte) ([]byte, error) {
	counter, ok := findItem(items, diag.ItemAPPL, 0x04, 0x26)
	if !ok || len(counter.Value) != 4 {
		return nil, errors.New("bulk frame lacks 4-byte ST_USER counter")
	}
	return diag.EncodeMessage(diag.Header{ModeStat: stat}, []diag.Item{
		counter,
		{Type: diag.ItemAPPL, ID: 0x08, SID: 0x04},
		{Type: diag.ItemEOM},
		{Type: diag.ItemEOM},
	}, false)
}

func (s dialogState) changedFields(values map[string]string, allowPassword bool) ([]diag.Atom, error) {
	var out []diag.Atom
	normalized := make(map[string]string, len(values))
	for name, value := range values {
		key := strings.ToUpper(strings.TrimSpace(name))
		if _, exists := normalized[key]; exists {
			return nil, fmt.Errorf("duplicate field %q", name)
		}
		normalized[key] = value
		for _, b := range []byte(value) {
			if b < 0x20 || b > 0x7e {
				return nil, fmt.Errorf("field %q contains a character outside the supported ASCII codepage", name)
			}
		}
	}
	for name, count := range dynproFieldNameCounts(activeScreenItems(s.screenItems)) {
		if count > 1 {
			if _, requested := normalized[name]; requested {
				return nil, fmt.Errorf("field %q appears %d times; row-specific mutation is not validated", name, count)
			}
		}
	}
	for _, it := range activeScreenItems(s.screenItems) {
		if (it.Type != diag.ItemAPPL && it.Type != diag.ItemAPPL4) || it.ID != 0x09 || it.SID != 0x02 {
			continue
		}
		atoms, err := diag.ParseDyntAtoms(it.Value)
		if err != nil {
			return nil, fmt.Errorf("field submission requires a complete dynpro atom group: %w", err)
		}
		byIndex := dynproFieldNames(atoms)
		for i, a := range atoms {
			name, ok := byIndex[i]
			if !ok {
				continue
			}
			value, requested := normalized[name]
			if !requested {
				continue
			}
			if !allowPassword && (name == "RSYST-BNAME" || name == "RSYST-BCODE") {
				return nil, fmt.Errorf("field %q requires the dedicated logon action", name)
			}
			if a.EType == 0x7e {
				if len(a.Rest) == 0 || a.Rest[0]&diag.AttrProtected != 0 {
					return nil, fmt.Errorf("dropdown %q is not editable", name)
				}
				if len(value) != 1 {
					return nil, fmt.Errorf("dropdown %q requires a one-byte key", name)
				}
				a.EType = 0x79
				a.Rest = []byte{a.Rest[0], 0, 1, 0x3c, 0, 1, value[0]}
				out = append(out, a)
				delete(normalized, name)
				continue
			}
			if a.EType != diag.AtomInputField || a.Attr&diag.AttrProtected != 0 ||
				(a.Attr&diag.AttrInvisible != 0 && (!allowPassword || name != "RSYST-BCODE")) {
				return nil, fmt.Errorf("field %q is not an editable input for this action", name)
			}
			if a.MaxChars > 0 && len(value) > a.MaxChars {
				return nil, fmt.Errorf("field %q exceeds %d characters", name, a.MaxChars)
			}
			a.Text = value
			a.Length = len(value)
			a.Flags[1] |= 0x01
			a.Rest = nil
			out = append(out, a)
			delete(normalized, name)
		}
	}
	for name := range normalized {
		return nil, fmt.Errorf("field %q is not on the current screen", name)
	}
	return out, nil
}

func (s *liveSession) submit(ctx context.Context, values map[string]string, allowPassword bool) (screen, error) {
	return s.submitWithOK(ctx, values, allowPassword, "")
}

func (s *liveSession) submitWithOK(ctx context.Context, values map[string]string, allowPassword bool, okCode string) (screen, error) {
	return s.submitWithAction(ctx, values, allowPassword, okCode, -1)
}

func (s *liveSession) fireFunction(ctx context.Context, function int) (screen, error) {
	return s.submitWithAction(ctx, nil, false, "", function)
}

func (s *liveSession) chooseLocalObjectResearch(ctx context.Context) (screen, error) {
	return s.submitWithAction(ctx, nil, false, "", -2)
}

func (s *liveSession) saveEditor(ctx context.Context) (screen, error) {
	return s.submitWithAction(ctx, nil, false, "", -3)
}

func (s *liveSession) openActivationListResearch(ctx context.Context) (screen, error) {
	return s.submitWithAction(ctx, nil, false, "", -4)
}

func (s *liveSession) confirmActivationResearch(ctx context.Context, program string) (screen, error) {
	name, err := normalizeReportName(program)
	if err != nil {
		return screen{}, err
	}
	s.mu.Lock()
	found := false
	popup := false
	localTab := false
	currentEditor := false
	for _, it := range s.state.screenItems {
		if it.Type == diag.ItemAPPL && it.ID == 0x0a && it.SID == 0x06 &&
			bytes.Contains(it.Value, []byte("SCREEN_ACTIVATE")) {
			popup = true
		}
		if it.Type == diag.ItemAPPL4 && it.ID == 0x09 && it.SID == 0x0f &&
			bytes.HasSuffix(it.Value, []byte("LOCAL\x00")) {
			localTab = true
		}
		if it.Type == diag.ItemAPPL4 && it.ID == 0x09 && it.SID == 0x02 {
			atoms, byName := diag.FieldIndex(it.Value)
			if index, ok := byName["SOURCE_ID"]; ok && strings.TrimSpace(atoms[index].Value()) == name {
				currentEditor = true
			}
		}
		if it.Type != diag.ItemAPPL4 || it.ID != 0x09 || it.SID != 0x08 {
			continue
		}
		if bytes.Contains(it.Value, []byte(name)) {
			found = true
			break
		}
	}
	s.mu.Unlock()
	if !popup {
		return screen{}, errors.New("activation confirmation requires the inactive-objects popup")
	}
	if !localTab {
		return screen{}, errors.New("activation confirmation currently requires the Local objects tab")
	}
	if !currentEditor {
		return screen{}, fmt.Errorf("current editor is not report %s", name)
	}
	if !found {
		return screen{}, fmt.Errorf("inactive-objects list does not contain %s", name)
	}
	return s.submitWithAction(ctx, nil, false, "", -5)
}

func (s *liveSession) submitWithAction(ctx context.Context, values map[string]string, allowPassword bool, okCode string, function int) (screen, error) {
	return s.submitWithActionExpected(ctx, values, allowPassword, okCode, function, "")
}

// submitWithActionExpected checks the inventory revision under the same lock
// that builds and writes the PAI. A concurrent MCP call cannot change the
// screen between control validation and submission.
func (s *liveSession) submitWithActionExpected(ctx context.Context, values map[string]string, allowPassword bool, okCode string, function int, expectedRevision string) (screen, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conn == nil {
		return screen{}, errors.New("no DIAG session is open")
	}
	if err := checkExpectedRevision(s.state, expectedRevision); err != nil {
		return screen{}, err
	}
	if s.state.screen.ControlPending {
		return screen{}, errors.New("a Control Framework request is pending; a dynpro PAI would desynchronize the session")
	}
	if s.bulkOnly {
		return screen{}, errors.New("bulk transfer completed without a new dynpro; the previous screen is no longer actionable")
	}
	if function >= 0 {
		if function > 99 {
			return screen{}, errors.New("function number must be between 0 and 99")
		}
		if _, advertised := statusFunctionLabels(activeScreenItems(s.state.screenItems))[function]; !advertised {
			return screen{}, fmt.Errorf("function %d is not advertised on the current screen", function)
		}
	}
	if allowPassword {
		if s.logonAttempted {
			return screen{}, errors.New("logon was already attempted on this DIAG session")
		}
		if values["RSYST-BNAME"] == "" || values["RSYST-BCODE"] == "" {
			return screen{}, errors.New("logon requires user and password")
		}
		// Client and language are prefilled on A4H. A real GUI sends only
		// fields actually changed, so omit values equal to the screen.
		copyValues := make(map[string]string, len(values))
		for name, value := range values {
			copyValues[name] = value
		}
		for _, f := range s.state.screen.Fields {
			if (f.Name == "RSYST-MANDT" || f.Name == "RSYST-LANGU") && f.Text == copyValues[f.Name] {
				delete(copyValues, f.Name)
			}
		}
		values = copyValues
	}
	conn := s.conn
	classicListBack := function == 3 &&
		len(classicListSegments(activeScreenItems(s.state.screenItems))) > 0 &&
		strings.EqualFold(strings.TrimSpace(diag.FunctionLabels(activeScreenItems(s.state.screenItems))[3]), "Back")
	changed, err := s.state.changedFields(values, allowPassword)
	if err != nil {
		return screen{}, err
	}
	pai, err := s.state.buildPAIWithAction(changed, okCode, function)
	if err != nil {
		return screen{}, err
	}
	deadline := time.Now().Add(15 * time.Second)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	if err := conn.SetDeadline(deadline); err != nil {
		return screen{}, err
	}
	defer conn.SetDeadline(time.Time{})
	if allowPassword {
		s.logonAttempted = true
	}
	s.state.bulkItems = nil
	s.state.bulkBytes = 0
	s.state.bulkComplete = false
	if err := writeNI(conn, pai); err != nil {
		conn.Close()
		s.conn = nil
		return screen{}, err
	}
	current, err := s.readResponse(allowPassword)
	if err != nil {
		return screen{}, err
	}
	s.lastReplyProfile = ""
	s.pendingOrigin = pendingActionOrigin{}
	if current.ControlPending {
		_, programField := values["RS38M-PROGRAMM"]
		s.pendingOrigin = pendingActionOrigin{Kind: "pai", OKCode: okCode, Function: function,
			ProgramField:    programField,
			ClassicListBack: classicListBack}
	}
	return current, nil
}

// readResponse is called while the session lock and connection deadline are
// held. It stops at a dynpro, classic list, status, or Control Framework call requiring
// a frontend response.
func (s *liveSession) readResponse(allowPassword bool) (screen, error) {
	conn := s.conn
	var controlPrelude []diag.Item
	var controlPreludeBytes int
	for frames := 1; frames <= 256; frames++ {
		p, err := readNI(conn)
		if err != nil {
			conn.Close()
			s.conn = nil
			return screen{}, fmt.Errorf("reading PAI response: %w", err)
		}
		if control, ok := diag.NIControl(p); ok {
			if control == "NI_PING" {
				if err := writeNI(conn, []byte("NI_PONG\x00")); err != nil {
					return screen{}, err
				}
			}
			continue
		}
		msg, err := diag.ParseMessage(p, false)
		if err != nil {
			return screen{}, err
		}
		items := diag.ParseItems(msg.Body)
		s.state.recentItems = items
		s.state.stat = msg.Header.ModeStat
		hasBulk := false
		bulkInFrame := false
		for _, it := range items {
			if (it.Type == diag.ItemAPPL || it.Type == diag.ItemAPPL4) && it.ID == 0x08 && it.SID == 0x04 {
				bulkInFrame = true
				break
			}
		}
		for _, it := range items {
			if (it.Type == diag.ItemAPPL || it.Type == diag.ItemAPPL4) && it.ID == 0x08 &&
				(it.SID == 0x04 || it.SID == 0x06) && (bulkInFrame || s.state.bulkBytes > 0) {
				hasBulk = hasBulk || it.SID == 0x04
				if s.state.bulkBytes+len(it.Value) > maxFrame {
					return screen{}, errors.New("Control Framework bulk data exceeds 16 MiB")
				}
				s.state.bulkItems = append(s.state.bulkItems, append([]byte(nil), it.Value...))
				s.state.bulkBytes += len(it.Value)
			}
		}
		if !bulkInFrame && s.state.bulkBytes == 0 {
			for _, it := range items {
				if (it.Type != diag.ItemAPPL && it.Type != diag.ItemAPPL4) || it.ID != 0x08 || it.SID != 0x06 {
					continue
				}
				if controlPreludeBytes+len(it.Value) > maxFrame {
					return screen{}, errors.New("Control Framework prelude exceeds 16 MiB")
				}
				controlPrelude = append(controlPrelude, diag.Item{Type: it.Type, ID: it.ID,
					SID: it.SID, Value: append([]byte(nil), it.Value...)})
				controlPreludeBytes += len(it.Value)
			}
		}
		for _, it := range items {
			if (it.Type == diag.ItemAPPL || it.Type == diag.ItemAPPL4) && it.ID == 0x08 && it.SID == 0x00 {
				if len(controlPrelude) > 0 {
					s.state.recentItems = append(controlPrelude, items...)
				}
				if s.state.bulkBytes > 0 && !s.state.bulkComplete {
					// RFC_TR.00 is a new frontend callback, not a continuation of
					// the preceding RFC_TR.04 text stream.
					s.state.bulkComplete = true
				}
				s.state.screen.FrameCount += frames
				s.state.screen.ControlPending = true
				s.state.screen.ControlBytes = len(it.Value)
				s.state.screen.BulkBytes = s.state.bulkBytes
				s.state.screen.Diagnostic = "Control Framework RFC_TR.00 request pending"
				return s.state.screen, nil
			}
		}
		if hasBulk {
			poll, err := buildBulkPoll(items, s.state.stat)
			if err != nil {
				return screen{}, err
			}
			if err := writeNI(conn, poll); err != nil {
				conn.Close()
				s.conn = nil
				return screen{}, fmt.Errorf("acknowledging RFC_TR.04 chunk: %w", err)
			}
			continue
		}
		if s.state.bulkBytes > 0 && (len(items) == 0 ||
			(len(items) == 1 && items[0].Type == diag.ItemEOM)) {
			s.state.bulkComplete = true
			s.bulkOnly = true
			s.state.screen.FrameCount += frames
			s.state.screen.ControlPending = false
			s.state.screen.ControlBytes = 0
			s.state.screen.BulkBytes = s.state.bulkBytes
			s.state.screen.Diagnostic = "Control Framework bulk transfer completed without a new dynpro"
			return s.state.screen, nil
		}
		var diagnostic string
		for _, it := range items {
			if it.Type == diag.ItemAPPL && it.ID == 0x0c && it.SID == 0x03 {
				kind, message := diag.ParseStatusMessage(it.Value)
				diagnostic = fmt.Sprintf("%c: %s", kind, message)
			}
		}
		renderItems := retainGUIStatus(s.state.screenItems, items)
		current, drawn, err := decodeScreen(renderItems)
		if err != nil {
			return screen{}, err
		}
		if drawn {
			s.bulkOnly = false
			current.Address = s.state.screen.Address
			if current.Title == "" && current.ClassicList {
				current.Title = s.state.screen.Title
			}
			current.FrameCount = s.state.screen.FrameCount + frames
			current.Diagnostic = diagnostic
			current.BulkBytes = s.state.bulkBytes
			s.state.screen = current
			s.state.screenItems = renderItems
			return current, nil
		}
		if diagnostic != "" {
			s.state.screen.FrameCount += frames
			s.state.screen.Diagnostic = diagnostic
			if allowPassword && (diagnostic[0] == 'S' || diagnostic[0] == 'I') {
				continue
			}
			return s.state.screen, nil
		}
	}
	return screen{}, errors.New("no screen or status in first 256 PAI response frames")
}

// replayControlResearch is a deliberately narrow interoperability probe. The
// captured GUI answer is session-specific and unsuitable as a general CFW
// implementation. The template is read from outside MCP arguments so no raw
// protocol payload is returned to the caller.
func (s *liveSession) replayControlResearch(ctx context.Context) (screen, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conn == nil || !s.state.screen.ControlPending {
		return screen{}, errors.New("no Control Framework request is pending")
	}
	if s.controlReplayCount >= 6 {
		return screen{}, errors.New("the six research control answers were already used on this connection")
	}
	key := "SAP_DIAG_CONTROL_TEMPLATE"
	if s.controlReplayCount > 0 {
		key += fmt.Sprintf("_%d", s.controlReplayCount+1)
	}
	path := os.Getenv(key)
	if path == "" {
		return screen{}, fmt.Errorf("set %s to an absolute path outside the repository", key)
	}
	if !filepath.IsAbs(path) {
		return screen{}, fmt.Errorf("%s must be an absolute path", key)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return screen{}, fmt.Errorf("reading control template: %w", err)
	}
	msg, err := diag.ParseMessage(data, false)
	if err != nil {
		return screen{}, fmt.Errorf("parsing control template: %w", err)
	}
	items := diag.ParseItems(msg.Body)
	var counterFound, answerFound bool
	for i := range items {
		it := &items[i]
		switch {
		case it.Type == diag.ItemAPPL && it.ID == 0x04 && it.SID == 0x26 && len(it.Value) == 4:
			liveCounter, ok := s.state.latest(diag.ItemAPPL, 0x04, 0x26)
			if !ok || len(liveCounter.Value) != 4 {
				return screen{}, errors.New("pending request has no 4-byte ST_USER counter")
			}
			it.Value = append([]byte(nil), liveCounter.Value...)
			counterFound = true
		case (it.Type == diag.ItemAPPL || it.Type == diag.ItemAPPL4) && it.ID == 0x08 && it.SID == 0x01:
			answerFound = true
		case it.Type == diag.ItemEOM:
		default:
			return screen{}, fmt.Errorf("control template contains unexpected item %02x/%02x/%02x", it.Type, it.ID, it.SID)
		}
	}
	if !counterFound || !answerFound {
		return screen{}, errors.New("control template lacks ST_USER counter or RFC_TR.01 answer")
	}
	payload, err := diag.EncodeMessage(msg.Header, items, false)
	if err != nil {
		return screen{}, err
	}
	deadline := time.Now().Add(15 * time.Second)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	conn := s.conn
	if err := conn.SetDeadline(deadline); err != nil {
		return screen{}, err
	}
	defer conn.SetDeadline(time.Time{})
	s.controlReplayCount++
	if err := writeNI(conn, payload); err != nil {
		conn.Close()
		s.conn = nil
		return screen{}, err
	}
	s.state.screen.ControlPending = false
	s.state.screen.ControlBytes = 0
	s.state.screen.Diagnostic = ""
	return s.readResponse(false)
}

// rebuildFirstControlResearch emits the observed first A4H result-bearing
// RFC_TR.01 from the live request and a modeled GUI 7.40 frontend profile.
// Captured logical results, XML, or compression remain optional differential
// modes for research; the default path does not load a captured reply.
func (s *liveSession) rebuildFirstControlResearch(ctx context.Context) (screen, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.rebuildFirstControlLocked(ctx)
}

func (s *liveSession) rebuildFirstControlLocked(ctx context.Context) (screen, error) {
	if s.conn == nil || !s.state.screen.ControlPending || s.controlReplayCount != 0 {
		return screen{}, errors.New("rebuilt control research reply requires the first pending Control Framework call")
	}
	logicalMode := os.Getenv("SAP_DIAG_CONTROL_REBUILD_LOGICAL_MODE")
	codecMode := os.Getenv("SAP_DIAG_CONTROL_REBUILD_CODEC_MODE")
	xmlMode := os.Getenv("SAP_DIAG_CONTROL_REBUILD_XML_MODE")
	requiresCapture := logicalMode == "captured" || xmlMode == "captured" ||
		codecMode == "native" || codecMode == "go-params" || codecMode == "go-values"
	var answer []byte
	if requiresCapture {
		path := os.Getenv("SAP_DIAG_CONTROL_TEMPLATE")
		if !filepath.IsAbs(path) {
			return screen{}, errors.New("set SAP_DIAG_CONTROL_TEMPLATE to an absolute first-answer capture path for captured research modes")
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return screen{}, fmt.Errorf("reading first-answer research capture: %w", err)
		}
		msg, err := diag.ParseMessage(data, false)
		if err != nil {
			return screen{}, fmt.Errorf("parsing first-answer research capture: %w", err)
		}
		for _, it := range diag.ParseItems(msg.Body) {
			if (it.Type == diag.ItemAPPL || it.Type == diag.ItemAPPL4) && it.ID == 0x08 && it.SID == 0x01 {
				answer = it.Value
				break
			}
		}
		if len(answer) == 0 {
			return screen{}, errors.New("first-answer research capture has no RFC_TR.01")
		}
	}
	requestItem, ok := s.state.latest(diag.ItemAPPL, 0x08, 0x00)
	if !ok {
		return screen{}, errors.New("pending frame has no RFC_TR.00 request")
	}
	request, err := decodeControlRequest(requestItem.Value)
	if err != nil {
		return screen{}, fmt.Errorf("decoding live Control Framework request: %w", err)
	}
	var logical controlRequest
	switch logicalMode {
	case "", "derived":
		resultTypes, err := inferControlResultTypes(request.resultDescriptor, request.verbs)
		if err != nil {
			return screen{}, err
		}
		logical.resultDescriptor, err = buildControlReplyDescriptor(request.resultDescriptor, resultTypes)
		if err != nil {
			return screen{}, err
		}
		handleState := newControlHandleState()
		handleResults, err := handleState.executeControlHandles(request)
		if err != nil {
			return screen{}, err
		}
		scalarResults, err := buildFirstA4HScalarResults(request, resultTypes)
		if err != nil {
			return screen{}, err
		}
		resultRecords := map[int][]byte{}
		for off := 0; off < len(request.valuePool); off += controlValueRecordBytes {
			marker := strings.TrimSpace(string(request.valuePool[off : off+32]))
			if strings.HasPrefix(marker, "_RESULT") {
				index := off / controlValueRecordBytes
				if id, ok := handleResults[index]; ok {
					resultRecords[index], err = buildControlHandleResultRecord(
						request.valuePool[off:off+controlValueRecordBytes], id)
					if err != nil {
						return screen{}, err
					}
				} else if record, ok := scalarResults[index]; ok {
					resultRecords[index] = record
				} else {
					return screen{}, fmt.Errorf("unmodeled first control result at VARS slot %d", index+1)
				}
			}
		}
		logical.valuePool, err = buildControlReplyValuePool(request.valuePool, resultRecords)
		if err != nil {
			return screen{}, err
		}
		s.controlHandles = handleState
	case "captured":
		logical, err = decodeControlRequest(answer)
		if err != nil || len(logical.resultDescriptor) == 0 || len(logical.valuePool) == 0 ||
			len(request.resultDescriptor) != len(logical.resultDescriptor) ||
			len(request.valuePool) != len(logical.valuePool) {
			return screen{}, errors.New("live Control Framework result layout differs from the research capture")
		}
	default:
		return screen{}, errors.New("unknown SAP_DIAG_CONTROL_REBUILD_LOGICAL_MODE")
	}
	var xml []byte
	switch xmlMode {
	case "", "generated":
		xml, err = buildFirstA4HExportXML(request)
	case "captured":
		xml, err = extractControlExportXML(answer)
	default:
		return screen{}, errors.New("unknown SAP_DIAG_CONTROL_REBUILD_XML_MODE")
	}
	if err != nil {
		return screen{}, err
	}
	counter, ok := s.state.latest(diag.ItemAPPL, 0x04, 0x26)
	if !ok {
		return screen{}, errors.New("pending request has no ST_USER counter")
	}
	local, ok := s.conn.LocalAddr().(*net.TCPAddr)
	if !ok {
		return screen{}, errors.New("DIAG connection has no TCP frontend address")
	}
	params, err := compressControlLZH(logical.resultDescriptor)
	if err != nil {
		return screen{}, err
	}
	values, err := compressControlLZH(logical.valuePool)
	if err != nil {
		return screen{}, err
	}
	paramsSlack, valuesSlack := 0, 0
	switch codecMode {
	case "", "go":
		paramsSlack, valuesSlack = 2, 2
	case "native":
		params, err = extractControlCompressedTable(answer, "PARAMS")
		if err != nil {
			return screen{}, err
		}
		values, err = extractControlCompressedTable(answer, "VARS")
		if err != nil {
			return screen{}, err
		}
	case "go-params":
		paramsSlack = 2
		values, err = extractControlCompressedTable(answer, "VARS")
		if err != nil {
			return screen{}, err
		}
	case "go-values":
		valuesSlack = 2
		params, err = extractControlCompressedTable(answer, "PARAMS")
		if err != nil {
			return screen{}, err
		}
	default:
		return screen{}, errors.New("unknown SAP_DIAG_CONTROL_REBUILD_CODEC_MODE")
	}
	for _, extra := range []struct {
		key   string
		slack *int
	}{
		{"SAP_DIAG_CONTROL_REBUILD_PARAMS_SLACK", &paramsSlack},
		{"SAP_DIAG_CONTROL_REBUILD_VALUES_SLACK", &valuesSlack},
	} {
		if value := os.Getenv(extra.key); value != "" {
			count, err := strconv.Atoi(value)
			if err != nil || count < 0 || count > 32 {
				return screen{}, fmt.Errorf("%s must be between 0 and 32", extra.key)
			}
			*extra.slack = count
		}
	}
	params = append(params, make([]byte, paramsSlack)...)
	values = append(values, make([]byte, valuesSlack)...)
	payload, err := buildControlReplyFrameWithExportXML(counter, local.IP.String(), xml,
		params, values, request.tables)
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
	if err := writeNI(s.conn, payload); err != nil {
		s.conn.Close()
		s.conn = nil
		return screen{}, err
	}
	s.controlReplayCount++
	s.state.screen.ControlPending = false
	s.state.screen.ControlBytes = 0
	s.state.screen.Diagnostic = ""
	return s.readResponse(false)
}

// answerSecondControlResearch generates the observed value-only reply after
// entering SE38. The first answer must already have advanced the same session.
func (s *liveSession) answerSecondControlResearch(ctx context.Context) (screen, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.answerSecondControlLocked(ctx)
}

func (s *liveSession) answerSecondControlLocked(ctx context.Context) (screen, error) {
	if s.conn == nil || !s.state.screen.ControlPending || s.controlReplayCount != 1 {
		return screen{}, errors.New("second control research reply requires the pending SE38-entry call")
	}
	requestItem, ok := s.state.latest(diag.ItemAPPL, 0x08, 0x00)
	if !ok {
		return screen{}, errors.New("pending frame has no RFC_TR.00 request")
	}
	request, err := decodeControlRequest(requestItem.Value)
	if err != nil {
		return screen{}, err
	}
	params, err := buildSecondA4HInlineParams(requestItem.Value)
	if err != nil {
		return screen{}, err
	}
	plainValues, err := buildSecondA4HValuePool(request)
	if err != nil {
		return screen{}, err
	}
	values, err := compressControlLZH(plainValues)
	if err != nil {
		return screen{}, err
	}
	slack := 2
	switch os.Getenv("SAP_DIAG_SECOND_CODEC_MODE") {
	case "", "go":
	case "native":
		path := os.Getenv("SAP_DIAG_CONTROL_TEMPLATE_2")
		if !filepath.IsAbs(path) {
			return screen{}, errors.New("set SAP_DIAG_CONTROL_TEMPLATE_2 to an absolute path for native second codec mode")
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return screen{}, err
		}
		msg, err := diag.ParseMessage(data, false)
		if err != nil {
			return screen{}, err
		}
		var captured []byte
		for _, it := range diag.ParseItems(msg.Body) {
			if (it.Type == diag.ItemAPPL || it.Type == diag.ItemAPPL4) && it.ID == 0x08 && it.SID == 0x01 {
				captured = it.Value
				break
			}
		}
		values, err = extractControlCompressedTable(captured, "VARS")
		if err != nil {
			return screen{}, err
		}
		slack = 0
	default:
		return screen{}, errors.New("unknown SAP_DIAG_SECOND_CODEC_MODE")
	}
	if raw := os.Getenv("SAP_DIAG_SECOND_VALUES_SLACK"); raw != "" {
		slack, err = strconv.Atoi(raw)
		if err != nil || slack < 0 || slack > 32 {
			return screen{}, errors.New("SAP_DIAG_SECOND_VALUES_SLACK must be between 0 and 32")
		}
	}
	values = append(values, make([]byte, slack)...)
	counter, ok := s.state.latest(diag.ItemAPPL, 0x04, 0x26)
	if !ok {
		return screen{}, errors.New("pending request has no ST_USER counter")
	}
	local, ok := s.conn.LocalAddr().(*net.TCPAddr)
	if !ok {
		return screen{}, errors.New("DIAG connection has no TCP frontend address")
	}
	payload, err := buildSecondA4HReplyFrame(counter, local.IP.String(), params, values, request.tables)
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
	if err := writeNI(s.conn, payload); err != nil {
		s.conn.Close()
		s.conn = nil
		return screen{}, err
	}
	s.controlReplayCount++
	s.state.screen.ControlPending = false
	s.state.screen.ControlBytes = 0
	s.state.screen.Diagnostic = ""
	return s.readResponse(false)
}

// answerSmallControlResearch acknowledges the observed value-only call after
// an SE38 editor function such as Back or Save. The next frontend call, if any,
// remains separately modeled.
func (s *liveSession) answerSmallControlResearch(ctx context.Context) (screen, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conn == nil || !s.state.screen.ControlPending || s.controlReplayCount != 6 {
		return screen{}, errors.New("small control reply requires a pending post-editor function call")
	}
	requestItem, ok := s.state.latest(diag.ItemAPPL, 0x08, 0x00)
	if !ok {
		return screen{}, errors.New("pending frame has no RFC_TR.00 request")
	}
	request, err := decodeControlRequest(requestItem.Value)
	if err != nil {
		return screen{}, err
	}
	params, err := buildSmallA4HInlineParams(requestItem.Value)
	if err != nil {
		return screen{}, err
	}
	plainValues, err := buildSmallA4HValuePool(request)
	if err != nil {
		return screen{}, err
	}
	values, err := compressControlLZH(plainValues)
	if err != nil {
		return screen{}, err
	}
	values = append(values, 0, 0)
	counter, ok := s.state.latest(diag.ItemAPPL, 0x04, 0x26)
	if !ok {
		return screen{}, errors.New("pending request has no ST_USER counter")
	}
	local, ok := s.conn.LocalAddr().(*net.TCPAddr)
	if !ok {
		return screen{}, errors.New("DIAG connection has no TCP frontend address")
	}
	payload, err := buildSecondA4HReplyFrame(counter, local.IP.String(), params, values, request.tables)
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
	if err := writeNI(s.conn, payload); err != nil {
		s.conn.Close()
		s.conn = nil
		return screen{}, err
	}
	s.controlReplayCount++
	s.state.screen.ControlPending = false
	s.state.screen.ControlBytes = 0
	s.state.screen.Diagnostic = ""
	return s.readResponse(false)
}

// answerCreateControlResearch answers the compact object call encountered
// immediately after SE38 Create. It is limited to the observed A4H shape.
func (s *liveSession) answerCreateControlResearch(ctx context.Context) (screen, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.answerCreateControlLocked(ctx)
}

func (s *liveSession) answerCreateControlLocked(ctx context.Context) (screen, error) {
	if s.conn == nil || !s.state.screen.ControlPending || s.controlReplayCount != 2 {
		return screen{}, errors.New("create control reply requires the pending first SE38 Create call")
	}
	requestItem, ok := s.state.latest(diag.ItemAPPL, 0x08, 0x00)
	if !ok {
		return screen{}, errors.New("pending frame has no RFC_TR.00 request")
	}
	request, err := decodeControlRequest(requestItem.Value)
	if err != nil {
		return screen{}, err
	}
	paramsPlain, valuesPlain, err := buildCreateA4HResults(request, s.controlHandles)
	if err != nil {
		return screen{}, err
	}
	params, err := compressControlLZH(paramsPlain)
	if err != nil {
		return screen{}, err
	}
	values, err := compressControlLZH(valuesPlain)
	if err != nil {
		return screen{}, err
	}
	params = append(params, 0, 0)
	values = append(values, 0, 0)
	counter, ok := s.state.latest(diag.ItemAPPL, 0x04, 0x26)
	if !ok {
		return screen{}, errors.New("pending request has no ST_USER counter")
	}
	local, ok := s.conn.LocalAddr().(*net.TCPAddr)
	if !ok {
		return screen{}, errors.New("DIAG connection has no TCP frontend address")
	}
	payload, err := buildControlReplyFrameWithTables(counter, local.IP.String(), params, values, request.tables)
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
	if err := writeNI(s.conn, payload); err != nil {
		s.conn.Close()
		s.conn = nil
		return screen{}, err
	}
	s.controlReplayCount++
	s.state.screen.ControlPending = false
	s.state.screen.ControlBytes = 0
	s.state.screen.Diagnostic = ""
	return s.readResponse(false)
}

// answerThirdControlResearch responds to the three-verb GUI feature call.
// A compact editor-capability SVARS list is the default frontend profile.
func (s *liveSession) answerThirdControlResearch(ctx context.Context) (screen, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.answerThirdControlLocked(ctx)
}

func (s *liveSession) answerThirdControlLocked(ctx context.Context) (screen, error) {
	if s.conn == nil || !s.state.screen.ControlPending || s.controlHandles == nil {
		return screen{}, errors.New("GUI features reply requires a pending frontend call and established handles")
	}
	requestItem, ok := s.state.latest(diag.ItemAPPL, 0x08, 0x00)
	if !ok {
		return screen{}, errors.New("pending frame has no RFC_TR.00 request")
	}
	request, err := decodeControlRequest(requestItem.Value)
	if err != nil {
		return screen{}, err
	}
	paramsPlain, valuesPlain, err := buildThirdA4HResults(request, s.controlHandles)
	if err != nil {
		return screen{}, err
	}
	svars := buildThirdA4HSVars(thirdA4HEditorFeatures)
	if os.Getenv("SAP_DIAG_THIRD_SVARS_MODE") == "minimal" {
		svars = []byte(thirdA4HMinimalSVars)
	} else if os.Getenv("SAP_DIAG_THIRD_SVARS_MODE") == "captured" {
		path := os.Getenv("SAP_DIAG_CONTROL_TEMPLATE_3")
		if !filepath.IsAbs(path) {
			return screen{}, errors.New("set SAP_DIAG_CONTROL_TEMPLATE_3 to an absolute path for captured SVARS mode")
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return screen{}, err
		}
		msg, err := diag.ParseMessage(data, false)
		if err != nil {
			return screen{}, err
		}
		for _, it := range diag.ParseItems(msg.Body) {
			if (it.Type == diag.ItemAPPL || it.Type == diag.ItemAPPL4) && it.ID == 0x08 && it.SID == 0x01 {
				start := bytes.Index(it.Value, []byte("<SVARS>"))
				end := bytes.Index(it.Value, []byte("</SVARS>"))
				if start < 0 || end < start {
					return screen{}, errors.New("third answer capture lacks SVARS XML")
				}
				svars = append([]byte(nil), it.Value[start:end+len("</SVARS>")]...)
				break
			}
		}
	} else if mode := os.Getenv("SAP_DIAG_THIRD_SVARS_MODE"); mode != "" && mode != "abapeditor" {
		return screen{}, errors.New("unknown SAP_DIAG_THIRD_SVARS_MODE")
	}
	params, err := compressControlLZH(paramsPlain)
	if err != nil {
		return screen{}, err
	}
	values, err := compressControlLZH(valuesPlain)
	if err != nil {
		return screen{}, err
	}
	params = append(params, 0, 0)
	values = append(values, 0, 0)
	counter, ok := s.state.latest(diag.ItemAPPL, 0x04, 0x26)
	if !ok {
		return screen{}, errors.New("pending request has no ST_USER counter")
	}
	local, ok := s.conn.LocalAddr().(*net.TCPAddr)
	if !ok {
		return screen{}, errors.New("DIAG connection has no TCP frontend address")
	}
	payload, err := buildThirdA4HReplyFrame(counter, local.IP.String(), svars, params, values, request.tables)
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
	if err := writeNI(s.conn, payload); err != nil {
		s.conn.Close()
		s.conn = nil
		return screen{}, err
	}
	s.controlReplayCount++
	s.state.screen.ControlPending = false
	s.state.screen.ControlBytes = 0
	s.state.screen.Diagnostic = ""
	return s.readResponse(false)
}

// answerFourthControlResearch generates the observed editor-control setup
// reply, including the theme palette and URL-derived EXPORT_XML parameter.
func (s *liveSession) answerFourthControlResearch(ctx context.Context) (screen, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.answerFourthControlLocked(ctx)
}

func (s *liveSession) answerFourthControlLocked(ctx context.Context) (screen, error) {
	if s.conn == nil || !s.state.screen.ControlPending || s.controlHandles == nil {
		return screen{}, errors.New("editor setup reply requires a pending frontend call and established handles")
	}
	requestItem, ok := s.state.latest(diag.ItemAPPL, 0x08, 0x00)
	if !ok {
		return screen{}, errors.New("pending frame has no RFC_TR.00 request")
	}
	request, err := decodeControlRequest(requestItem.Value)
	if err != nil {
		return screen{}, err
	}
	paramsPlain, valuesPlain, xml, err := buildFourthA4HResults(request, s.controlHandles)
	if err != nil {
		return screen{}, err
	}
	params, err := compressControlLZH(paramsPlain)
	if err != nil {
		return screen{}, err
	}
	values, err := compressControlLZH(valuesPlain)
	if err != nil {
		return screen{}, err
	}
	params = append(params, 0, 0)
	values = append(values, 0, 0)
	counter, ok := s.state.latest(diag.ItemAPPL, 0x04, 0x26)
	if !ok {
		return screen{}, errors.New("pending request has no ST_USER counter")
	}
	local, ok := s.conn.LocalAddr().(*net.TCPAddr)
	if !ok {
		return screen{}, errors.New("DIAG connection has no TCP frontend address")
	}
	payload, err := buildControlReplyFrameWithExportXML(counter, local.IP.String(), xml,
		params, values, request.tables)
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
	if err := writeNI(s.conn, payload); err != nil {
		s.conn.Close()
		s.conn = nil
		return screen{}, err
	}
	s.controlReplayCount++
	s.state.screen.ControlPending = false
	s.state.screen.ControlBytes = 0
	s.state.screen.Diagnostic = ""
	return s.readResponse(false)
}

// answerSixthControlResearch completes the observed read-only SE38 document
// setup using the source carried in its pending request.
func (s *liveSession) answerSixthControlResearch(ctx context.Context, program string) (screen, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.answerSixthControlLocked(ctx, program)
}

func (s *liveSession) answerSixthControlLocked(ctx context.Context, program string) (screen, error) {
	if s.conn == nil || !s.state.screen.ControlPending || s.controlHandles == nil ||
		(s.controlReplayCount != 5 && s.lastReplyProfile != "a4h_editor_no_table") {
		return screen{}, errors.New("editor document reply requires the completed editor setup sequence")
	}
	requestItem, ok := s.state.latest(diag.ItemAPPL, 0x08, 0x00)
	if !ok {
		return screen{}, errors.New("pending frame has no RFC_TR.00 request")
	}
	source, err := decodeReportSource([]diag.Item{requestItem}, program)
	if err != nil {
		return screen{}, err
	}
	request, err := decodeControlRequest(requestItem.Value)
	if err != nil {
		return screen{}, err
	}
	paramsPlain, valuesPlain, err := buildSixthA4HResults(request, s.controlHandles)
	if err != nil {
		return screen{}, err
	}
	xml, err := buildSixthA4HExportXML(request, source.Source)
	if err != nil {
		return screen{}, err
	}
	params, err := compressControlLZH(paramsPlain)
	if err != nil {
		return screen{}, err
	}
	values, err := compressControlLZH(valuesPlain)
	if err != nil {
		return screen{}, err
	}
	params = append(params, 0, 0)
	values = append(values, 0, 0)
	counter, ok := s.state.latest(diag.ItemAPPL, 0x04, 0x26)
	if !ok {
		return screen{}, errors.New("pending request has no ST_USER counter")
	}
	local, ok := s.conn.LocalAddr().(*net.TCPAddr)
	if !ok {
		return screen{}, errors.New("DIAG connection has no TCP frontend address")
	}
	payload, err := buildControlReplyFrameWithExportXML(counter, local.IP.String(), xml,
		params, values, request.tables)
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
	if err := writeNI(s.conn, payload); err != nil {
		s.conn.Close()
		s.conn = nil
		return screen{}, err
	}
	s.controlReplayCount++
	s.state.screen.ControlPending = false
	s.state.screen.ControlBytes = 0
	s.state.screen.Diagnostic = ""
	answer, err := s.readResponse(false)
	if err != nil {
		return screen{}, err
	}
	if !s.state.screen.ControlPending && screenHasField(answer, "SOURCE_ID") {
		s.editorState = &frontendEditorState{
			program: source.Program, source: source.Source,
			renderedRevision: revisionForItems(s.state.screenItems,
				s.state.bulkItems, s.state.recentItems, false),
		}
	}
	return answer, nil
}

// answerNoTableControlResearch sends a generated RFC_TR.01 for the fifth,
// no-table editor setup call observed on A4H. Earlier control calls still
// require their own reply implementation or the research replay path.
func (s *liveSession) answerNoTableControlResearch(ctx context.Context) (screen, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.answerNoTableControlLocked(ctx)
}

func (s *liveSession) answerNoTableControlLocked(ctx context.Context) (screen, error) {
	if s.conn == nil || !s.state.screen.ControlPending {
		return screen{}, errors.New("no Control Framework request is pending")
	}
	if s.controlReplayCount != 4 && s.lastReplyProfile != "a4h_editor_setup" {
		return screen{}, errors.New("no-table reply requires the completed editor setup callback")
	}
	request, ok := s.state.latest(diag.ItemAPPL, 0x08, 0x00)
	if !ok {
		return screen{}, errors.New("pending Control Framework request has no RFC_TR.00 item")
	}
	decoded, err := decodeControlRequest(request.Value)
	if err != nil || !isObservedEditorNoTableRequest(decoded, request.Value) {
		return screen{}, errors.New("pending Control Framework request is not the observed no-table form")
	}
	counter, ok := s.state.latest(diag.ItemAPPL, 0x04, 0x26)
	if !ok {
		return screen{}, errors.New("pending request has no ST_USER counter")
	}
	local, ok := s.conn.LocalAddr().(*net.TCPAddr)
	if !ok {
		return screen{}, errors.New("DIAG connection has no TCP frontend address")
	}
	payload, err := buildControlNoTableFrame(counter, local.IP.String())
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
	if err := writeNI(s.conn, payload); err != nil {
		s.conn.Close()
		s.conn = nil
		return screen{}, err
	}
	s.controlReplayCount++
	s.state.screen.ControlPending = false
	s.state.screen.ControlBytes = 0
	s.state.screen.Diagnostic = ""
	return s.readResponse(false)
}

type closeResult struct {
	Closed bool `json:"closed"`
}

type submitFieldsArgs struct {
	Fields map[string]string `json:"fields" jsonschema:"Visible editable ABAP dynpro field names mapped to ASCII values; invisible and protected fields are rejected"`
}

type okCodeArgs struct {
	Code             string            `json:"code" jsonschema:"SAP GUI OK-code or transaction command, for example /nSE38"`
	Fields           map[string]string `json:"fields,omitempty" jsonschema:"Optional visible editable dynpro fields to change with this OK-code"`
	ExpectedRevision string            `json:"expected_revision,omitempty" jsonschema:"Optional revision from diag_list_controls, checked before sending the OK-code"`
}

type functionArgs struct {
	Function int `json:"function" jsonschema:"SAP GUI function number advertised on the current screen, 0 through 99"`
}

func main() {
	probeOnly := flag.Bool("probe", false, "print the first screen as JSON and exit")
	publicOnly := flag.Bool("public", false, "expose only the simple SAP screen tools")
	capturePath := flag.String("summarize-capture", "", "print sanitized DIAG item shapes from a sensitive relay JSONL capture")
	flag.Parse()
	if *capturePath != "" {
		if err := summarizeCapture(*capturePath); err != nil {
			log.Fatal(err)
		}
		return
	}
	addr := os.Getenv("SAP_DIAG_ADDR")
	if addr == "" {
		addr = "127.0.0.1:3200"
	}
	if *probeOnly {
		s, err := probe(context.Background(), addr)
		if err != nil {
			log.Fatal(err)
		}
		if err := json.NewEncoder(os.Stdout).Encode(s); err != nil {
			log.Fatal(err)
		}
		return
	}
	server := mcp.NewServer(&mcp.Implementation{Name: "mcp-sap-diag", Version: "0.1.0"}, nil)
	var live liveSession
	registerSAPUITools(server, &live, addr)
	// FLUJO's public MCP connection exposes the exploratory screen API. Existing
	// protocol smokes and research clients keep the detailed tools by default.
	if !*publicOnly && os.Getenv("SAP_DIAG_PUBLIC_TOOLS") != "1" {
		var directMu sync.Mutex
		mcp.AddTool(server, &mcp.Tool{
			Name:        "diag_probe_screen",
			Description: "Open a read-only SAP GUI DIAG connection and return the initial dynpro screen. No login or transaction is performed.",
		}, func(ctx context.Context, _ *mcp.CallToolRequest, _ probeArgs) (*mcp.CallToolResult, screen, error) {
			s, err := probe(ctx, addr)
			return nil, s, err
		})
		mcp.AddTool(server, &mcp.Tool{
			Name:        "diag_open_session",
			Description: "Open and retain a direct SAP GUI DIAG connection. Returns the initial screen; does not log in.",
		}, func(ctx context.Context, _ *mcp.CallToolRequest, _ probeArgs) (*mcp.CallToolResult, screen, error) {
			s, err := live.open(ctx, addr)
			return nil, s, err
		})
		mcp.AddTool(server, &mcp.Tool{
			Name:        "diag_get_screen",
			Description: "Return the last screen from the current DIAG connection without sending an action.",
		}, func(_ context.Context, _ *mcp.CallToolRequest, _ probeArgs) (*mcp.CallToolResult, screen, error) {
			s, err := live.current()
			return nil, s, err
		})
		mcp.AddTool(server, &mcp.Tool{
			Name:        "diag_inspect_control_research",
			Description: "Research-only: summarize a pending Control Framework RFC_TR.00 call without exposing its value pool or raw wire data.",
		}, func(_ context.Context, _ *mcp.CallToolRequest, _ probeArgs) (*mcp.CallToolResult, controlSummary, error) {
			summary, err := live.inspectControl()
			return nil, summary, err
		})
		mcp.AddTool(server, &mcp.Tool{
			Name:        "diag_read_callback_operations",
			Description: "Read a bounded page of server-to-frontend Control Framework verbs and PARAMS slot references from the pending live RFC_TR.00 callback. Requires the current inventory revision. The operation names are wire structure, not decoded GUI widgets or an executable callback model.",
		}, func(_ context.Context, _ *mcp.CallToolRequest, args callbackOperationsArgs) (*mcp.CallToolResult, callbackOperationsPage, error) {
			page, err := live.readCallbackOperations(args)
			return nil, page, err
		})
		mcp.AddTool(server, &mcp.Tool{
			Name:        "diag_read_callback_parameter",
			Description: "Read one pending Control Framework operation's PARAMS descriptor and referenced VARS value record. Returns exact bounded wire hex and printable ASCII when present; no frontend or widget semantics are inferred. Requires the current inventory revision.",
		}, func(_ context.Context, _ *mcp.CallToolRequest, args callbackParameterArgs) (*mcp.CallToolResult, callbackParameterRecord, error) {
			record, err := live.readCallbackParameter(args)
			return nil, record, err
		})
		mcp.AddTool(server, &mcp.Tool{
			Name:        "diag_read_callback_stream",
			Description: "Read at most 4096 decompressed bytes from one pending RFC_TR.00 table stream as hex. The stream index comes from pending_call.summary.streams. Requires the inventory revision; no table row or widget semantics are inferred.",
		}, func(_ context.Context, _ *mcp.CallToolRequest, args callbackStreamArgs) (*mcp.CallToolResult, callbackStreamPage, error) {
			page, err := live.readCallbackStream(args)
			return nil, page, err
		})
		mcp.AddTool(server, &mcp.Tool{
			Name:        "diag_list_callback_queue_objects",
			Description: "List bounded RFC_QUEUE row groups in the pending callback and their observed SAPR3 URL/parameter links. The row layout was verified against live headless and native A4H traces; object payload, ALV cells, and frontend actions remain uninterpreted. Requires the inventory revision.",
		}, func(_ context.Context, _ *mcp.CallToolRequest, args callbackQueueListArgs) (*mcp.CallToolResult, callbackQueueList, error) {
			page, err := live.listCallbackQueueObjects(args)
			return nil, page, err
		})
		mcp.AddTool(server, &mcp.Tool{
			Name:        "diag_read_callback_queue_object",
			Description: "Read at most 4096 joined payload bytes from one pending RFC_QUEUE row group as hex. Includes row padding and makes no claim about widget data. Requires the inventory revision.",
		}, func(_ context.Context, _ *mcp.CallToolRequest, args callbackQueueReadArgs) (*mcp.CallToolResult, callbackQueuePage, error) {
			page, err := live.readCallbackQueueObject(args)
			return nil, page, err
		})
		mcp.AddTool(server, &mcp.Tool{
			Name:        "diag_list_callback_grids",
			Description: "Discover validated field catalogs and cell packets inside a pending RFC_QUEUE callback. Record and cell widths are derived from the wire and checked against row markers. This is a read-only data preview, not a rendered or actionable grid. Requires the inventory revision.",
		}, func(_ context.Context, _ *mcp.CallToolRequest, args callbackGridListArgs) (*mcp.CallToolResult, callbackGridList, error) {
			list, err := live.listCallbackGrids(args)
			return nil, list, err
		})
		mcp.AddTool(server, &mcp.Tool{
			Name:        "diag_read_callback_grid_rows",
			Description: "Read up to 20 rows of a validated pending grid packet, including column names, raw colour fields, and explicit missing or unsupported cells. No frontend action is inferred. Requires the inventory revision.",
		}, func(_ context.Context, _ *mcp.CallToolRequest, args callbackGridRowsArgs) (*mcp.CallToolResult, callbackGridRowsPage, error) {
			page, err := live.readCallbackGridRows(args)
			return nil, page, err
		})
		mcp.AddTool(server, &mcp.Tool{
			Name:        "diag_read_grid_rows",
			Description: "Read up to 20 rows from a grid control shown by diag_list_controls after SAP accepted the Control Framework callback sequence. Requires its control ID and current screen revision. Cells with unsupported text expose raw prefixes; selection and editing remain unavailable.",
		}, func(_ context.Context, _ *mcp.CallToolRequest, args uiGridRowsArgs) (*mcp.CallToolResult, callbackGridRowsPage, error) {
			page, err := live.readDisplayedGridRows(args)
			return nil, page, err
		})
		mcp.AddTool(server, &mcp.Tool{
			Name:        "diag_read_dynpro_rows",
			Description: "Read up to 20 rows from a revision-bound positioned dynpro row group discovered in the control inventory. Rows are inferred only from repeated columns; headers, table identity and row actions are unknown. Individual cell IDs retain bounded wire readback.",
		}, func(_ context.Context, _ *mcp.CallToolRequest, args uiDynproRowsArgs) (*mcp.CallToolResult, uiDynproRowsPage, error) {
			page, err := live.readDynproRows(args)
			return nil, page, err
		})
		mcp.AddTool(server, &mcp.Tool{
			Name:        "diag_probe_callback_handle_plan_research",
			Description: "Research-only read-only probe: match result types to native A4H, simulate handles, derive native-validated SaveDataToUrl and SetRowHeight values, and check whether a logical PARAMS/VARS result pool can be built. It does not execute queued objects, generate EXPORT_XML, answer the callback, or establish widget actions.",
		}, func(_ context.Context, _ *mcp.CallToolRequest, args controlPlanArgs) (*mcp.CallToolResult, controlPlanProbe, error) {
			probe, err := live.probeControlPlan(args)
			return nil, probe, err
		})
		mcp.AddTool(server, &mcp.Tool{
			Name:        "diag_inspect_small_control_research",
			Description: "Research-only: inspect up to four value and descriptor records of a pending small Control Framework call.",
		}, func(_ context.Context, _ *mcp.CallToolRequest, _ probeArgs) (*mcp.CallToolResult, controlSmallProbe, error) {
			probe, err := live.inspectSmallControl()
			return nil, probe, err
		})
		mcp.AddTool(server, &mcp.Tool{
			Name:        "diag_close_session",
			Description: "Close the current DIAG TCP connection.",
		}, func(_ context.Context, _ *mcp.CallToolRequest, _ probeArgs) (*mcp.CallToolResult, closeResult, error) {
			err := live.close()
			return nil, closeResult{Closed: err == nil}, err
		})
		mcp.AddTool(server, &mcp.Tool{
			Name:        "diag_press_enter",
			Description: "Send a password-free Enter PAI on the current DIAG screen and return the response screen or status. This does not edit fields.",
		}, func(ctx context.Context, _ *mcp.CallToolRequest, _ probeArgs) (*mcp.CallToolResult, screen, error) {
			s, err := live.submit(ctx, nil, false)
			return nil, s, err
		})
		mcp.AddTool(server, &mcp.Tool{
			Name:        "diag_submit_fields",
			Description: "Submit visible editable dynpro fields by ABAP name with Enter. Use a separate credential flow for password fields.",
		}, func(ctx context.Context, _ *mcp.CallToolRequest, args submitFieldsArgs) (*mcp.CallToolResult, screen, error) {
			s, err := live.submit(ctx, args.Fields, false)
			return nil, s, err
		})
		mcp.AddTool(server, &mcp.Tool{
			Name:        "diag_list_controls",
			Description: "List current DIAG dynpro controls, classic ABAP list runs, menus, status functions, and validated editor/grid controls with screen-local IDs, text, state, actions, and revision. Pending callbacks and undecoded bulk data expose structured metadata and bounded wire regions; unsupported actions are withheld.",
		}, func(_ context.Context, _ *mcp.CallToolRequest, _ probeArgs) (*mcp.CallToolResult, uiSnapshot, error) {
			snapshot, err := live.listControls()
			return nil, snapshot, err
		})
		mcp.AddTool(server, &mcp.Tool{
			Name:        "diag_respond_pending_callback",
			Description: "Answer a pending RFC_TR callback only when diag_list_controls advertises its respond action and an exact live A4H-accepted reply profile. Requires the current revision and any required_arguments shown on the pending call; the editor document profile requires program. Unknown callbacks stay read-only with bounded wire access.",
		}, func(ctx context.Context, _ *mcp.CallToolRequest, args pendingCallbackReplyArgs) (*mcp.CallToolResult, uiSnapshot, error) {
			snapshot, err := live.respondPendingCallback(ctx, args)
			return nil, snapshot, err
		})
		mcp.AddTool(server, &mcp.Tool{
			Name:        "diag_read_data_provider_scalar",
			Description: "Read one named scalar from a pending RFC_TR DataProvider request by exact inventory name and revision. Returns bounded observed hex and printable ASCII when available; no application meaning is inferred.",
		}, func(_ context.Context, _ *mcp.CallToolRequest, args dataProviderScalarArgs) (*mcp.CallToolResult, dataProviderValue, error) {
			value, err := live.readDataProviderScalar(args)
			return nil, value, err
		})
		mcp.AddTool(server, &mcp.Tool{
			Name:        "diag_read_data_provider_row",
			Description: "Read one simple uncompressed RFC_TR DataProvider table row by exact inventory name, one-based row, and revision. Returns bounded observed hex and printable ASCII; unsupported row framing reports a limitation and remains available through diag_read_wire_region.",
		}, func(_ context.Context, _ *mcp.CallToolRequest, args dataProviderRowArgs) (*mcp.CallToolResult, dataProviderValue, error) {
			value, err := live.readDataProviderRow(args)
			return nil, value, err
		})
		mcp.AddTool(server, &mcp.Tool{
			Name:        "diag_read_control",
			Description: "Read one current DIAG control by ID and expected screen revision. Invisible field values are redacted.",
		}, func(_ context.Context, _ *mcp.CallToolRequest, args uiControlIDArgs) (*mcp.CallToolResult, uiControl, error) {
			control, err := live.readControl(args)
			return nil, control, err
		})
		mcp.AddTool(server, &mcp.Tool{
			Name:        "diag_read_control_wire",
			Description: "Read a bounded page of an observed dynpro atom by control ID and screen revision. Invisible controls remain redacted. Malformed atom tails return length and SHA-256 by default; allow_unparsed explicitly reveals their raw bytes, which may contain invisible values. Nothing is stored.",
		}, func(_ context.Context, _ *mcp.CallToolRequest, args uiAtomWireArgs) (*mcp.CallToolResult, uiAtomWirePage, error) {
			page, err := live.readControlWire(args)
			return nil, page, err
		})
		mcp.AddTool(server, &mcp.Tool{
			Name:        "diag_read_classic_list_lines",
			Description: "Read a page of positioned text and box runs from the current classic ABAP list. Rows and columns are zero-based; eligible text runs advertise click when the live GUI status offers Choose.",
		}, func(_ context.Context, _ *mcp.CallToolRequest, args classicListReadArgs) (*mcp.CallToolResult, classicListPage, error) {
			page, err := live.readClassicListLines(args)
			return nil, page, err
		})
		mcp.AddTool(server, &mcp.Tool{
			Name:        "diag_read_classic_list_runs",
			Description: "Page through every positioned classic ABAP list run in wire order, including those beyond the first 512 controls in diag_list_controls. Each run has a stable screen-local ID and advertises click only when Choose is available; use diag_click_control with that ID and the same revision.",
		}, func(_ context.Context, _ *mcp.CallToolRequest, args classicListRunsArgs) (*mcp.CallToolResult, classicListRunsPage, error) {
			page, err := live.readClassicListRuns(args)
			return nil, page, err
		})
		mcp.AddTool(server, &mcp.Tool{
			Name:        "diag_read_wire_record_groups",
			Description: "Read the read_rows action of a repeated_text_groups control from the current Control Framework bulk transfer. Group phase may cross GUI rows; this is structural evidence, not a decoded or clickable widget.",
		}, func(_ context.Context, _ *mcp.CallToolRequest, args wireTableRowsArgs) (*mcp.CallToolResult, wireTablePage, error) {
			page, err := live.readWireTableRows(args)
			return nil, page, err
		})
		mcp.AddTool(server, &mcp.Tool{
			Name:        "diag_read_wire_region",
			Description: "Read at most 4096 bytes of an observed server-to-frontend RFC_TR callback, bulk transfer, or active MNUENTRY GUI-status item as hex. Requires the inventory revision and returns total length and SHA-256. Wire data may contain sensitive business content; no capture is stored.",
		}, func(_ context.Context, _ *mcp.CallToolRequest, args wireRegionReadArgs) (*mcp.CallToolResult, wireRegionPage, error) {
			page, err := live.readWireRegion(args)
			return nil, page, err
		})
		mcp.AddTool(server, &mcp.Tool{
			Name:        "diag_click_control",
			Description: "Click a supported current top-level or nested menu leaf, status function, dynpro button, radio, checkbox, or classic-list text run by ID and expected screen revision; return the next control inventory.",
		}, func(ctx context.Context, _ *mcp.CallToolRequest, args uiControlIDArgs) (*mcp.CallToolResult, uiSnapshot, error) {
			snapshot, err := live.clickControl(ctx, args)
			return nil, snapshot, err
		})
		mcp.AddTool(server, &mcp.Tool{
			Name:        "diag_set_control_text",
			Description: "Set one visible editable dynpro input by control ID and expected screen revision, submit Enter, and return the next control inventory.",
		}, func(ctx context.Context, _ *mcp.CallToolRequest, args uiSetTextArgs) (*mcp.CallToolResult, uiSnapshot, error) {
			snapshot, err := live.setControlText(ctx, args)
			return nil, snapshot, err
		})
		mcp.AddTool(server, &mcp.Tool{
			Name:        "diag_replace_editor_text",
			Description: "Replace the complete text of an editor control that advertises replace_text. For a changed buffer, uses the current revision-checked A4H Change editor and observed DIAG Save callbacks, closes that session, and verifies the saved source through a fresh DIAG readback. An already matching buffer remains in the open session. Limited to existing Z or Y reports; optional expected_sha256 guards the current editor buffer.",
		}, func(ctx context.Context, _ *mcp.CallToolRequest, args uiReplaceEditorTextArgs) (*mcp.CallToolResult, writeReportResult, error) {
			directMu.Lock()
			defer directMu.Unlock()
			result, err := live.replaceEditorText(ctx, addr, args)
			return nil, result, err
		})
		mcp.AddTool(server, &mcp.Tool{
			Name:        "diag_submit_controls",
			Description: "Submit multiple visible dynpro input controls in one PAI, optionally activating one advertised dynpro button or GUI status function. Requires the inventory revision; a GUI status function cannot accompany changed fields.",
		}, func(ctx context.Context, _ *mcp.CallToolRequest, args uiSubmitArgs) (*mcp.CallToolResult, uiSnapshot, error) {
			snapshot, err := live.submitControls(ctx, args)
			return nil, snapshot, err
		})
		mcp.AddTool(server, &mcp.Tool{
			Name:        "diag_select_control_key",
			Description: "Select a named dynpro dropdown by its one-byte SAP GUI key and expected screen revision. Dropdown option enumeration is not decoded yet.",
		}, func(ctx context.Context, _ *mcp.CallToolRequest, args uiSelectKeyArgs) (*mcp.CallToolResult, uiSnapshot, error) {
			snapshot, err := live.selectControlKey(ctx, args)
			return nil, snapshot, err
		})
		mcp.AddTool(server, &mcp.Tool{
			Name:        "diag_send_okcode",
			Description: "Send an ASCII SAP GUI OK-code on the current DIAG dynpro and return the next screen or pending Control Framework request. Pass expected_revision to bind the command to a listed screen.",
		}, func(ctx context.Context, _ *mcp.CallToolRequest, args okCodeArgs) (*mcp.CallToolResult, screen, error) {
			if args.Code == "" {
				return nil, screen{}, errors.New("OK-code is required")
			}
			s, err := live.submitWithActionExpected(ctx, args.Fields, false, args.Code, -1, args.ExpectedRevision)
			return nil, s, err
		})
		mcp.AddTool(server, &mcp.Tool{
			Name:        "diag_fire_function_research",
			Description: "Research-only: fire an SAP GUI function number through DIAG UI_EVENT_SOURCE using the current dynpro's input cursor. Use a function advertised in the returned menu; no source edit is implied.",
		}, func(ctx context.Context, _ *mcp.CallToolRequest, args functionArgs) (*mcp.CallToolResult, screen, error) {
			s, err := live.fireFunction(ctx, args.Function)
			return nil, s, err
		})
		mcp.AddTool(server, &mcp.Tool{
			Name:        "diag_select_menu_item_research",
			Description: "Research-only: select a visible, non-submenu SAP GUI menu item by exact menu and item title using the live menu position. This can invoke SAP actions; inspect the current screen first.",
		}, func(ctx context.Context, _ *mcp.CallToolRequest, args menuItemArgs) (*mcp.CallToolResult, screen, error) {
			s, err := live.selectMenuItemResearch(ctx, args)
			return nil, s, err
		})
		mcp.AddTool(server, &mcp.Tool{
			Name:        "diag_select_radio_research",
			Description: "Research-only: select a visible radio button by ABAP field name on the topmost dynpro, sending changed state atoms with Enter.",
		}, func(ctx context.Context, _ *mcp.CallToolRequest, args radioArgs) (*mcp.CallToolResult, screen, error) {
			s, err := live.selectRadioResearch(ctx, args)
			return nil, s, err
		})
		mcp.AddTool(server, &mcp.Tool{
			Name:        "diag_inspect_function_labels_research",
			Description: "Research-only: list SAP GUI function numbers and captions advertised on the current DIAG screen.",
		}, func(_ context.Context, _ *mcp.CallToolRequest, _ probeArgs) (*mcp.CallToolResult, map[string]string, error) {
			live.mu.Lock()
			defer live.mu.Unlock()
			if live.conn == nil {
				return nil, nil, errors.New("no DIAG session is open")
			}
			labels := map[string]string{}
			for number, caption := range diag.FunctionLabels(live.state.screenItems) {
				labels[strconv.Itoa(number)] = caption
			}
			return nil, labels, nil
		})
		mcp.AddTool(server, &mcp.Tool{
			Name:        "diag_confirm_request_lookup_research",
			Description: "Research-only: confirm the current SE09 Display Individually popup for a matching request ID using its modal DIAG session token.",
		}, func(ctx context.Context, _ *mcp.CallToolRequest, args requestIDArgs) (*mcp.CallToolResult, screen, error) {
			s, err := live.confirmRequestLookupResearch(ctx, args)
			return nil, s, err
		})
		mcp.AddTool(server, &mcp.Tool{
			Name:        "diag_answer_compact_object_research",
			Description: "Research-only: answer one observed three-parameter A4H frontend object callback with the generated inline-PARAMS profile, then read the next dynpro.",
		}, func(ctx context.Context, _ *mcp.CallToolRequest, _ probeArgs) (*mcp.CallToolResult, screen, error) {
			s, err := live.answerCompactObjectResearch(ctx)
			return nil, s, err
		})
		mcp.AddTool(server, &mcp.Tool{
			Name:        "diag_collect_transport_chunks_research",
			Description: "Research-only: answer a pending compact SE09 frontend callback, poll its bulk chunks, and decode complete request ID, owner, and description triples.",
		}, func(ctx context.Context, _ *mcp.CallToolRequest, _ probeArgs) (*mcp.CallToolResult, transportListResult, error) {
			result, err := live.collectTransportList(ctx, os.Getenv("SAP_DIAG_USER"))
			return nil, result, err
		})
		mcp.AddTool(server, &mcp.Tool{
			Name:        "diag_choose_local_object_research",
			Description: "Research-only: send the observed A4H Local Object popup PAI, with the package-field cursor and no changed field atom.",
		}, func(ctx context.Context, _ *mcp.CallToolRequest, _ probeArgs) (*mcp.CallToolResult, screen, error) {
			s, err := live.chooseLocalObjectResearch(ctx)
			return nil, s, err
		})
		mcp.AddTool(server, &mcp.Tool{
			Name:        "diag_open_activation_list_research",
			Description: "Research-only: send the observed A4H SE38 Program > Activate menu event from an open Change editor.",
		}, func(ctx context.Context, _ *mcp.CallToolRequest, _ probeArgs) (*mcp.CallToolResult, screen, error) {
			s, err := live.openActivationListResearch(ctx)
			return nil, s, err
		})
		mcp.AddTool(server, &mcp.Tool{
			Name:        "diag_confirm_activation_research",
			Description: "Research-only: confirm the selected object in the A4H inactive-objects popup.",
		}, func(ctx context.Context, _ *mcp.CallToolRequest, args reportSourceArgs) (*mcp.CallToolResult, screen, error) {
			s, err := live.confirmActivationResearch(ctx, args.Program)
			return nil, s, err
		})
		mcp.AddTool(server, &mcp.Tool{
			Name:        "diag_read_report_source",
			Description: "Decode the UTF-16LE ABAP report source carried by a pending SE38 editor Control Framework call. Requires an authenticated session already at the report display exchange.",
		}, func(_ context.Context, _ *mcp.CallToolRequest, args reportSourceArgs) (*mcp.CallToolResult, reportSource, error) {
			result, err := live.readReportSource(args.Program)
			return nil, result, err
		})
		mcp.AddTool(server, &mcp.Tool{
			Name:        "diag_inspect_source_research",
			Description: "Research-only: report compressed stream lengths, source-marker offsets, and a bounded UTF-16 preview from a pending editor call.",
		}, func(_ context.Context, _ *mcp.CallToolRequest, args reportSourceArgs) (*mcp.CallToolResult, sourceProbeResult, error) {
			result, err := live.inspectSourceResearch(args.Program)
			return nil, result, err
		})
		mcp.AddTool(server, &mcp.Tool{
			Name:        "diag_read_report_source_direct",
			Description: "Read an ABAP report through a fresh direct DIAG session and generated Control Framework replies. Currently verified on the local A4H GUI 7.40 SE38 display flow; credentials come from SAP_DIAG_USER and SAP_DIAG_PASSWORD in the server environment.",
		}, func(ctx context.Context, _ *mcp.CallToolRequest, args reportSourceArgs) (*mcp.CallToolResult, reportSource, error) {
			directMu.Lock()
			defer directMu.Unlock()
			var direct liveSession
			result, err := direct.readReportSourceDirect(ctx, addr, args.Program)
			return nil, result, err
		})
		mcp.AddTool(server, &mcp.Tool{
			Name:        "diag_create_local_report_direct",
			Description: "Create a new local Z or Y executable report through a fresh direct A4H DIAG SE38 session, then verify it by a fresh DIAG source read. The generated source is SAP's initial skeleton.",
		}, func(ctx context.Context, _ *mcp.CallToolRequest, args createReportArgs) (*mcp.CallToolResult, createReportResult, error) {
			directMu.Lock()
			defer directMu.Unlock()
			var direct liveSession
			result, err := direct.createLocalReportDirect(ctx, addr, args)
			return nil, result, err
		})
		mcp.AddTool(server, &mcp.Tool{
			Name:        "diag_write_report_source_direct",
			Description: "Replace the complete source of an existing Z or Y report through the modeled A4H DIAG SE38 Change and Save exchange, then verify with a fresh DIAG readback. Optional expected_sha256 guards against concurrent changes. ECC remains unverified.",
		}, func(ctx context.Context, _ *mcp.CallToolRequest, args writeReportArgs) (*mcp.CallToolResult, writeReportResult, error) {
			directMu.Lock()
			defer directMu.Unlock()
			var direct liveSession
			result, err := direct.writeReportSourceDirect(ctx, addr, args)
			return nil, result, err
		})
		mcp.AddTool(server, &mcp.Tool{
			Name:        "diag_activate_local_report_direct",
			Description: "Activate an existing local Z or Y report through the observed A4H SE38 DIAG menu and inactive-objects exchange, then verify active status and unchanged source in a fresh DIAG session. Optional expected_sha256 guards against concurrent changes; ECC remains unverified.",
		}, func(ctx context.Context, _ *mcp.CallToolRequest, args activateReportArgs) (*mcp.CallToolResult, activateReportResult, error) {
			directMu.Lock()
			defer directMu.Unlock()
			var direct liveSession
			result, err := direct.activateLocalReportDirect(ctx, addr, args)
			return nil, result, err
		})
		mcp.AddTool(server, &mcp.Tool{
			Name:        "diag_list_transport_requests_research",
			Description: "Read-only A4H SE09 Display Selection probe. Returns complete transport ID/owner/description rows decoded from the observed DIAG bulk/context chunks and flags incomplete rows. This is preliminary list decoding, not transport creation or release.",
		}, func(ctx context.Context, _ *mcp.CallToolRequest, _ probeArgs) (*mcp.CallToolResult, transportListResult, error) {
			directMu.Lock()
			defer directMu.Unlock()
			var direct liveSession
			result, err := direct.listTransportRequestsResearch(ctx, addr)
			return nil, result, err
		})
		mcp.AddTool(server, &mcp.Tool{
			Name:        "diag_create_workbench_request_research",
			Description: "Research-only A4H SE09 Workbench request creation. Sends Save once, then verifies the new request ID and exact description through an independent headless DIAG list read. Use a unique description. ECC remains unverified.",
		}, func(ctx context.Context, _ *mcp.CallToolRequest, args createWorkbenchRequestArgs) (*mcp.CallToolResult, createWorkbenchRequestResult, error) {
			directMu.Lock()
			defer directMu.Unlock()
			result, err := createWorkbenchRequestResearch(ctx, addr, args)
			return nil, result, err
		})
		mcp.AddTool(server, &mcp.Tool{
			Name:        "diag_logon",
			Description: "Attempt one SAP GUI DIAG logon using SAP_DIAG_USER and SAP_DIAG_PASSWORD from this server's environment. Never pass credentials as tool arguments.",
		}, func(ctx context.Context, _ *mcp.CallToolRequest, _ probeArgs) (*mcp.CallToolResult, screen, error) {
			user, password := os.Getenv("SAP_DIAG_USER"), os.Getenv("SAP_DIAG_PASSWORD")
			if user == "" || password == "" {
				return nil, screen{}, errors.New("set SAP_DIAG_USER and SAP_DIAG_PASSWORD in the MCP server environment")
			}
			values := map[string]string{"RSYST-BNAME": user, "RSYST-BCODE": password}
			if client := os.Getenv("SAP_DIAG_CLIENT"); client != "" {
				values["RSYST-MANDT"] = client
			}
			if language := os.Getenv("SAP_DIAG_LANGUAGE"); language != "" {
				values["RSYST-LANGU"] = language
			}
			s, err := live.submit(ctx, values, true)
			return nil, s, err
		})
		mcp.AddTool(server, &mcp.Tool{
			Name:        "diag_replay_control_research",
			Description: "Research-only: answer up to six pending RFC_TR.00 calls using SAP_DIAG_CONTROL_TEMPLATE and _2 through _6 from a local capture. Session-specific replay is fragile and not a general Control Framework implementation.",
		}, func(ctx context.Context, _ *mcp.CallToolRequest, _ probeArgs) (*mcp.CallToolResult, screen, error) {
			s, err := live.replayControlResearch(ctx)
			return nil, s, err
		})
		mcp.AddTool(server, &mcp.Tool{
			Name:        "diag_rebuild_first_control_research",
			Description: "Research-only: generate the observed first A4H RFC_TR.01 from the live request and a modeled GUI 7.40 frontend profile. Default mode needs no captured answer.",
		}, func(ctx context.Context, _ *mcp.CallToolRequest, _ probeArgs) (*mcp.CallToolResult, screen, error) {
			s, err := live.rebuildFirstControlResearch(ctx)
			return nil, s, err
		})
		mcp.AddTool(server, &mcp.Tool{
			Name:        "diag_answer_second_control_research",
			Description: "Research-only: generate the observed value-only A4H Control Framework reply after entering SE38. Default mode needs no captured answer.",
		}, func(ctx context.Context, _ *mcp.CallToolRequest, _ probeArgs) (*mcp.CallToolResult, screen, error) {
			s, err := live.answerSecondControlResearch(ctx)
			return nil, s, err
		})
		mcp.AddTool(server, &mcp.Tool{
			Name:        "diag_answer_small_control_research",
			Description: "Research-only: generate the observed two-value Control Framework acknowledgment after an SE38 editor function event.",
		}, func(ctx context.Context, _ *mcp.CallToolRequest, _ probeArgs) (*mcp.CallToolResult, screen, error) {
			s, err := live.answerSmallControlResearch(ctx)
			return nil, s, err
		})
		mcp.AddTool(server, &mcp.Tool{
			Name:        "diag_answer_third_control_research",
			Description: "Research-only: generate the observed A4H three-verb GUI features reply with a compact editor-capability profile. No captured answer is needed by default.",
		}, func(ctx context.Context, _ *mcp.CallToolRequest, _ probeArgs) (*mcp.CallToolResult, screen, error) {
			s, err := live.answerThirdControlResearch(ctx)
			return nil, s, err
		})
		mcp.AddTool(server, &mcp.Tool{
			Name:        "diag_answer_create_control_research",
			Description: "Research-only: answer the observed compact A4H frontend object call after SE38 Create.",
		}, func(ctx context.Context, _ *mcp.CallToolRequest, _ probeArgs) (*mcp.CallToolResult, screen, error) {
			s, err := live.answerCreateControlResearch(ctx)
			return nil, s, err
		})
		mcp.AddTool(server, &mcp.Tool{
			Name:        "diag_answer_fourth_control_research",
			Description: "Research-only: generate the observed A4H editor setup reply from the live request and modeled frontend theme, controls, and handles.",
		}, func(ctx context.Context, _ *mcp.CallToolRequest, _ probeArgs) (*mcp.CallToolResult, screen, error) {
			s, err := live.answerFourthControlResearch(ctx)
			return nil, s, err
		})
		mcp.AddTool(server, &mcp.Tool{
			Name:        "diag_answer_observed_gui_version_research",
			Description: "Research-only: answer the observed A4H nine-verb GetGuiVersion callback using native-derived logical results, GUI 7.40 geometry, and DIAG mode 1. Live A4H advances to a seven-verb callback; debugger interaction is not yet validated.",
		}, func(ctx context.Context, _ *mcp.CallToolRequest, _ probeArgs) (*mcp.CallToolResult, screen, error) {
			s, err := live.answerObservedGuiVersionResearch(ctx)
			return nil, s, err
		})
		mcp.AddTool(server, &mcp.Tool{
			Name:        "diag_answer_observed_mode_one_followup_research",
			Description: "Research-only: answer the native-observed seven-verb A4H callback after GetGuiVersion with the shared logical result builder and GUI metrics XML. Live A4H advances to a DataProvider request.",
		}, func(ctx context.Context, _ *mcp.CallToolRequest, _ probeArgs) (*mcp.CallToolResult, screen, error) {
			s, err := live.answerObservedModeOneFollowupResearch(ctx)
			return nil, s, err
		})
		mcp.AddTool(server, &mcp.Tool{
			Name:        "diag_answer_observed_version_data_provider_research",
			Description: "Research-only: answer the observed DP_GET_CLIENT_TABLE45A GUI-version request from a declared GUI 7.40 profile and the request's FORMAT row. Live A4H accepts the reply and returns a classic report list; debugger stepping is not demonstrated.",
		}, func(ctx context.Context, _ *mcp.CallToolRequest, _ probeArgs) (*mcp.CallToolResult, screen, error) {
			s, err := live.answerObservedVersionDataProviderResearch(ctx)
			return nil, s, err
		})
		mcp.AddTool(server, &mcp.Tool{
			Name:        "diag_answer_observed_grid_setup_research",
			Description: "Research-only: answer the live 50-verb A4H grid setup callback with a generated GUI 7.40 frontend profile. This is an observed callback shape, not general ALV interaction.",
		}, func(ctx context.Context, _ *mcp.CallToolRequest, _ probeArgs) (*mcp.CallToolResult, screen, error) {
			s, err := live.answerObservedGridSetupResearch(ctx)
			return nil, s, err
		})
		mcp.AddTool(server, &mcp.Tool{
			Name:        "diag_answer_observed_grid_data_research",
			Description: "Research-only A4H GUI 7.40 profile: answer the observed 205-verb grid callback with request-derived logical results and queue-relative XML table handles. Live A4H advanced to the native-matching client-table callback; the grid is not yet rendered or actionable.",
		}, func(ctx context.Context, _ *mcp.CallToolRequest, _ probeArgs) (*mcp.CallToolResult, screen, error) {
			s, err := live.answerObservedGridDataResearch(ctx)
			return nil, s, err
		})
		mcp.AddTool(server, &mcp.Tool{
			Name:        "diag_answer_observed_client_table_research",
			Description: "Research-only: return the retained grid's field catalog and recompressed FORMAT stream to the observed A4H DP_GET_CLIENT_TABLE callback. Live A4H accepted it and emitted the native-matching 17-verb follow-up; the grid is not yet actionable.",
		}, func(ctx context.Context, _ *mcp.CallToolRequest, _ probeArgs) (*mcp.CallToolResult, screen, error) {
			s, err := live.answerObservedClientTableResearch(ctx)
			return nil, s, err
		})
		mcp.AddTool(server, &mcp.Tool{
			Name:        "diag_answer_observed_grid_followup_research",
			Description: "Research-only: answer the observed A4H 17-verb grid follow-up with native-validated row results and queue-relative XML acknowledgments. Live A4H accepted it and sent the native-matching registry callback.",
		}, func(ctx context.Context, _ *mcp.CallToolRequest, _ probeArgs) (*mcp.CallToolResult, screen, error) {
			s, err := live.answerObservedGridFollowupResearch(ctx)
			return nil, s, err
		})
		mcp.AddTool(server, &mcp.Tool{
			Name:        "diag_answer_observed_grid_tail_research",
			Description: "Research-only: answer the observed A4H registry and SetProperty grid callbacks with a declared GUI 7.40 Office association profile. Generated replies match protected native traces; live acceptance still needs validation.",
		}, func(ctx context.Context, _ *mcp.CallToolRequest, _ probeArgs) (*mcp.CallToolResult, screen, error) {
			s, err := live.answerObservedGridTailResearch(ctx)
			return nil, s, err
		})
		mcp.AddTool(server, &mcp.Tool{
			Name:        "diag_answer_sixth_control_research",
			Description: "Research-only: complete the observed A4H SE38 display call with generated handle results and an XML line count derived from the pending report source.",
		}, func(ctx context.Context, _ *mcp.CallToolRequest, args reportSourceArgs) (*mcp.CallToolResult, screen, error) {
			s, err := live.answerSixthControlResearch(ctx, args.Program)
			return nil, s, err
		})
		mcp.AddTool(server, &mcp.Tool{
			Name:        "diag_answer_no_table_research",
			Description: "Research-only: generate the no-table RFC_TR.01 for the A4H editor setup call after four prior control answers. This does not use a captured fifth reply.",
		}, func(ctx context.Context, _ *mcp.CallToolRequest, _ probeArgs) (*mcp.CallToolResult, screen, error) {
			s, err := live.answerNoTableControlResearch(ctx)
			return nil, s, err
		})
	}
	if err := server.Run(context.Background(), &mcp.StdioTransport{}); err != nil {
		log.Fatal(err)
	}
	if live.conn != nil {
		_ = live.close()
	}
}
