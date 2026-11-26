package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// sapUI is the small, exploratory interface over the revision-checked DIAG
// controls. It never invents an action for a control that did not advertise it.
type sapUI struct {
	mu             sync.Mutex
	live           *liveSession
	address        string
	logonAttempted bool
	staged         map[string]string
	stagedRevision string
	program        string
}

type sapLocator struct {
	ID     string `json:"id,omitempty" jsonschema:"Exact screen-local ID from the last screen"`
	Role   string `json:"role,omitempty" jsonschema:"Role shown in the returned tree, such as button or textbox"`
	Name   string `json:"name,omitempty" jsonschema:"Exact visible caption or technical field name shown in the tree"`
	Source string `json:"source,omitempty" jsonschema:"Optional source shown in the tree, for example dynpro or function"`
}

type sapTreeNode struct {
	Role       string   `json:"role"`
	Name       string   `json:"name,omitempty"`
	ID         string   `json:"id,omitempty"`
	Value      string   `json:"value,omitempty"`
	State      string   `json:"state,omitempty"`
	Source     string   `json:"source,omitempty"`
	Path       string   `json:"path,omitempty"`
	Actions    []string `json:"actions,omitempty"`
	Pending    bool     `json:"pending,omitempty"`
	Redacted   bool     `json:"redacted,omitempty"`
	Truncated  bool     `json:"truncated,omitempty"`
	Row        int      `json:"row,omitempty"`
	Column     int      `json:"column,omitempty"`
	Rows       int      `json:"rows,omitempty"`
	Columns    int      `json:"columns,omitempty"`
	Limitation string   `json:"limitation,omitempty"`
}

type sapTree struct {
	Role     string        `json:"role"`
	Name     string        `json:"name,omitempty"`
	Children []sapTreeNode `json:"children"`
}

type sapPendingInfo struct {
	Kind       string `json:"kind"`
	Supported  bool   `json:"supported"`
	Reason     string `json:"reason"`
	WireSource string `json:"wire_source,omitempty"`
}

type sapView struct {
	Status       string               `json:"status"`
	Revision     string               `json:"revision"`
	Tree         sapTree              `json:"tree"`
	Message      string               `json:"message,omitempty"`
	SAPMessage   *uiStatusMessage     `json:"sap_message,omitempty"`
	Pending      *sapPendingInfo      `json:"pending,omitempty"`
	Recovery     string               `json:"recovery,omitempty"`
	StagedFields int                  `json:"staged_fields,omitempty"`
	Omitted      int                  `json:"omitted_controls,omitempty"`
	ClassicList  *classicListSummary  `json:"classic_list,omitempty"`
	Grid         *callbackGridSummary `json:"grid,omitempty"`
	Menus        []string             `json:"menus,omitempty"`
	WireRegions  []wireRegionInfo     `json:"wire_regions,omitempty"`
	Limitations  []string             `json:"limitations,omitempty"`
}

type sapNavigateArgs struct {
	Transaction string `json:"transaction,omitempty" jsonschema:"Transaction code, for example SE38; opens it with /n"`
	Action      string `json:"action,omitempty" jsonschema:"Instead of a transaction, use enter or back"`
}

type sapClickArgs struct {
	Target sapLocator `json:"target" jsonschema:"One unique control from the returned screen"`
}

type sapSetValueArgs struct {
	Target sapLocator `json:"target" jsonschema:"One visible, editable dynpro textbox"`
	Value  string     `json:"value" jsonschema:"Value to stage locally until Enter or a button submits the screen"`
}

type sapSelectArgs struct {
	Target  sapLocator `json:"target" jsonschema:"One radio button, checkbox, or actionable dropdown from the returned screen"`
	Checked *bool      `json:"checked,omitempty" jsonschema:"Desired checkbox state; radio buttons are selected"`
	Key     string     `json:"key,omitempty" jsonschema:"One printable ASCII key for a dropdown that advertises select; option labels are not decoded"`
}

type sapWindowMenuArgs struct {
	Path []string `json:"path" jsonschema:"Menu titles from top menu to item; one title reads the menu, a full enabled leaf path activates it"`
}

type sapReadArgs struct {
	Target sapLocator `json:"target,omitempty" jsonschema:"Control to read; omit on a classic ABAP list to read its lines"`
	Start  int        `json:"start,omitempty" jsonschema:"Zero-based first row or line"`
	Limit  int        `json:"limit,omitempty" jsonschema:"Number of rows or lines; defaults to 20"`
}

type sapReadResult struct {
	Screen     sapView               `json:"screen"`
	Control    *uiControl            `json:"control,omitempty"`
	GridRows   *callbackGridRowsPage `json:"grid_rows,omitempty"`
	ListLines  *classicListPage      `json:"list_lines,omitempty"`
	DynproRows *uiDynproRowsPage     `json:"dynpro_rows,omitempty"`
	WireGroups *wireTablePage        `json:"wire_groups,omitempty"`
}

type sapInspectArgs struct {
	Source string `json:"source" jsonschema:"Wire region source advertised by sap_screen"`
	Offset int    `json:"offset,omitempty" jsonschema:"Zero-based byte offset"`
	Limit  int    `json:"limit,omitempty" jsonschema:"Maximum bytes, 1 through 4096; defaults to 256"`
}

type sapInspectResult struct {
	Screen sapView        `json:"screen"`
	Wire   wireRegionPage `json:"wire"`
}

func (u *sapUI) ensure(ctx context.Context) (uiSnapshot, error) {
	if _, err := u.live.current(); err != nil {
		if _, err := u.live.open(ctx, u.address); err != nil {
			return uiSnapshot{}, err
		}
		u.logonAttempted = false
		u.staged = nil
		u.stagedRevision = ""
		u.program = ""
	}
	snapshot, err := u.live.listControls()
	if err != nil {
		return uiSnapshot{}, err
	}
	if isLogonScreen(snapshot) && !u.logonAttempted {
		user, password := os.Getenv("SAP_DIAG_USER"), os.Getenv("SAP_DIAG_PASSWORD")
		if user == "" || password == "" {
			return snapshot, nil
		}
		values := map[string]string{"RSYST-BNAME": user, "RSYST-BCODE": password}
		if client := os.Getenv("SAP_DIAG_CLIENT"); client != "" {
			values["RSYST-MANDT"] = client
		}
		language := os.Getenv("SAP_DIAG_LANGUAGE")
		if language == "" {
			language = "EN"
		}
		if language != "" {
			values["RSYST-LANGU"] = language
		}
		u.logonAttempted = true
		if _, err := u.live.submit(ctx, values, true); err != nil {
			return uiSnapshot{}, err
		}
		snapshot, err = u.live.listControls()
		if err != nil {
			return uiSnapshot{}, err
		}
	}
	for _, control := range snapshot.Controls {
		_, staged := u.staged[control.ID]
		if control.Name == "RS38M-PROGRAMM" && control.Text != "" && !staged {
			u.program = control.Text
			break
		}
	}
	return u.settle(ctx, snapshot)
}

func isLogonScreen(snapshot uiSnapshot) bool {
	user, password := false, false
	for _, control := range snapshot.Controls {
		user = user || control.Name == "RSYST-BNAME"
		password = password || control.Name == "RSYST-BCODE"
	}
	return user && password
}

// settle answers only exact layouts already accepted by live A4H. An unknown
// callback remains visible as a blocked state with its bounded wire regions.
func (u *sapUI) settle(ctx context.Context, snapshot uiSnapshot) (uiSnapshot, error) {
	for replies := 0; snapshot.ControlPending && replies < 16; replies++ {
		if snapshot.PendingCall == nil || !snapshot.PendingCall.Supported {
			return snapshot, nil
		}
		args := pendingCallbackReplyArgs{ExpectedRevision: snapshot.Revision}
		if snapshot.PendingCall.ReplyProfile == "a4h_editor_document" {
			if u.program == "" {
				return snapshot, nil
			}
			args.Program = u.program
		}
		var err error
		snapshot, err = u.live.respondPendingCallback(ctx, args)
		if err != nil {
			return uiSnapshot{}, err
		}
	}
	return snapshot, nil
}

func sapRole(control uiControl) string {
	switch control.Kind {
	case "input":
		return "textbox"
	case "button":
		return "button"
	case "function":
		return "function"
	case "radio":
		return "radio"
	case "checkbox":
		return "checkbox"
	case "dropdown":
		return "combobox"
	case "menu_item", "submenu_item", "submenu_parent", "unresolved_submenu_entry":
		return "menuitem"
	case "editor":
		return "editor"
	case "grid":
		return "grid"
	case "text_run", "box_run", "text_fragment":
		return "text"
	case "positioned_rows":
		return "group"
	default:
		return control.Kind
	}
}

func sapControlName(control uiControl) string {
	if control.Kind == "input" || control.Kind == "dropdown" || control.Kind == "editor" || control.Kind == "grid" {
		if control.Name != "" {
			return control.Name
		}
	}
	if control.Text != "" {
		return sapCaption(control.Text)
	}
	if control.Name != "" {
		return control.Name
	}
	return control.ID
}

// Dynpro pushbutton text can carry an SAP icon and tooltip prefix, for example
// @10\QDisplay@ Display. The suffix is the user-visible caption; preserve the
// full observed text on the underlying control for diagnostics.
func sapCaption(text string) string {
	if !strings.HasPrefix(text, "@") {
		return text
	}
	closeAt := strings.Index(text[1:], "@")
	if closeAt < 0 {
		return text
	}
	marker := text[1 : closeAt+1]
	if visible := strings.TrimSpace(text[closeAt+2:]); visible != "" {
		return visible
	}
	if tooltipAt := strings.Index(marker, "\\Q"); tooltipAt >= 0 {
		return marker[tooltipAt+2:]
	}
	return text
}

func sapMenuPath(snapshot uiSnapshot, control uiControl) string {
	if control.Source != "menu" && control.Source != "menu_tree" {
		return ""
	}
	parts := []string{sapCaption(control.Text)}
	parentID := control.ParentID
	for depth := 0; parentID != "" && depth < 5; depth++ {
		found := false
		for _, candidate := range snapshot.Controls {
			if candidate.ID == parentID {
				parts = append([]string{sapCaption(candidate.Text)}, parts...)
				parentID = candidate.ParentID
				found = true
				break
			}
		}
		if !found {
			break
		}
	}
	if control.Menu != "" {
		parts = append([]string{control.Menu}, parts...)
	}
	return strings.Join(parts, " > ")
}

func sapHasAction(control uiControl, action string) bool {
	for _, available := range control.Actions {
		if available == action {
			return true
		}
	}
	return false
}

func sapPreview(value string) (string, bool) {
	runes := []rune(value)
	if len(runes) <= 160 {
		return value, false
	}
	return string(runes[:160]), true
}

func (u *sapUI) view(snapshot uiSnapshot) sapView {
	if u.stagedRevision != "" && u.stagedRevision != snapshot.Revision {
		u.staged, u.stagedRevision = nil, ""
	}
	view := sapView{Status: "ready", Revision: snapshot.Revision,
		Tree:    sapTree{Role: "window", Name: snapshot.Title, Children: []sapTreeNode{}},
		Message: snapshot.Diagnostic, SAPMessage: snapshot.StatusMessage,
		ClassicList: snapshot.ClassicList, Grid: snapshot.Grid,
		WireRegions: snapshot.WireRegions, Limitations: snapshot.Limitations}
	if snapshot.StatusMessage != nil && snapshot.StatusMessage.FullText != "" {
		view.Message = snapshot.StatusMessage.Type + ": " + snapshot.StatusMessage.FullText
	}
	if snapshot.DialogLayers > 1 {
		view.Tree.Children = append(view.Tree.Children, sapTreeNode{Role: "dialog", Name: "Active dialog"})
	}
	if snapshot.ControlPending {
		view.Status = "blocked"
		view.Recovery = "sap_reset"
		view.Pending = &sapPendingInfo{Kind: "rfc_tr_00", WireSource: "pending_call",
			Reason: "Control Framework callback has no safe automatic reply"}
		if snapshot.PendingCall != nil {
			view.Pending.Kind = snapshot.PendingCall.Kind
			view.Pending.Supported = snapshot.PendingCall.Supported
			view.Pending.Reason = snapshot.PendingCall.Reason
			if snapshot.PendingCall.ReplyProfile == "a4h_editor_document" && u.program == "" {
				view.Pending.Reason = "The editor document callback requires a report name from the current screen; it cannot be answered safely yet"
			}
		}
	} else if snapshot.BulkOnly || snapshot.Incomplete {
		view.Status = "limited"
	} else if isLogonScreen(snapshot) {
		view.Status = "logon_required"
	} else if strings.HasPrefix(snapshot.Diagnostic, "E:") ||
		strings.HasPrefix(snapshot.Diagnostic, "A:") ||
		strings.HasPrefix(snapshot.Diagnostic, "X:") {
		view.Status = "sap_error"
		if snapshot.StatusMessage == nil || snapshot.StatusMessage.FullText == "" {
			view.Limitations = append(view.Limitations,
				"SAP returned an error without a complete rendered status line in the observed DIAG response")
		}
	} else if len(u.staged) > 0 {
		view.Status = "staged"
	}
	view.StagedFields = len(u.staged)
	menuTitles := map[string]bool{}
	for _, control := range snapshot.Controls {
		if (control.Source == "menu" || control.Source == "menu_tree") && control.Menu != "" {
			menuTitles[control.Menu] = true
		}
	}
	for title := range menuTitles {
		view.Menus = append(view.Menus, title)
	}
	sort.Strings(view.Menus)
	const maxNodes = 120
	shown := 0
	listShown := 0
	controls := append([]uiControl(nil), snapshot.Controls...)
	sort.SliceStable(controls, func(i, j int) bool {
		priority := func(control uiControl) int {
			switch {
			case control.Kind == "editor" || control.Kind == "grid":
				return 0
			case control.Source == "dynpro":
				return 1
			case control.Source == "function":
				return 2
			case control.Source == "menu" || control.Source == "menu_tree":
				return 3
			case control.Source == "classic_list":
				return 4
			default:
				return 5
			}
		}
		return priority(controls[i]) < priority(controls[j])
	})
	for _, control := range controls {
		if control.Source == "menu" || control.Source == "menu_tree" {
			continue
		}
		if control.Source == "wire_text" {
			view.Omitted++
			continue
		}
		if control.Source == "classic_list" {
			if listShown >= 40 {
				view.Omitted++
				continue
			}
			listShown++
		}
		if shown >= maxNodes {
			view.Omitted++
			continue
		}
		shown++
		node := sapTreeNode{Role: sapRole(control), Name: sapControlName(control),
			ID: control.ID, State: control.State, Source: control.Source,
			Path: sapMenuPath(snapshot, control), Redacted: control.Redacted,
			Row: control.Row, Column: control.Column, Rows: control.RowCount,
			Columns: control.ColumnCount, Limitation: control.Limitation}
		if control.Kind == "input" || control.Kind == "editor" {
			if !control.Redacted {
				node.Value, node.Truncated = sapPreview(control.Text)
			}
		} else if control.Kind == "dropdown" {
			node.Value = control.SelectedKey
		} else if control.Kind == "checkbox" || control.Kind == "radio" {
			node.Value = control.State
		}
		if value, staged := u.staged[control.ID]; staged {
			node.Value, node.Truncated = sapPreview(value)
			node.Pending = true
		}
		if sapHasAction(control, "set_text") {
			node.Actions = append(node.Actions, "set_value")
		}
		if sapHasAction(control, "click") {
			if control.Kind == "radio" || control.Kind == "checkbox" {
				node.Actions = append(node.Actions, "select")
			} else {
				node.Actions = append(node.Actions, "click")
			}
		}
		if sapHasAction(control, "read_rows") || control.Kind == "editor" || control.Truncated {
			node.Actions = append(node.Actions, "read")
		}
		if sapHasAction(control, "select_key") {
			node.Actions = append(node.Actions, "select")
			node.Limitation = "Dropdown option labels are unavailable; sap_select requires an observed one-byte key"
		}
		view.Tree.Children = append(view.Tree.Children, node)
	}
	return view
}

func (u *sapUI) menuView(ctx context.Context, snapshot uiSnapshot, path []string) sapView {
	view := u.present(ctx, snapshot)
	view.Tree.Children = []sapTreeNode{}
	view.Omitted = 0
	prefix := strings.Join(path, " > ")
	for _, control := range snapshot.Controls {
		if control.Source != "menu" && control.Source != "menu_tree" {
			continue
		}
		menuPath := sapMenuPath(snapshot, control)
		if prefix != "" && !strings.EqualFold(menuPath, prefix) &&
			!strings.HasPrefix(strings.ToLower(menuPath), strings.ToLower(prefix)+" > ") {
			continue
		}
		node := sapTreeNode{Role: "menuitem", Name: sapControlName(control),
			ID: control.ID, Source: control.Source, Path: menuPath,
			State: control.State, Limitation: control.Limitation}
		if sapHasAction(control, "click") {
			node.Actions = []string{"click"}
		}
		view.Tree.Children = append(view.Tree.Children, node)
	}
	return view
}

func emptyLocator(locator sapLocator) bool {
	return locator.ID == "" && locator.Role == "" && locator.Name == "" && locator.Source == ""
}

func matchLocator(snapshot uiSnapshot, locator sapLocator) (uiControl, error) {
	if emptyLocator(locator) {
		return uiControl{}, errors.New("target needs an id, role, name, or source from sap_screen")
	}
	var matches []uiControl
	for _, control := range snapshot.Controls {
		if locator.ID != "" && locator.ID != control.ID ||
			locator.Role != "" && !strings.EqualFold(locator.Role, sapRole(control)) ||
			locator.Name != "" && !strings.EqualFold(locator.Name, sapControlName(control)) ||
			locator.Source != "" && !strings.EqualFold(locator.Source, control.Source) {
			continue
		}
		matches = append(matches, control)
	}
	if len(matches) == 1 {
		return matches[0], nil
	}
	if len(matches) == 0 {
		return uiControl{}, errors.New("no control matches target on the current screen; call sap_screen")
	}
	ids := make([]string, 0, min(8, len(matches)))
	for _, match := range matches[:min(8, len(matches))] {
		ids = append(ids, match.ID+" ("+sapRole(match)+" "+sapControlName(match)+")")
	}
	return uiControl{}, fmt.Errorf("target matches %d controls; add role, name, or id: %s", len(matches), strings.Join(ids, ", "))
}

func (u *sapUI) screen(ctx context.Context) (sapView, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	snapshot, err := u.ensure(ctx)
	if err != nil {
		return sapView{}, err
	}
	return u.present(ctx, snapshot), nil
}

func (u *sapUI) reset(ctx context.Context) (sapView, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if _, err := u.live.current(); err == nil {
		if err := u.live.close(); err != nil {
			return sapView{}, err
		}
	}
	u.logonAttempted = false
	u.staged, u.stagedRevision = nil, ""
	u.program = ""
	snapshot, err := u.ensure(ctx)
	if err != nil {
		return sapView{}, err
	}
	return u.present(ctx, snapshot), nil
}

func (u *sapUI) navigate(ctx context.Context, args sapNavigateArgs) (sapView, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	snapshot, err := u.ensure(ctx)
	if err != nil {
		return sapView{}, err
	}
	if snapshot.ControlPending || snapshot.BulkOnly || isLogonScreen(snapshot) {
		return u.present(ctx, snapshot), nil
	}
	if args.Transaction != "" {
		if args.Action != "" || len(u.staged) > 0 {
			return sapView{}, errors.New("transaction navigation cannot be combined with another action or staged fields")
		}
		for _, r := range args.Transaction {
			if !((r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') ||
				(r >= '0' && r <= '9') || r == '_') {
				return sapView{}, errors.New("transaction code must contain only letters, digits, or underscore")
			}
		}
		if len(args.Transaction) > 20 {
			return sapView{}, errors.New("transaction code is too long")
		}
		_, err = u.live.submitWithActionExpected(ctx, nil, false, "/n"+strings.ToUpper(args.Transaction), -1, snapshot.Revision)
	} else {
		switch strings.ToLower(args.Action) {
		case "enter":
			fields := u.staged
			u.staged, u.stagedRevision = nil, ""
			if len(fields) == 0 {
				_, err = u.live.submitWithActionExpected(ctx, nil, false, "", -1, snapshot.Revision)
			} else {
				_, err = u.live.submitControls(ctx, uiSubmitArgs{ExpectedRevision: snapshot.Revision, Fields: fields})
			}
		case "back":
			if len(u.staged) > 0 {
				return sapView{}, errors.New("staged fields exist; submit with enter or clear them before Back")
			}
			var back *uiControl
			for i := range snapshot.Controls {
				c := &snapshot.Controls[i]
				if c.Source == "function" && strings.EqualFold(c.Text, "Back") && sapHasAction(*c, "click") {
					back = c
					break
				}
			}
			if back == nil {
				return sapView{}, errors.New("Back is not advertised as an actionable control on this screen")
			}
			_, err = u.live.clickControl(ctx, uiControlIDArgs{ID: back.ID, ExpectedRevision: snapshot.Revision})
		default:
			return sapView{}, errors.New("provide a transaction or action enter/back")
		}
	}
	if err != nil {
		return sapView{}, err
	}
	snapshot, err = u.live.listControls()
	if err != nil {
		return sapView{}, err
	}
	snapshot, err = u.settle(ctx, snapshot)
	if err != nil {
		return sapView{}, err
	}
	return u.present(ctx, snapshot), nil
}

func (u *sapUI) setValue(ctx context.Context, args sapSetValueArgs) (sapView, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	snapshot, err := u.ensure(ctx)
	if err != nil {
		return sapView{}, err
	}
	if snapshot.ControlPending || snapshot.BulkOnly || isLogonScreen(snapshot) {
		return u.present(ctx, snapshot), nil
	}
	control, err := matchLocator(snapshot, args.Target)
	if err != nil {
		return sapView{}, err
	}
	if !sapHasAction(control, "set_text") || control.Kind != "input" || control.Name == "" {
		return sapView{}, fmt.Errorf("%s does not advertise an editable dynpro value: %s", control.ID, control.Limitation)
	}
	if u.stagedRevision != "" && u.stagedRevision != snapshot.Revision {
		u.staged = nil
	}
	if u.staged == nil {
		u.staged = make(map[string]string)
	}
	u.staged[control.ID] = args.Value
	u.stagedRevision = snapshot.Revision
	if control.Name == "RS38M-PROGRAMM" {
		u.program = args.Value
	}
	return u.present(ctx, snapshot), nil
}

func (u *sapUI) click(ctx context.Context, args sapClickArgs) (sapView, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	snapshot, err := u.ensure(ctx)
	if err != nil {
		return sapView{}, err
	}
	if snapshot.ControlPending || snapshot.BulkOnly || isLogonScreen(snapshot) {
		return u.present(ctx, snapshot), nil
	}
	control, err := matchLocator(snapshot, args.Target)
	if err != nil {
		return sapView{}, err
	}
	if !sapHasAction(control, "click") {
		return sapView{}, fmt.Errorf("%s does not advertise click: %s", control.ID, control.Limitation)
	}
	if len(u.staged) > 0 {
		fields := u.staged
		u.staged, u.stagedRevision = nil, ""
		if control.Source == "dynpro" && control.Kind == "button" {
			_, err = u.live.submitControls(ctx, uiSubmitArgs{ExpectedRevision: snapshot.Revision,
				Fields: fields, ActionID: control.ID})
		} else {
			// SAP's validated function/menu/list PAIs cannot carry changed fields.
			// Submit Enter, settle callbacks, then locate the action again. Do not
			// click if Enter changed the logical screen or target.
			oldTitle, oldLayers := snapshot.Title, snapshot.DialogLayers
			_, err = u.live.submitControls(ctx, uiSubmitArgs{ExpectedRevision: snapshot.Revision,
				Fields: fields})
			if err == nil {
				snapshot, err = u.live.listControls()
			}
			if err == nil {
				snapshot, err = u.settle(ctx, snapshot)
			}
			if err != nil {
				return sapView{}, err
			}
			if snapshot.ControlPending || snapshot.BulkOnly || snapshot.Title != oldTitle ||
				snapshot.DialogLayers != oldLayers {
				view := u.present(ctx, snapshot)
				view.Status = "partial"
				view.Message = "Staged fields were submitted with Enter; the screen changed before the requested click"
				return view, nil
			}
			refreshed, matchErr := matchLocator(snapshot, args.Target)
			if matchErr != nil || refreshed.ID != control.ID || refreshed.Kind != control.Kind ||
				!sapHasAction(refreshed, "click") {
				view := u.present(ctx, snapshot)
				view.Status = "partial"
				view.Message = "Staged fields were submitted with Enter; the requested control is no longer an unambiguous click target"
				return view, nil
			}
			_, err = u.live.clickControl(ctx, uiControlIDArgs{ID: refreshed.ID,
				ExpectedRevision: snapshot.Revision})
		}
	} else {
		_, err = u.live.clickControl(ctx, uiControlIDArgs{ID: control.ID, ExpectedRevision: snapshot.Revision})
	}
	if err != nil {
		return sapView{}, err
	}
	snapshot, err = u.live.listControls()
	if err != nil {
		return sapView{}, err
	}
	snapshot, err = u.settle(ctx, snapshot)
	if err != nil {
		return sapView{}, err
	}
	return u.present(ctx, snapshot), nil
}

func (u *sapUI) selectControl(ctx context.Context, args sapSelectArgs) (sapView, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	snapshot, err := u.ensure(ctx)
	if err != nil {
		return sapView{}, err
	}
	if snapshot.ControlPending || snapshot.BulkOnly || isLogonScreen(snapshot) {
		return u.present(ctx, snapshot), nil
	}
	control, err := matchLocator(snapshot, args.Target)
	if err != nil {
		return sapView{}, err
	}
	if control.Kind == "dropdown" {
		if args.Checked != nil {
			return sapView{}, errors.New("checked applies only to radio buttons and checkboxes")
		}
		if !sapHasAction(control, "select_key") {
			return sapView{}, fmt.Errorf("%s does not advertise dropdown selection: %s", control.ID, control.Limitation)
		}
		if args.Key == "" {
			return sapView{}, errors.New("this dropdown requires a one-byte key; option labels are not decoded")
		}
		if args.Key == control.SelectedKey {
			return u.present(ctx, snapshot), nil
		}
		_, err = u.live.selectControlKey(ctx, uiSelectKeyArgs{
			ID: control.ID, ExpectedRevision: snapshot.Revision, Key: args.Key,
			Fields: u.staged})
		if err != nil {
			return sapView{}, err
		}
		u.staged, u.stagedRevision = nil, ""
		snapshot, err = u.live.listControls()
		if err != nil {
			return sapView{}, err
		}
		snapshot, err = u.settle(ctx, snapshot)
		if err != nil {
			return sapView{}, err
		}
		return u.present(ctx, snapshot), nil
	}
	if args.Key != "" {
		return sapView{}, errors.New("key applies only to dropdowns")
	}
	if len(u.staged) > 0 {
		return sapView{}, errors.New("submit or clear staged fields before selecting a radio button or checkbox")
	}
	if control.Kind != "radio" && control.Kind != "checkbox" {
		return sapView{}, fmt.Errorf("%s is not a supported radio or checkbox selection; %s", control.ID, control.Limitation)
	}
	if !sapHasAction(control, "click") {
		return sapView{}, fmt.Errorf("%s does not advertise selection: %s", control.ID, control.Limitation)
	}
	want := true
	if args.Checked != nil {
		want = *args.Checked
	}
	if control.Kind == "radio" && !want {
		return sapView{}, errors.New("a radio option cannot be deselected directly")
	}
	if (control.State == "checked") == want {
		return u.present(ctx, snapshot), nil
	}
	_, err = u.live.clickControl(ctx, uiControlIDArgs{ID: control.ID, ExpectedRevision: snapshot.Revision})
	if err != nil {
		return sapView{}, err
	}
	snapshot, err = u.live.listControls()
	if err != nil {
		return sapView{}, err
	}
	snapshot, err = u.settle(ctx, snapshot)
	if err != nil {
		return sapView{}, err
	}
	return u.present(ctx, snapshot), nil
}

func (u *sapUI) windowMenu(ctx context.Context, args sapWindowMenuArgs) (sapView, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	snapshot, err := u.ensure(ctx)
	if err != nil {
		return sapView{}, err
	}
	if len(args.Path) == 0 || len(args.Path) == 1 {
		view := u.menuView(ctx, snapshot, args.Path)
		if len(args.Path) == 1 && len(view.Tree.Children) == 0 {
			return sapView{}, fmt.Errorf("menu %q is not observed on the current screen", args.Path[0])
		}
		return view, nil
	}
	if snapshot.ControlPending || snapshot.BulkOnly || isLogonScreen(snapshot) {
		return u.present(ctx, snapshot), nil
	}
	if len(u.staged) > 0 {
		return sapView{}, errors.New("submit or clear staged fields before choosing a menu item")
	}
	want := strings.Join(args.Path, " > ")
	var matches []uiControl
	for _, control := range snapshot.Controls {
		if (control.Source == "menu" || control.Source == "menu_tree") &&
			strings.EqualFold(sapMenuPath(snapshot, control), want) {
			matches = append(matches, control)
		}
	}
	if len(matches) != 1 {
		return sapView{}, fmt.Errorf("menu path %q matched %d items; use the exact path shown in sap_screen", want, len(matches))
	}
	if !sapHasAction(matches[0], "click") {
		return sapView{}, fmt.Errorf("menu item %q has no validated activation: %s", want, matches[0].Limitation)
	}
	_, err = u.live.clickControl(ctx, uiControlIDArgs{ID: matches[0].ID, ExpectedRevision: snapshot.Revision})
	if err != nil {
		return sapView{}, err
	}
	snapshot, err = u.live.listControls()
	if err != nil {
		return sapView{}, err
	}
	snapshot, err = u.settle(ctx, snapshot)
	if err != nil {
		return sapView{}, err
	}
	return u.present(ctx, snapshot), nil
}

func (u *sapUI) read(ctx context.Context, args sapReadArgs) (sapReadResult, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	snapshot, err := u.ensure(ctx)
	if err != nil {
		return sapReadResult{}, err
	}
	result := sapReadResult{Screen: u.present(ctx, snapshot)}
	limit := args.Limit
	if limit == 0 {
		limit = 20
	}
	if emptyLocator(args.Target) && snapshot.ClassicList != nil {
		page, err := u.live.readClassicListLines(classicListReadArgs{
			ExpectedRevision: snapshot.Revision, Start: args.Start, Limit: limit})
		if err != nil {
			return sapReadResult{}, err
		}
		result.ListLines = &page
		return result, nil
	}
	control, err := matchLocator(snapshot, args.Target)
	if err != nil {
		return sapReadResult{}, err
	}
	if !sapHasAction(control, "read") {
		return sapReadResult{}, fmt.Errorf("%s is not readable", control.ID)
	}
	switch control.Kind {
	case "grid":
		page, err := u.live.readDisplayedGridRows(uiGridRowsArgs{ID: control.ID,
			ExpectedRevision: snapshot.Revision, Start: args.Start, Limit: limit})
		if err != nil {
			return sapReadResult{}, err
		}
		result.GridRows = &page
	case "positioned_rows":
		page, err := u.live.readDynproRows(uiDynproRowsArgs{ID: control.ID,
			ExpectedRevision: snapshot.Revision, Start: args.Start, Limit: limit})
		if err != nil {
			return sapReadResult{}, err
		}
		result.DynproRows = &page
	case "repeated_text_groups":
		page, err := u.live.readWireTableRows(wireTableRowsArgs{ID: control.ID,
			ExpectedRevision: snapshot.Revision, Start: args.Start, Limit: limit})
		if err != nil {
			return sapReadResult{}, err
		}
		result.WireGroups = &page
	default:
		read, err := u.live.readControl(uiControlIDArgs{ID: control.ID, ExpectedRevision: snapshot.Revision})
		if err != nil {
			return sapReadResult{}, err
		}
		result.Control = &read
	}
	return result, nil
}

func (u *sapUI) inspect(ctx context.Context, args sapInspectArgs) (sapInspectResult, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	snapshot, err := u.ensure(ctx)
	if err != nil {
		return sapInspectResult{}, err
	}
	limit := args.Limit
	if limit == 0 {
		limit = 256
	}
	wire, err := u.live.readWireRegion(wireRegionReadArgs{ExpectedRevision: snapshot.Revision,
		Source: args.Source, Offset: args.Offset, Limit: limit})
	if err != nil {
		return sapInspectResult{}, err
	}
	return sapInspectResult{Screen: u.present(ctx, snapshot), Wire: wire}, nil
}

func registerSAPUITools(server *mcp.Server, live *liveSession, address string) {
	u := &sapUI{live: live, address: address}
	mcp.AddTool(server, &mcp.Tool{Name: "sap_screen", Description: "Connect and log on using server environment credentials if needed; return the current SAP window as a compact control tree with actions and limitations."},
		func(ctx context.Context, _ *mcp.CallToolRequest, _ probeArgs) (*mcp.CallToolResult, sapView, error) {
			view, err := u.screen(ctx)
			return nil, view, err
		})
	mcp.AddTool(server, &mcp.Tool{Name: "sap_reset", Description: "Abandon the current headless DIAG session, including an unsupported callback or staged fields, then connect and log on again. Return the fresh SAP screen tree."},
		func(ctx context.Context, _ *mcp.CallToolRequest, _ probeArgs) (*mcp.CallToolResult, sapView, error) {
			view, err := u.reset(ctx)
			return nil, view, err
		})
	mcp.AddTool(server, &mcp.Tool{Name: "sap_navigate", Description: "Open a transaction, press Enter, or go Back. Return the resulting SAP screen tree. Staged fields are submitted with Enter."},
		func(ctx context.Context, _ *mcp.CallToolRequest, args sapNavigateArgs) (*mcp.CallToolResult, sapView, error) {
			view, err := u.navigate(ctx, args)
			return nil, view, err
		})
	mcp.AddTool(server, &mcp.Tool{Name: "sap_click", Description: "Click one uniquely located control that advertises click; submit staged dynpro fields with a button. Return the resulting SAP screen tree."},
		func(ctx context.Context, _ *mcp.CallToolRequest, args sapClickArgs) (*mcp.CallToolResult, sapView, error) {
			view, err := u.click(ctx, args)
			return nil, view, err
		})
	mcp.AddTool(server, &mcp.Tool{Name: "sap_set_value", Description: "Stage a value in one visible editable dynpro textbox without sending Enter. The returned tree marks it pending; sap_click on a dynpro button or sap_navigate enter submits it."},
		func(ctx context.Context, _ *mcp.CallToolRequest, args sapSetValueArgs) (*mcp.CallToolResult, sapView, error) {
			view, err := u.setValue(ctx, args)
			return nil, view, err
		})
	mcp.AddTool(server, &mcp.Tool{Name: "sap_select", Description: "Select an advertised radio or checkbox, or a dropdown by an observed one-byte key, and return the resulting SAP screen tree. Dropdown option labels are not decoded; grids and trees remain read-only."},
		func(ctx context.Context, _ *mcp.CallToolRequest, args sapSelectArgs) (*mcp.CallToolResult, sapView, error) {
			view, err := u.selectControl(ctx, args)
			return nil, view, err
		})
	mcp.AddTool(server, &mcp.Tool{Name: "sap_window_menu", Description: "Read the current menu hierarchy or activate one exact, advertised menu leaf by title path. Return the resulting SAP screen tree."},
		func(ctx context.Context, _ *mcp.CallToolRequest, args sapWindowMenuArgs) (*mcp.CallToolResult, sapView, error) {
			view, err := u.windowMenu(ctx, args)
			return nil, view, err
		})
	mcp.AddTool(server, &mcp.Tool{Name: "sap_read", Description: "Read full control text or a page of classic list, ALV grid, or positioned dynpro rows. Also return the current SAP screen tree."},
		func(ctx context.Context, _ *mcp.CallToolRequest, args sapReadArgs) (*mcp.CallToolResult, sapReadResult, error) {
			result, err := u.read(ctx, args)
			return nil, result, err
		})
	mcp.AddTool(server, &mcp.Tool{Name: "sap_inspect", Description: "When interpretation is limited, read a bounded observed wire region by source from sap_screen. Wire data can contain business content; no capture is stored."},
		func(ctx context.Context, _ *mcp.CallToolRequest, args sapInspectArgs) (*mcp.CallToolResult, sapInspectResult, error) {
			result, err := u.inspect(ctx, args)
			return nil, result, err
		})
}
