package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/oisee/open-diag-go/pkg/diag"
)

type uiControl struct {
	ID           string   `json:"id"`
	Source       string   `json:"source"`
	Kind         string   `json:"kind"`
	Name         string   `json:"name,omitempty"`
	Text         string   `json:"text,omitempty"`
	State        string   `json:"state,omitempty"`
	SelectedKey  string   `json:"selected_key,omitempty"`
	Redacted     bool     `json:"redacted,omitempty"`
	Protected    bool     `json:"protected,omitempty"`
	Row          int      `json:"row,omitempty"`
	Column       int      `json:"column,omitempty"`
	Color        int      `json:"color,omitempty"`
	Box          bool     `json:"box,omitempty"`
	Menu         string   `json:"menu,omitempty"`
	Item         string   `json:"item,omitempty"`
	ParentID     string   `json:"parent_id,omitempty"`
	MenuPath     []int    `json:"menu_path,omitempty"`
	Function     string   `json:"function,omitempty"`
	Number       int      `json:"number,omitempty"`
	TextBytes    int      `json:"text_bytes,omitempty"`
	Truncated    bool     `json:"truncated,omitempty"`
	RowCount     int      `json:"row_count,omitempty"`
	ColumnCount  int      `json:"column_count,omitempty"`
	Layer        int      `json:"layer,omitempty"`
	WireBytes    int      `json:"wire_bytes,omitempty"`
	WireSource   string   `json:"wire_source,omitempty"`
	WireOffset   int      `json:"wire_offset,omitempty"`
	ParserStatus string   `json:"parser_status,omitempty"`
	Limitation   string   `json:"limitation,omitempty"`
	Actions      []string `json:"actions"`
	wireGroup    int
	wireIndex    int
}

type uiSnapshot struct {
	Revision       string               `json:"revision"`
	Title          string               `json:"title,omitempty"`
	Diagnostic     string               `json:"diagnostic,omitempty"`
	StatusMessage  *uiStatusMessage     `json:"status_message,omitempty"`
	ControlPending bool                 `json:"control_pending"`
	BulkOnly       bool                 `json:"bulk_only,omitempty"`
	DialogLayers   int                  `json:"dialog_layers"`
	ActiveLayer    int                  `json:"active_layer"`
	PendingCall    *uiPendingCall       `json:"pending_call,omitempty"`
	Controls       []uiControl          `json:"controls"`
	WireTextTotal  int                  `json:"wire_text_total,omitempty"`
	WireTextShown  int                  `json:"wire_text_shown,omitempty"`
	WireRegions    []wireRegionInfo     `json:"wire_regions,omitempty"`
	WireTable      *wireTableCandidate  `json:"wire_record_candidate,omitempty"`
	ClassicList    *classicListSummary  `json:"classic_list,omitempty"`
	Grid           *callbackGridSummary `json:"grid,omitempty"`
	Coverage       string               `json:"coverage"`
	Incomplete     bool                 `json:"incomplete,omitempty"`
	Limitations    []string             `json:"limitations,omitempty"`
}

type uiStatusMessage struct {
	Type     string `json:"type"`
	Class    string `json:"class,omitempty"`
	Number   string `json:"number,omitempty"`
	Text     string `json:"text"`
	FullText string `json:"full_text,omitempty"`
}

// VARINFO.03 carries type, class, number, and message variables. Native A4H
// also sends the rendered status line in ST_R3INFO.0b in the same frame.
// Use that line only when its type agrees with VARINFO.03.
func statusMessageFromItems(items []diag.Item, diagnostic string) *uiStatusMessage {
	if diagnostic == "" {
		return nil
	}
	for _, item := range items {
		if item.Type != diag.ItemAPPL || item.ID != 0x0c || item.SID != 0x03 {
			continue
		}
		kind, text := diag.ParseStatusMessage(item.Value)
		if fmt.Sprintf("%c: %s", kind, text) != diagnostic {
			continue
		}
		parts := bytes.SplitN(item.Value, []byte{0}, 5)
		if len(parts) < 5 {
			continue
		}
		message := &uiStatusMessage{Type: string(kind),
			Class:  strings.TrimSpace(string(parts[1])),
			Number: strings.TrimSpace(string(parts[2])), Text: text}
		for _, candidate := range items {
			if candidate.Type != diag.ItemAPPL || candidate.ID != 0x06 || candidate.SID != 0x0b ||
				len(candidate.Value) < 4 || len(candidate.Value) > 1024 ||
				candidate.Value[0] != kind || candidate.Value[1] != ':' || candidate.Value[2] != ' ' {
				continue
			}
			full := string(candidate.Value[3:])
			if strings.TrimSpace(full) == "" || strings.ContainsAny(full, "\x00\r\n") {
				continue
			}
			message.FullText = full
			break
		}
		return message
	}
	return nil
}

// A frontend callback is a server-to-GUI operation, not a screen widget.
// Keep its structure separate from the clickable control inventory.
type uiPendingCall struct {
	Kind              string                 `json:"kind"`
	Supported         bool                   `json:"supported"`
	Actions           []string               `json:"actions"`
	ReplyProfile      string                 `json:"reply_profile,omitempty"`
	RequiredArguments []string               `json:"required_arguments,omitempty"`
	Reason            string                 `json:"reason"`
	Summary           controlSummary         `json:"summary"`
	DataProvider      *dataProviderInventory `json:"data_provider,omitempty"`
	DecodeError       string                 `json:"decode_error,omitempty"`
}

type uiControlIDArgs struct {
	ID               string `json:"id" jsonschema:"Control ID returned by diag_list_controls"`
	ExpectedRevision string `json:"expected_revision" jsonschema:"Revision returned by diag_list_controls for this screen"`
}

type uiSetTextArgs struct {
	ID               string `json:"id" jsonschema:"Editable input control ID returned by diag_list_controls"`
	ExpectedRevision string `json:"expected_revision" jsonschema:"Revision returned by diag_list_controls for this screen"`
	Text             string `json:"text" jsonschema:"New visible text for the input control"`
}

type uiSelectKeyArgs struct {
	ID               string            `json:"id" jsonschema:"Dropdown control ID returned by diag_list_controls"`
	ExpectedRevision string            `json:"expected_revision" jsonschema:"Revision returned by diag_list_controls for this screen"`
	Key              string            `json:"key" jsonschema:"One-byte SAP GUI dropdown key; the current protocol model does not enumerate dropdown options"`
	Fields           map[string]string `json:"fields,omitempty" jsonschema:"Optional staged input control IDs and values submitted with the dropdown event"`
}

// uiSubmitArgs describes one dynpro PAI. Field keys are control IDs from the
// inventory, never raw ABAP names. An empty action sends Enter.
type uiSubmitArgs struct {
	ExpectedRevision string            `json:"expected_revision" jsonschema:"Revision returned by diag_list_controls for this screen"`
	Fields           map[string]string `json:"fields,omitempty" jsonschema:"Visible input control IDs mapped to their new text"`
	ActionID         string            `json:"action_id,omitempty" jsonschema:"Optional advertised dynpro button or GUI status function control ID"`
}

type uiSubmitPlan struct {
	values   map[string]string
	okCode   string
	function int
}

func planUISubmit(snapshot uiSnapshot, args uiSubmitArgs) (uiSubmitPlan, error) {
	if args.ExpectedRevision == "" || args.ExpectedRevision != snapshot.Revision {
		return uiSubmitPlan{}, errors.New("screen revision changed; call diag_list_controls again")
	}
	if snapshot.Incomplete {
		return uiSubmitPlan{}, errors.New("dynpro atom parsing is incomplete; generic PAI is disabled")
	}
	plan := uiSubmitPlan{values: make(map[string]string, len(args.Fields)), function: -1}
	for id, value := range args.Fields {
		control, err := lookupUIControl(snapshot, uiControlIDArgs{ID: id,
			ExpectedRevision: args.ExpectedRevision}, "set_text")
		if err != nil {
			return uiSubmitPlan{}, err
		}
		if control.Source != "dynpro" || control.Kind != "input" || control.Name == "" {
			return uiSubmitPlan{}, fmt.Errorf("control %s is not a named dynpro input", id)
		}
		if _, duplicate := plan.values[control.Name]; duplicate {
			return uiSubmitPlan{}, fmt.Errorf("multiple controls target dynpro field %s", control.Name)
		}
		plan.values[control.Name] = value
	}
	if args.ActionID == "" {
		return plan, nil
	}
	control, err := lookupUIControl(snapshot, uiControlIDArgs{ID: args.ActionID,
		ExpectedRevision: args.ExpectedRevision}, "click")
	if err != nil {
		return uiSubmitPlan{}, err
	}
	switch {
	case control.Source == "dynpro" && control.Kind == "button" && strings.HasPrefix(control.Function, "="):
		plan.okCode = control.Function
	case control.Source == "function" && control.Kind == "function":
		if len(plan.values) != 0 {
			return uiSubmitPlan{}, errors.New("GUI status function cannot be combined with changed fields in one PAI")
		}
		plan.function = control.Number
	default:
		return uiSubmitPlan{}, fmt.Errorf("control %s cannot submit dynpro fields in one PAI", args.ActionID)
	}
	return plan, nil
}

func revisionForItems(items []diag.Item, bulk [][]byte, pendingItems []diag.Item, pending bool) string {
	h := sha256.New()
	var length [4]byte
	writeItems := func(items []diag.Item) {
		for _, item := range items {
			h.Write([]byte{item.Type, item.ID, item.SID})
			binary.BigEndian.PutUint32(length[:], uint32(len(item.Value)))
			h.Write(length[:])
			h.Write(item.Value)
		}
	}
	writeItems(items)
	for _, chunk := range bulk {
		binary.BigEndian.PutUint32(length[:], uint32(len(chunk)))
		h.Write(length[:])
		h.Write(chunk)
	}
	if pending {
		h.Write([]byte{1})
		writeItems(pendingItems)
	}
	sum := h.Sum(nil)
	return hex.EncodeToString(sum[:8])
}

func checkExpectedRevision(state dialogState, expected string) error {
	if expected != "" && expected != revisionForItems(state.screenItems,
		state.bulkItems, state.recentItems, state.screen.ControlPending) {
		return errors.New("screen revision changed; call diag_list_controls again")
	}
	return nil
}

func dialogLayerCount(items []diag.Item) int {
	count := 0
	for _, item := range items {
		if item.Type == diag.ItemSES && len(item.Value) == 16 {
			count++
		}
	}
	if count == 0 {
		return 1
	}
	return count
}

// Multiple SES tokens in one screen frame mark stacked dynpros. The last
// token starts the topmost modal layer; a single token can still contain
// several DYNT_ATOM groups (subscreens), all in the same layer.
func activeScreenItems(items []diag.Item) []diag.Item {
	if dialogLayerCount(items) <= 1 {
		return items
	}
	for i := len(items) - 1; i >= 0; i-- {
		if items[i].Type == diag.ItemSES && len(items[i].Value) == 16 {
			return items[i:]
		}
	}
	return items
}

// controlsFromItems projects DIAG dynpro atoms, top-level menu leaves and GUI
// status functions into one control inventory. RFC_TR widgets are reported as
// pending but are not presented as decoded controls yet.
func controlsFromItems(items []diag.Item, current screen, bulk [][]byte, pendingItems []diag.Item) (uiSnapshot, error) {
	out := uiSnapshot{Revision: revisionForItems(items, bulk, pendingItems, current.ControlPending),
		Title: current.Title, Diagnostic: current.Diagnostic,
		ControlPending: current.ControlPending, Controls: []uiControl{},
		DialogLayers: dialogLayerCount(items),
		Coverage:     "dynpro atoms, classic ABAP list runs, top-level menus, GUI status functions, RFC_TR DataProvider field metadata and text fragments; Control Framework fragments are not yet mapped to widgets"}
	out.StatusMessage = statusMessageFromItems(pendingItems, current.Diagnostic)
	if out.StatusMessage == nil {
		out.StatusMessage = statusMessageFromItems(items, current.Diagnostic)
	}
	out.ActiveLayer = out.DialogLayers - 1
	if current.ControlPending {
		out.PendingCall = describePendingCall(pendingItems)
	}
	out.WireRegions = wireRegions(dialogState{screen: current, screenItems: items,
		recentItems: pendingItems, bulkItems: bulk})
	activeItems := activeScreenItems(items)
	activeNameCounts := dynproFieldNameCounts(activeItems)
	activeClassicList := len(classicListSegments(activeItems)) > 0
	activeActionSurface := activeClassicList
	statusObserved := false
	for _, item := range activeItems {
		if (item.Type == diag.ItemAPPL || item.Type == diag.ItemAPPL4) && len(item.Value) > 0 {
			if item.ID == 0x05 && item.SID == 0x01 || item.ID == 0x09 && item.SID == 0x02 {
				activeActionSurface = true
			}
			if item.ID == 0x0b && item.SID >= 0x01 && item.SID <= 0x04 {
				statusObserved = true
			}
		}
	}
	if statusObserved && !activeActionSurface {
		out.Coverage += "; GUI status without a dynpro or classic-list body"
		out.Limitations = append(out.Limitations,
			"GUI status and menus are readable, but no active dynpro descriptor, atoms, or classic-list body supports a function or menu action")
	}
	origins := diag.AreaOrigins(items)
	group := 0
	layer := -1
	for _, item := range items {
		if item.Type == diag.ItemSES && len(item.Value) == 16 {
			layer++
			continue
		}
		if item.Type != diag.ItemAPPL4 || item.ID != 0x09 || item.SID != 0x02 {
			continue
		}
		atoms, parseErr := diag.ParseDyntAtoms(item.Value)
		positioned := diag.OffsetAtomsByArea(atoms, origins)
		names := dynproFieldNames(atoms)
		groupNameCounts := map[string]int{}
		for _, name := range names {
			groupNameCounts[name]++
		}
		for i, atom := range atoms {
			if atom.EType == diag.AtomFieldName || atom.EType == diag.AtomXMLProperty {
				continue
			}
			attr := atom.Attr
			kind := atom.TypeName()
			if atom.EType == 0x7e && len(atom.Rest) > 0 {
				attr, kind = atom.Rest[0], "dropdown"
			} else if atom.Status == diag.Raw && len(atom.Rest) > 0 {
				// The first body byte carries the attribute on observed atoms.
				// Honor its invisible bit even when the remaining layout is raw.
				attr = atom.Rest[0]
			}
			control := uiControl{Source: "dynpro", Kind: kind, Name: names[i],
				Layer: max(layer, 0),
				Row:   positioned[i].Row, Column: positioned[i].Col,
				Protected: attr&diag.AttrProtected != 0,
				Redacted:  attr&diag.AttrInvisible != 0, Actions: []string{"read"},
				WireBytes: atom.Size, ParserStatus: string(atom.Status),
				wireGroup: group, wireIndex: i}
			if atom.Status == diag.Raw {
				control.Limitation = "Atom body is not decoded; inspect observed wire bytes before assigning meaning or actions"
			} else if atom.Status == diag.Inferred {
				control.Limitation = "Atom layout is inferred from limited traces"
			}
			if !control.Redacted {
				control.Actions = append(control.Actions, "read_wire")
			}
			if control.Name != "" {
				control.ID = fmt.Sprintf("dynpro:%d:%s", group, control.Name)
				if groupNameCounts[control.Name] > 1 {
					control.ID = fmt.Sprintf("dynpro:%d:%s:%d", group, control.Name, i)
				}
			} else {
				control.ID = fmt.Sprintf("dynpro:%d:%s:%d", group, kind, i)
			}
			if !control.Redacted {
				control.Text = atom.Value()
			}
			if atom.EType == diag.AtomCheckbox || atom.EType == diag.AtomRadioButton {
				control.State = "unchecked"
				if atom.State == 'X' {
					control.State = "checked"
				}
			}
			if kind == "dropdown" {
				control.Limitation = "Dropdown option labels are not enumerated; inspect the observed atom before selecting a caller-provided key"
				control.State = "unknown"
				if key, found := selectedDropdownKey(atom.Rest); found {
					control.Function = "=DROPDOWN_ENTER_SC"
					control.Limitation = "Dropdown option labels are not enumerated; select_key sends a caller-provided one-byte key through the observed DROPDOWN_ENTER_SC event"
					control.State = "unset"
					if key != "" {
						control.State, control.SelectedKey = "selected", key
					}
				} else {
					control.Limitation = "Dropdown selection event and options are not decoded; raw atom bytes are available for inspection"
				}
			}
			if atom.EType == diag.AtomPushbutton {
				control.Function = atom.Function
			}
			if !current.ControlPending && !control.Protected && activeNameCounts[control.Name] <= 1 &&
				(out.DialogLayers <= 1 || control.Layer == out.ActiveLayer) {
				switch atom.EType {
				case diag.AtomInputField:
					if control.Name != "" && !control.Redacted {
						control.Actions = append(control.Actions, "set_text")
					}
				case diag.AtomCheckbox, diag.AtomRadioButton:
					if control.Name != "" {
						control.Actions = append(control.Actions, "click")
					}
				case diag.AtomPushbutton:
					if strings.HasPrefix(atom.Function, "=") {
						control.Actions = append(control.Actions, "click")
					}
				}
				if kind == "dropdown" && control.Name != "" && !control.Redacted && control.Function != "" {
					control.Actions = append(control.Actions, "select_key")
				}
			}
			if control.Name != "" && activeNameCounts[control.Name] > 1 {
				if control.Limitation != "" {
					control.Limitation += "; "
				}
				control.Limitation += "ABAP field name repeats on the active dynpro; row-specific mutation is not validated"
			}
			out.Controls = append(out.Controls, control)
		}
		if parseErr != nil {
			parsedBytes := 0
			for _, atom := range atoms {
				parsedBytes += atom.Size
			}
			out.Incomplete = true
			out.Limitations = append(out.Limitations,
				fmt.Sprintf("dynpro group %d stopped at byte %d: %v", group, parsedBytes, parseErr))
			out.Controls = append(out.Controls, uiControl{
				ID: fmt.Sprintf("dynpro:%d:unparsed_tail", group), Source: "dynpro",
				Kind: "unparsed_atom_tail", Layer: max(layer, 0),
				WireBytes: len(item.Value) - parsedBytes, ParserStatus: "malformed",
				Limitation: "Atom boundary is malformed; the remainder may contain invisible values. Raw bytes require allow_unparsed on diag_read_control_wire.",
				Actions:    []string{"read", "read_wire"}, wireGroup: group, wireIndex: -1,
			})
		}
		group++
	}
	appendPositionedDynproRows(&out)
	menus := diag.ParseMenus(activeItems)
	for _, menu := range menus {
		for i, item := range menu.Items {
			if item.Separator || item.Text == "" {
				continue
			}
			control := uiControl{ID: fmt.Sprintf("menu:%d:%d", menu.Num, i+1),
				Source: "menu", Kind: "menu_item", Text: item.Text,
				Menu: menu.Title, Item: item.Text, MenuPath: []int{menu.Num, i + 1},
				Layer: out.ActiveLayer, Actions: []string{"read"}}
			if item.HasSub {
				control.Limitation = "Submenu parent is observed; child entries are readable but their activation event is not validated"
			}
			if !item.HasSub && !current.ControlPending && activeActionSurface &&
				out.DialogLayers <= 1 && !activeClassicList {
				control.Actions = append(control.Actions, "click")
			}
			out.Controls = append(out.Controls, control)
		}
	}
	appendUnresolvedMenuTreeEntries(&out, activeItems, menus,
		!current.ControlPending && activeActionSurface && out.DialogLayers <= 1 && !activeClassicList)
	labels := statusFunctionLabels(activeItems)
	directFunctions := directStatusFunctionCodes(activeItems)
	listChoose := strings.EqualFold(strings.TrimSpace(labels[2]), "Choose")
	numbers := make([]int, 0, len(labels))
	for number := range labels {
		if number >= 0 && number <= 99 {
			numbers = append(numbers, number)
		}
	}
	sort.Ints(numbers)
	for _, number := range numbers {
		control := uiControl{ID: "function:" + strconv.Itoa(number), Source: "function",
			Kind: "function", Text: labels[number], Number: number,
			Layer: out.ActiveLayer, Actions: []string{"read"}}
		if !directFunctions[number] {
			control.Limitation = "Function code is observed only in the menu tree; a direct session-function event is not validated"
		}
		if !current.ControlPending && activeActionSurface && directFunctions[number] &&
			((activeClassicList && number == 3 && strings.EqualFold(control.Text, "Back")) ||
				(!activeClassicList && (out.DialogLayers <= 1 ||
					(number == 12 && strings.EqualFold(control.Text, "Cancel")) ||
					(number == 0 && strings.EqualFold(control.Text, "Save")) ||
					(number == 7 && strings.EqualFold(control.Text, "Local Object") &&
						activeNameCounts["KO007-L_DEVCLASS"] == 1)))) {
			control.Actions = append(control.Actions, "click")
		}
		out.Controls = append(out.Controls, control)
	}
	listSegments := classicListSegments(items)
	if len(listSegments) > 0 {
		out.ClassicList = &classicListSummary{Runs: len(listSegments), Lines: len(diag.GroupListLines(listSegments))}
		const maxListControls = 512
		for i, segment := range listSegments {
			if i >= maxListControls {
				break
			}
			control := classicListRunControl(i, segment, out.ActiveLayer,
				activeClassicList && listChoose && !current.ControlPending && out.DialogLayers <= 1)
			out.Controls = append(out.Controls, control)
			out.ClassicList.Shown++
		}
	}
	stringsOnWire, err := scanRFCTRChunks(bulk)
	if err != nil {
		return uiSnapshot{}, err
	}
	out.WireTextTotal = len(stringsOnWire)
	out.WireTable, _, err = detectWireTableCandidate(bulk)
	if err != nil {
		return uiSnapshot{}, err
	}
	if candidate := out.WireTable; candidate != nil {
		out.Controls = append(out.Controls, uiControl{
			ID: candidate.ID, Source: "wire_record", Kind: "repeated_text_groups",
			Name: "Unidentified repeated wire fields", State: "structural_only",
			RowCount: candidate.Rows, ColumnCount: candidate.Columns,
			ParserStatus: "inferred", Limitation: candidate.Reason,
			Actions: []string{"read", "read_rows"},
		})
	}
	const maxWireTextNodes = 512
	for stringIndex, value := range stringsOnWire {
		if out.WireTextShown >= maxWireTextNodes {
			continue
		}
		control := uiControl{ID: fmt.Sprintf("wire:%d", stringIndex),
			Source: "wire_text", Kind: "text_fragment", Text: value,
			TextBytes: len(value), Actions: []string{"read"}}
		if len(control.Text) > 120 {
			control.Text = control.Text[:120]
			control.Truncated = true
		}
		out.Controls = append(out.Controls, control)
		out.WireTextShown++
	}
	if out.Incomplete {
		out.Coverage += "; dynpro atom parsing incomplete; generic mutation actions disabled"
		for i := range out.Controls {
			readOnly := out.Controls[i].Actions[:0]
			for _, action := range out.Controls[i].Actions {
				if action == "read" || action == "read_wire" || action == "read_rows" {
					readOnly = append(readOnly, action)
				}
			}
			out.Controls[i].Actions = readOnly
		}
	}
	return out, nil
}

// The observed A4H 0x7e dropdown appends one selected-key byte after its
// DROPDOWN_ENTER_SC function text. Other layouts remain unknown.
func selectedDropdownKey(rest []byte) (string, bool) {
	marker := []byte("=DROPDOWN_ENTER_SC")
	at := bytes.LastIndex(rest, marker)
	if at < 0 || at+len(marker)+1 != len(rest) {
		return "", false
	}
	key := rest[len(rest)-1]
	if key == ' ' {
		return "", true
	}
	if key < 0x21 || key > 0x7e {
		return "", false
	}
	return string(key), true
}

func describePendingCall(items []diag.Item) *uiPendingCall {
	out := &uiPendingCall{Kind: "rfc_tr_00", Supported: false,
		Actions: []string{},
		Reason:  "Generic Control Framework callback execution and widget decoding are not implemented"}
	for _, item := range items {
		if (item.Type != diag.ItemAPPL && item.Type != diag.ItemAPPL4) || item.ID != 0x08 || item.SID != 0x00 {
			continue
		}
		request, err := decodeControlRequest(item.Value)
		if err != nil {
			out.DecodeError = err.Error()
			return out
		}
		out.Summary = request.summary(len(item.Value))
		if len(request.verbs) == 0 {
			inventory := inventoryDataProviderFields(item.Value)
			if len(inventory.Fields) > 0 {
				out.Kind = "rfc_tr_data_provider"
				out.DataProvider = &inventory
				out.Reason = "DataProvider scalar/table structure is observable; only explicitly validated reply profiles are executable"
			}
		}
		return out
	}
	out.DecodeError = "pending frame has no RFC_TR.00 item"
	return out
}

func (s *liveSession) listControls() (uiSnapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conn == nil {
		return uiSnapshot{}, errors.New("no DIAG session is open")
	}
	return s.controlsFromCurrentLocked()
}

func lookupUIControl(snapshot uiSnapshot, args uiControlIDArgs, action string) (uiControl, error) {
	if args.ExpectedRevision == "" || args.ExpectedRevision != snapshot.Revision {
		return uiControl{}, errors.New("screen revision changed; call diag_list_controls again")
	}
	for _, control := range snapshot.Controls {
		if control.ID != args.ID {
			continue
		}
		for _, supported := range control.Actions {
			if supported == action {
				return control, nil
			}
		}
		return uiControl{}, fmt.Errorf("control %s does not support %s", args.ID, action)
	}
	return uiControl{}, fmt.Errorf("control %s is not on the current screen", args.ID)
}

func (s *liveSession) readControl(args uiControlIDArgs) (uiControl, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conn == nil {
		return uiControl{}, errors.New("no DIAG session is open")
	}
	snapshot, err := s.controlsFromCurrentLocked()
	if err != nil {
		return uiControl{}, err
	}
	control, err := lookupUIControl(snapshot, args, "read")
	if err != nil && strings.HasPrefix(args.ID, "list:") && args.ExpectedRevision == snapshot.Revision {
		control, err = lookupPagedClassicListRun(s.state.screenItems, s.state.screen, args, "read")
	}
	if err != nil {
		return control, err
	}
	if control.ID == "editor:0" {
		if s.editorState == nil || s.editorState.renderedRevision != snapshot.Revision {
			return uiControl{}, errors.New("rendered editor source is no longer on the current screen")
		}
		control.Text = s.editorState.source
		control.Truncated = false
		return control, nil
	}
	if control.Source != "wire_text" {
		return control, nil
	}
	var stringIndex int
	if _, err := fmt.Sscanf(control.ID, "wire:%d", &stringIndex); err != nil {
		return uiControl{}, errors.New("wire text reference is invalid")
	}
	values, err := scanRFCTRChunks(s.state.bulkItems)
	if err != nil {
		return uiControl{}, err
	}
	if stringIndex < 0 || stringIndex >= len(values) {
		return uiControl{}, errors.New("wire text reference is no longer available")
	}
	control.Text = values[stringIndex]
	control.Truncated = false
	return control, nil
}

func (s *liveSession) clickControl(ctx context.Context, args uiControlIDArgs) (uiSnapshot, error) {
	snapshot, err := s.listControls()
	if err != nil {
		return uiSnapshot{}, err
	}
	control, err := lookupUIControl(snapshot, args, "click")
	if err != nil && strings.HasPrefix(args.ID, "list:") && args.ExpectedRevision == snapshot.Revision {
		control, err = s.lookupPagedClassicListRun(args, "click")
	}
	if err != nil {
		return uiSnapshot{}, err
	}
	switch control.Source {
	case "menu":
		_, err = s.selectMenuItemWithExpected(ctx,
			menuItemArgs{Menu: control.Menu, Item: control.Item}, args.ExpectedRevision)
	case "menu_tree":
		_, err = s.selectMenuTreeEntryWithExpected(ctx, args)
	case "function":
		_, err = s.submitWithActionExpected(ctx, nil, false, "", control.Number, args.ExpectedRevision)
	case "classic_list":
		_, err = s.selectClassicListRunWithExpected(ctx, control, args.ExpectedRevision)
	case "dynpro":
		switch control.Kind {
		case "radio":
			_, err = s.selectRadioWithExpected(ctx, radioArgs{Name: control.Name}, args.ExpectedRevision)
		case "checkbox":
			_, err = s.selectCheckboxWithExpected(ctx, control.Name,
				control.State != "checked", args.ExpectedRevision)
		case "button":
			_, err = s.submitWithActionExpected(ctx, nil, false,
				control.Function, -1, args.ExpectedRevision)
		default:
			err = fmt.Errorf("control kind %s cannot be clicked", control.Kind)
		}
	default:
		err = fmt.Errorf("control source %s cannot be clicked", control.Source)
	}
	if err != nil {
		return uiSnapshot{}, err
	}
	return s.listControls()
}

func (s *liveSession) setControlText(ctx context.Context, args uiSetTextArgs) (uiSnapshot, error) {
	snapshot, err := s.listControls()
	if err != nil {
		return uiSnapshot{}, err
	}
	control, err := lookupUIControl(snapshot, uiControlIDArgs{ID: args.ID, ExpectedRevision: args.ExpectedRevision}, "set_text")
	if err != nil {
		return uiSnapshot{}, err
	}
	if control.Kind != "input" || control.Name == "" {
		return uiSnapshot{}, errors.New("set_text requires a named dynpro input field")
	}
	if _, err := s.submitWithActionExpected(ctx, map[string]string{control.Name: args.Text},
		false, "", -1, args.ExpectedRevision); err != nil {
		return uiSnapshot{}, err
	}
	return s.listControls()
}

func (s *liveSession) selectControlKey(ctx context.Context, args uiSelectKeyArgs) (uiSnapshot, error) {
	snapshot, err := s.listControls()
	if err != nil {
		return uiSnapshot{}, err
	}
	control, err := lookupUIControl(snapshot,
		uiControlIDArgs{ID: args.ID, ExpectedRevision: args.ExpectedRevision}, "select_key")
	if err != nil {
		return uiSnapshot{}, err
	}
	if control.Source != "dynpro" || control.Kind != "dropdown" || control.Name == "" {
		return uiSnapshot{}, errors.New("select_key requires a named dynpro dropdown")
	}
	if control.Function != "=DROPDOWN_ENTER_SC" {
		return uiSnapshot{}, errors.New("dropdown selection event is not validated")
	}
	if len(args.Key) != 1 || args.Key[0] < 0x20 || args.Key[0] > 0x7e {
		return uiSnapshot{}, errors.New("dropdown key must be one printable ASCII byte")
	}
	plan, err := planUISubmit(snapshot, uiSubmitArgs{ExpectedRevision: args.ExpectedRevision, Fields: args.Fields})
	if err != nil {
		return uiSnapshot{}, err
	}
	if _, duplicate := plan.values[control.Name]; duplicate {
		return uiSnapshot{}, errors.New("dropdown key conflicts with a staged input field")
	}
	plan.values[control.Name] = args.Key
	if _, err := s.submitWithActionExpected(ctx, plan.values,
		false, control.Function, -1, args.ExpectedRevision); err != nil {
		return uiSnapshot{}, err
	}
	return s.listControls()
}

func (s *liveSession) submitControls(ctx context.Context, args uiSubmitArgs) (uiSnapshot, error) {
	snapshot, err := s.listControls()
	if err != nil {
		return uiSnapshot{}, err
	}
	plan, err := planUISubmit(snapshot, args)
	if err != nil {
		return uiSnapshot{}, err
	}
	if _, err := s.submitWithActionExpected(ctx, plan.values, false, plan.okCode,
		plan.function, args.ExpectedRevision); err != nil {
		return uiSnapshot{}, err
	}
	return s.listControls()
}

// selectCheckboxResearch sends one changed checkbox state atom with Enter.
func (s *liveSession) selectCheckboxResearch(ctx context.Context, name string, checked bool) (screen, error) {
	return s.selectCheckboxWithExpected(ctx, name, checked, "")
}

func (s *liveSession) selectCheckboxWithExpected(ctx context.Context, name string, checked bool, expected string) (screen, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := checkExpectedRevision(s.state, expected); err != nil {
		return screen{}, err
	}
	if s.conn == nil || s.state.screen.ControlPending {
		return screen{}, errors.New("checkbox selection requires an open, non-pending DIAG dynpro")
	}
	name = strings.ToUpper(strings.TrimSpace(name))
	if dynproFieldNameCounts(activeScreenItems(s.state.screenItems))[name] > 1 {
		return screen{}, fmt.Errorf("checkbox %s repeats on the active dynpro; row-specific selection is not validated", name)
	}
	wanted := byte(' ')
	if checked {
		wanted = 'X'
	}
	activeItems := activeScreenItems(s.state.screenItems)
	for i := len(activeItems) - 1; i >= 0; i-- {
		item := activeItems[i]
		if item.ID != 0x09 || item.SID != 0x02 ||
			(item.Type != diag.ItemAPPL && item.Type != diag.ItemAPPL4) {
			continue
		}
		atoms, byName := diag.FieldIndex(item.Value)
		index, ok := byName[strings.ToUpper(name)]
		if !ok {
			continue
		}
		atom := atoms[index]
		if atom.EType != diag.AtomCheckbox || atom.Attr&diag.AttrProtected != 0 {
			return screen{}, fmt.Errorf("field %s is not an editable checkbox", name)
		}
		if atom.State == wanted {
			return s.state.screen, nil
		}
		atom.State = wanted
		atom.Flags[1] |= 0x01
		atom.Text = ""
		atom.Rest = nil
		pai, err := s.state.buildPAIWithAction([]diag.Atom{atom}, "", -1)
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
		return s.readResponse(false)
	}
	return screen{}, fmt.Errorf("checkbox %s is not on the current dynpro", name)
}
