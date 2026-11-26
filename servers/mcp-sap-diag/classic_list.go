package main

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/oisee/open-diag-go/pkg/diag"
)

// A complete SBA/SFE/SLC/text quartet distinguishes a classic ABAP list run
// from VARINFO text used elsewhere in a DIAG frame. The pinned open-diag-go
// parser provides the position and display attributes for each quartet.
func classicListSegments(items []diag.Item) []diag.ListSegment {
	var segments []diag.ListSegment
	for i := 0; i+3 < len(items); i++ {
		first, second, third, fourth := items[i], items[i+1], items[i+2], items[i+3]
		if first.Type != diag.ItemSBA || len(first.Value) != 2 ||
			second.Type != diag.ItemSFE || len(second.Value) != 3 ||
			third.Type != diag.ItemSLC || len(third.Value) != 2 ||
			fourth.Type != diag.ItemAPPL || fourth.ID != 0x0c || fourth.SID != 0x0b {
			continue
		}
		parsed := diag.ParseListItems(items[i : i+4])
		if len(parsed) != 1 || parsed[0].Status != diag.Confirmed || parsed[0].Length != len(fourth.Value) {
			continue
		}
		segments = append(segments, parsed[0])
		i += 3
	}
	return segments
}

func classicListDisplayText(segment diag.ListSegment) string {
	if !segment.Box() {
		return segment.Text
	}
	var b strings.Builder
	for i := 0; i < len(segment.Text); i++ {
		b.WriteRune(diag.BoxGlyph(segment.Text[i]))
	}
	return b.String()
}

type classicListSummary struct {
	Runs  int `json:"runs"`
	Lines int `json:"lines"`
	Shown int `json:"runs_shown"`
}

type classicListReadArgs struct {
	ExpectedRevision string `json:"expected_revision" jsonschema:"Revision returned by diag_list_controls"`
	Start            int    `json:"start" jsonschema:"Zero-based line index"`
	Limit            int    `json:"limit" jsonschema:"Number of list lines to read, 1 through 100"`
}

type classicListRun struct {
	Column int    `json:"column"`
	Text   string `json:"text"`
	Color  int    `json:"color"`
	Box    bool   `json:"box,omitempty"`
}

type classicListLine struct {
	Row  int              `json:"row"`
	Runs []classicListRun `json:"runs"`
}

type classicListPage struct {
	Start   int               `json:"start"`
	Total   int               `json:"total_lines"`
	Lines   []classicListLine `json:"lines"`
	HasMore bool              `json:"has_more"`
}

type classicListRunsArgs struct {
	ExpectedRevision string `json:"expected_revision" jsonschema:"Revision returned by diag_list_controls"`
	Start            int    `json:"start" jsonschema:"Zero-based run index in wire order"`
	Limit            int    `json:"limit" jsonschema:"Number of runs, 1 through 100"`
}

type classicListRunsPage struct {
	Start   int         `json:"start"`
	Total   int         `json:"total_runs"`
	Runs    []uiControl `json:"runs"`
	HasMore bool        `json:"has_more"`
}

func classicListRunControl(index int, segment diag.ListSegment, layer int, clickable bool) uiControl {
	control := uiControl{ID: fmt.Sprintf("list:%d", index), Source: "classic_list",
		Kind: "text_run", Row: segment.Row, Column: segment.Col,
		Color: int(segment.Color), Box: segment.Box(), Text: classicListDisplayText(segment),
		Layer: layer, Actions: []string{"read"}}
	if control.Box {
		control.Kind = "box_run"
	}
	if clickable && !control.Box && control.Text != "" {
		control.Actions = append(control.Actions, "click")
	}
	return control
}

func readClassicListRuns(items []diag.Item, current screen, args classicListRunsArgs) (classicListRunsPage, error) {
	if args.Start < 0 || args.Limit < 1 || args.Limit > 100 {
		return classicListRunsPage{}, errors.New("start must be nonnegative and limit must be 1 through 100")
	}
	segments := classicListSegments(items)
	if len(segments) == 0 {
		return classicListRunsPage{}, errors.New("current screen has no supported classic ABAP list")
	}
	if args.Start > len(segments) {
		return classicListRunsPage{}, fmt.Errorf("start %d exceeds %d list runs", args.Start, len(segments))
	}
	end := min(args.Start+args.Limit, len(segments))
	active := activeScreenItems(items)
	clickable := !current.ControlPending && dialogLayerCount(items) <= 1 &&
		len(classicListSegments(active)) > 0 &&
		strings.EqualFold(strings.TrimSpace(diag.FunctionLabels(active)[2]), "Choose")
	page := classicListRunsPage{Start: args.Start, Total: len(segments),
		Runs: make([]uiControl, 0, end-args.Start), HasMore: end < len(segments)}
	for index := args.Start; index < end; index++ {
		page.Runs = append(page.Runs, classicListRunControl(index, segments[index],
			dialogLayerCount(items)-1, clickable))
	}
	return page, nil
}

func lookupPagedClassicListRun(items []diag.Item, current screen, args uiControlIDArgs,
	action string) (uiControl, error) {
	if !strings.HasPrefix(args.ID, "list:") {
		return uiControl{}, fmt.Errorf("control %s is not on the current screen", args.ID)
	}
	index, err := strconv.Atoi(strings.TrimPrefix(args.ID, "list:"))
	if err != nil || index < 0 {
		return uiControl{}, errors.New("classic-list control ID is invalid")
	}
	page, err := readClassicListRuns(items, current, classicListRunsArgs{Start: index, Limit: 1})
	if err != nil {
		return uiControl{}, err
	}
	if len(page.Runs) != 1 {
		return uiControl{}, errors.New("classic-list control is no longer available")
	}
	for _, supported := range page.Runs[0].Actions {
		if supported == action {
			return page.Runs[0], nil
		}
	}
	return uiControl{}, fmt.Errorf("control %s does not support %s", args.ID, action)
}

func (s *liveSession) lookupPagedClassicListRun(args uiControlIDArgs, action string) (uiControl, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conn == nil {
		return uiControl{}, errors.New("no DIAG session is open")
	}
	if args.ExpectedRevision == "" || checkExpectedRevision(s.state, args.ExpectedRevision) != nil {
		return uiControl{}, errors.New("screen revision changed; call diag_list_controls again")
	}
	return lookupPagedClassicListRun(s.state.screenItems, s.state.screen, args, action)
}

func (s *liveSession) readClassicListRuns(args classicListRunsArgs) (classicListRunsPage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conn == nil {
		return classicListRunsPage{}, errors.New("no DIAG session is open")
	}
	if err := checkExpectedRevision(s.state, args.ExpectedRevision); err != nil || args.ExpectedRevision == "" {
		return classicListRunsPage{}, errors.New("screen revision changed; call diag_list_controls again")
	}
	return readClassicListRuns(s.state.screenItems, s.state.screen, args)
}

func readClassicListPage(items []diag.Item, args classicListReadArgs) (classicListPage, error) {
	if args.Start < 0 || args.Limit < 1 || args.Limit > 100 {
		return classicListPage{}, errors.New("start must be nonnegative and limit must be 1 through 100")
	}
	segments := classicListSegments(items)
	if len(segments) == 0 {
		return classicListPage{}, errors.New("current screen has no supported classic ABAP list")
	}
	lines := diag.GroupListLines(segments)
	if args.Start > len(lines) {
		return classicListPage{}, fmt.Errorf("start %d exceeds %d list lines", args.Start, len(lines))
	}
	end := len(lines)
	if args.Limit < len(lines)-args.Start {
		end = args.Start + args.Limit
	}
	page := classicListPage{Start: args.Start, Total: len(lines), Lines: []classicListLine{}, HasMore: end < len(lines)}
	for _, line := range lines[args.Start:end] {
		result := classicListLine{Row: line.Row, Runs: []classicListRun{}}
		for _, segment := range line.Segments {
			result.Runs = append(result.Runs, classicListRun{Column: segment.Col,
				Text: classicListDisplayText(segment), Color: int(segment.Color), Box: segment.Box()})
		}
		page.Lines = append(page.Lines, result)
	}
	return page, nil
}

func (s *liveSession) readClassicListLines(args classicListReadArgs) (classicListPage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conn == nil {
		return classicListPage{}, errors.New("no DIAG session is open")
	}
	if args.ExpectedRevision == "" || args.ExpectedRevision != revisionForItems(s.state.screenItems,
		s.state.bulkItems, s.state.recentItems, s.state.screen.ControlPending) {
		return classicListPage{}, errors.New("screen revision changed; call diag_list_controls again")
	}
	return readClassicListPage(s.state.screenItems, args)
}
