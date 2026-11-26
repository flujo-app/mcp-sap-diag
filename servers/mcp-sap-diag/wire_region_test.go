package main

import (
	"strings"
	"testing"

	"github.com/oisee/open-diag-go/pkg/diag"
)

func TestReadWireRegionPagesAcrossChunksAndRejectsStaleRevision(t *testing.T) {
	state := dialogState{bulkItems: [][]byte{[]byte("abc"), []byte("defg")}}
	revision := revisionForItems(nil, state.bulkItems, nil, false)
	page, err := readWireRegionFromState(state, wireRegionReadArgs{
		ExpectedRevision: revision, Source: "bulk", Offset: 2, Limit: 4,
	})
	if err != nil {
		t.Fatal(err)
	}
	if page.Hex != "63646566" || page.TotalBytes != 7 || !page.HasMore ||
		len(page.SHA256) != 64 {
		t.Fatalf("wrong cross-chunk page: %+v", page)
	}
	if _, err := readWireRegionFromState(state, wireRegionReadArgs{
		ExpectedRevision: "stale", Source: "bulk", Offset: 0, Limit: 1,
	}); err == nil || !strings.Contains(err.Error(), "revision") {
		t.Fatalf("stale revision was not rejected: %v", err)
	}
	if _, err := readWireRegionFromState(state, wireRegionReadArgs{
		ExpectedRevision: revision, Source: "bulk", Offset: 0, Limit: 4097,
	}); err == nil {
		t.Fatal("unbounded wire read was accepted")
	}
}

func TestPendingWireRegionOnlyExposesCurrentCallback(t *testing.T) {
	item := diag.Item{Type: diag.ItemAPPL, ID: 0x08, SID: 0x00, Value: []byte{0x00, 0x01, 0xff}}
	state := dialogState{screen: screen{ControlPending: true}, recentItems: []diag.Item{item}}
	revision := revisionForItems(nil, nil, state.recentItems, true)
	regions := wireRegions(state)
	if len(regions) != 1 || regions[0].Source != "pending_call" || regions[0].TotalBytes != 3 {
		t.Fatalf("pending wire was not advertised: %+v", regions)
	}
	page, err := readWireRegionFromState(state, wireRegionReadArgs{
		ExpectedRevision: revision, Source: "pending_call", Offset: 0, Limit: 3,
	})
	if err != nil || page.Hex != "0001ff" || page.HasMore {
		t.Fatalf("pending wire read failed: %+v, %v", page, err)
	}
	state.screen.ControlPending = false
	if _, err := wireRegionChunks(state, "pending_call"); err == nil {
		t.Fatal("completed callback was still exposed")
	}
}

func TestPendingPreludeWireRegionKeepsStandaloneRFCTransferFrames(t *testing.T) {
	state := dialogState{screen: screen{ControlPending: true}, recentItems: []diag.Item{
		{Type: diag.ItemAPPL, ID: 0x08, SID: 0x06, Value: []byte("abc")},
		{Type: diag.ItemAPPL, ID: 0x08, SID: 0x06, Value: []byte("defg")},
		{Type: diag.ItemAPPL, ID: 0x08, SID: 0x00, Value: []byte{0, 1}},
	}}
	revision := revisionForItems(nil, nil, state.recentItems, true)
	regions := wireRegions(state)
	if len(regions) != 2 || regions[0].Source != "pending_call" ||
		regions[1].Source != "control_prelude" || regions[1].TotalBytes != 7 {
		t.Fatalf("standalone RFC_TR.06 frames were not inventoried: %+v", regions)
	}
	page, err := readWireRegionFromState(state, wireRegionReadArgs{
		ExpectedRevision: revision, Source: "control_prelude", Offset: 2, Limit: 4,
	})
	if err != nil || page.Hex != "63646566" || page.TotalBytes != 7 || !page.HasMore {
		t.Fatalf("standalone RFC_TR.06 page is wrong: %+v, %v", page, err)
	}
	state.recentItems[0].Value[0] = 'X'
	if _, err := readWireRegionFromState(state, wireRegionReadArgs{
		ExpectedRevision: revision, Source: "control_prelude", Offset: 0, Limit: 1,
	}); err == nil || !strings.Contains(err.Error(), "revision") {
		t.Fatalf("changed prelude accepted a stale revision: %v", err)
	}
	state.screen.ControlPending = false
	if _, err := wireRegionChunks(state, "control_prelude"); err == nil {
		t.Fatal("completed prelude was still exposed")
	}
}

func TestGUIStatusWireRegionUsesActiveDialogAndRevision(t *testing.T) {
	state := dialogState{screenItems: []diag.Item{
		{Type: diag.ItemSES, Value: make([]byte, 16)},
		{Type: diag.ItemAPPL4, ID: 0x0b, SID: 0x04, Value: []byte("background")},
		{Type: diag.ItemSES, Value: make([]byte, 16)},
		{Type: diag.ItemAPPL4, ID: 0x0b, SID: 0x01},
		{Type: diag.ItemAPPL4, ID: 0x0b, SID: 0x04, Value: []byte("active")},
	}}
	revision := revisionForItems(state.screenItems, nil, nil, false)
	regions := wireRegions(state)
	if len(regions) != 1 || regions[0].Source != "mnuentry_04" ||
		regions[0].TotalBytes != len("active") {
		t.Fatalf("active GUI status not inventoried: %+v", regions)
	}
	page, err := readWireRegionFromState(state, wireRegionReadArgs{
		ExpectedRevision: revision, Source: "mnuentry_04", Offset: 0, Limit: 16,
	})
	if err != nil || page.Hex != "616374697665" || page.TotalBytes != len("active") {
		t.Fatalf("wrong active GUI-status wire page: %+v, %v", page, err)
	}
	if _, err := readWireRegionFromState(state, wireRegionReadArgs{
		ExpectedRevision: "stale", Source: "mnuentry_04", Offset: 0, Limit: 1,
	}); err == nil {
		t.Fatal("stale GUI-status revision was accepted")
	}
}
