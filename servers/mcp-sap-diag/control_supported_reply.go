package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"

	"github.com/oisee/open-diag-go/pkg/diag"
)

func isObservedEditorNoTableRequest(request controlRequest, value []byte) bool {
	return (len(value) == 22731 || len(value) == 22732) &&
		len(locateControlTableHeaders(value)) == 0 &&
		bytes.Contains(value, []byte("VERBS")) && bytes.Contains(value, []byte("VARS")) &&
		len(request.verbs) == 0 && len(request.resultDescriptor) == 0 &&
		len(request.valuePool) == 0
}

// Offer only exact, capture-free A4H frontend reply profiles as inventory
// actions. Research environment overrides remain on their explicit tools, so
// this action always means the advertised profile.
func (s *liveSession) observedFrontendReplyProfileLocked(request controlRequest, value []byte) string {
	if (s.controlReplayCount == 4 || s.lastReplyProfile == "a4h_editor_setup") &&
		isObservedEditorNoTableRequest(request, value) {
		return "a4h_editor_no_table"
	}
	// Compact object calls can recur after other frontend callbacks (for
	// example, Back from a list reached through the Classic Debugger). Match
	// their decoded request and initiating action, not the session call count.
	if s.controlHandles != nil {
		if s.lastReplyProfile == "a4h_editor_no_table" && isSixthA4HReportDocumentCall(request) {
			if _, _, err := buildSixthA4HResults(request, s.controlHandles.clone()); err == nil {
				return "a4h_editor_document"
			}
		}
		if len(request.verbs) == 65 {
			if _, _, _, err := buildFourthA4HResults(request, s.controlHandles.clone()); err == nil {
				return "a4h_editor_setup"
			}
		}
		switch {
		case s.pendingOrigin.Kind == "pai" && s.pendingOrigin.OKCode == "=SHOP" &&
			len(request.verbs) == 2:
			if os.Getenv("SAP_DIAG_THIRD_SVARS_MODE") == "" {
				if _, _, err := buildThirdA4HResults(request, s.controlHandles.clone()); err == nil {
					return "a4h_editor_features"
				}
			}
		case s.pendingOrigin.Kind == "menu" && s.pendingOrigin.Menu == "Request/Task" &&
			s.pendingOrigin.Item == "Display Selection":
			if _, _, err := buildCreateA4HResults(request, s.controlHandles.clone()); err == nil {
				return "a4h_transport_display_object"
			}
		case s.pendingOrigin.Kind == "pai" && s.pendingOrigin.ClassicListBack:
			if _, _, err := buildCreateA4HResults(request, s.controlHandles.clone()); err == nil {
				return "a4h_classic_list_back_object"
			}
		case s.pendingOrigin.Kind == "radio" && s.pendingOrigin.RadioName == "KO042-REQ_CONS_K":
			if _, _, err := buildCreateA4HResults(request, s.controlHandles.clone()); err == nil {
				return "a4h_transport_create_object"
			}
		}
	}
	switch s.controlReplayCount {
	case 0:
		if os.Getenv("SAP_DIAG_CONTROL_REBUILD_LOGICAL_MODE") != "" ||
			os.Getenv("SAP_DIAG_CONTROL_REBUILD_CODEC_MODE") != "" ||
			os.Getenv("SAP_DIAG_CONTROL_REBUILD_XML_MODE") != "" ||
			os.Getenv("SAP_DIAG_CONTROL_REBUILD_PARAMS_SLACK") != "" ||
			os.Getenv("SAP_DIAG_CONTROL_REBUILD_VALUES_SLACK") != "" {
			return ""
		}
		if _, err := buildFirstA4HExportXML(request); err != nil {
			return ""
		}
		types, err := inferControlResultTypes(request.resultDescriptor, request.verbs)
		if err != nil {
			return ""
		}
		if _, err := buildControlReplyDescriptor(request.resultDescriptor, types); err != nil {
			return ""
		}
		handles := newControlHandleState()
		handleResults, err := handles.executeControlHandles(request)
		if err != nil {
			return ""
		}
		scalars, err := buildFirstA4HScalarResults(request, types)
		if err != nil {
			return ""
		}
		results := make(map[int][]byte)
		for off := 0; off < len(request.valuePool); off += controlValueRecordBytes {
			record := request.valuePool[off : off+controlValueRecordBytes]
			if !strings.HasPrefix(strings.TrimSpace(string(record[:32])), "_RESULT") {
				continue
			}
			index := off / controlValueRecordBytes
			if id, ok := handleResults[index]; ok {
				results[index], err = buildControlHandleResultRecord(record, id)
			} else if scalar, ok := scalars[index]; ok {
				results[index] = scalar
			} else {
				return ""
			}
			if err != nil {
				return ""
			}
		}
		if _, err := buildControlReplyValuePool(request.valuePool, results); err == nil {
			return "a4h_frontend_initial"
		}
	case 1:
		if s.controlHandles == nil || os.Getenv("SAP_DIAG_SECOND_CODEC_MODE") != "" ||
			os.Getenv("SAP_DIAG_SECOND_VALUES_SLACK") != "" {
			return ""
		}
		if _, err := buildSecondA4HInlineParams(value); err != nil {
			return ""
		}
		if _, err := buildSecondA4HValuePool(request); err == nil {
			return "a4h_frontend_property"
		}
	case 2:
		if s.controlHandles == nil {
			return ""
		}
		if os.Getenv("SAP_DIAG_THIRD_SVARS_MODE") == "" {
			if _, _, err := buildThirdA4HResults(request, s.controlHandles.clone()); err == nil {
				return "a4h_editor_features"
			}
		}
		if _, _, err := buildCreateA4HResults(request, s.controlHandles.clone()); err == nil {
			if s.pendingOrigin.Kind == "pai" && s.pendingOrigin.ProgramField {
				return "a4h_frontend_create_object"
			}
			if s.pendingOrigin.Kind == "pai" && s.pendingOrigin.Function == 1 &&
				s.pendingOrigin.OKCode == "" {
				return "a4h_status_help_object"
			}
		}
	case 3:
		if s.controlHandles != nil {
			if _, _, _, err := buildFourthA4HResults(request, s.controlHandles.clone()); err == nil {
				return "a4h_editor_setup"
			}
		}
	case 5:
		if s.controlHandles == nil || !isSixthA4HReportDocumentCall(request) {
			return ""
		}
		if _, _, err := buildSixthA4HResults(request, s.controlHandles.clone()); err != nil {
			return ""
		}
		return "a4h_editor_document"
	}
	return ""
}

func (s *liveSession) observedGridReplyProfileLocked(request controlRequest, value []byte) string {
	if s.controlHandles == nil {
		return ""
	}
	if len(request.verbs) == 50 {
		if _, _, err := buildObservedGridSetupResults(request, s.controlHandles.clone()); err == nil {
			return "a4h_grid_setup"
		}
	}
	if len(request.verbs) == 205 && len(request.resultDescriptor) > 0 {
		grids, err := decodeCallbackGrids(request)
		if err == nil && len(grids) == 1 {
			_, _, _, slots, resultErr := buildCallbackLogicalResults(request, s.controlHandles)
			profile, profileErr := gridDataProfileFromQueue(grids[0])
			if resultErr == nil && slots == 22 && profileErr == nil {
				if _, err := buildObservedGridDataXML(grids[0], profile); err == nil {
					return "a4h_grid_data"
				}
			}
		}
	}
	if s.gridState == nil {
		return ""
	}
	if len(request.verbs) == 0 && len(request.plainStreams) == 1 &&
		len(request.plainStreams[0]) == 320 && len(request.resultDescriptor) == 0 &&
		len(request.valuePool) == 0 && bytes.Contains(value, []byte("DP_GET_CLIENT_TABLE")) {
		if _, err := buildClientTableReply("127.0.0.1", request.plainStreams[0],
			s.gridState.grid, s.gridState.profile); err == nil {
			return "a4h_grid_client_table"
		}
	}
	if len(request.verbs) == 17 && len(request.resultDescriptor) == 1628 &&
		len(request.valuePool) == 14154 && len(s.gridState.grid.rows) > 0 &&
		request.verbs[15].Name == "CurrentCellRowIDNumeric" &&
		request.verbs[16].Name == "CurrentCellRowIDSubNumeric" {
		types, err := inferControlResultTypes(request.resultDescriptor, request.verbs)
		if err == nil {
			currentCell, cellErr := buildCurrentCellRowResults(request, types,
				s.gridState.grid.rows[0].RowNumber)
			if cellErr == nil && len(currentCell) == 2 {
				_, _, _, slots, resultErr := buildCallbackLogicalResults(request, s.controlHandles, currentCell)
				if resultErr == nil && slots == 4 {
					if _, err := buildObservedGridFollowupXML(s.gridState.profile); err == nil {
						return "a4h_grid_followup"
					}
				}
			}
		}
	}
	if len(request.verbs) == 5 {
		var extra map[int][]byte
		wantSlots := -1
		switch {
		case len(request.resultDescriptor) == 836 && len(request.valuePool) == 8088 &&
			request.verbs[0].Name == "SetCurrentCellIDNumeric":
			types, err := inferControlResultTypes(request.resultDescriptor, request.verbs)
			if err == nil {
				extra, err = observedA4HRegistryResults(request, types)
				if err == nil {
					wantSlots = 4
				}
			}
		case len(request.resultDescriptor) == 660 && len(request.valuePool) == 6740:
			valid := true
			for _, verb := range request.verbs {
				valid = valid && verb.Name == "SetProperty"
			}
			if valid {
				wantSlots = 0
			}
		}
		if wantSlots >= 0 {
			_, _, _, slots, err := buildCallbackLogicalResults(request, s.controlHandles, extra)
			if err == nil && slots == wantSlots {
				if _, err := buildObservedGridNoChangeXML(s.gridState.profile); err == nil {
					if wantSlots == 4 {
						return "a4h_grid_registry"
					}
					return "a4h_grid_properties"
				}
			}
		}
	}
	return ""
}

type pendingCallbackReplyArgs struct {
	ExpectedRevision string `json:"expected_revision" jsonschema:"Revision returned by diag_list_controls for the pending callback"`
	Program          string `json:"program,omitempty" jsonschema:"Report name required by the a4h_editor_document profile; verified against source in the current pending request"`
}

// supportedPendingReplyLocked identifies only the A4H reply profiles whose
// generated bytes have advanced a live DIAG session. Unknown callbacks remain
// read-only, with their observed wire available through the inventory.
func (s *liveSession) supportedPendingReplyLocked() string {
	if s.conn == nil || !s.state.screen.ControlPending {
		return ""
	}
	item, ok := s.state.latest(diag.ItemAPPL, 0x08, 0x00)
	if !ok {
		return ""
	}
	request, err := decodeControlRequest(item.Value)
	if err != nil {
		return ""
	}
	if profile := s.observedFrontendReplyProfileLocked(request, item.Value); profile != "" {
		return profile
	}
	if matchesObservedGuiVersionRequest(request) {
		_, _, _, slots, err := buildCallbackLogicalResults(request, newControlHandleState())
		if err == nil && slots == 5 {
			return "a4h_gui_version"
		}
	}
	if s.controlHandles != nil && matchesObservedModeOneFollowupRequest(request) {
		_, _, _, slots, err := buildCallbackLogicalResults(request, s.controlHandles)
		if err == nil && slots == 4 {
			return "a4h_mode_one_followup"
		}
	}
	if profile := s.observedGridReplyProfileLocked(request, item.Value); profile != "" {
		return profile
	}
	if _, err := observedVersionDataProviderFormat(item.Value); err == nil {
		return "a4h_gui_version_table"
	}
	return ""
}

func (s *liveSession) annotatePendingReplyLocked(snapshot *uiSnapshot) {
	if snapshot.PendingCall == nil {
		return
	}
	profile := s.supportedPendingReplyLocked()
	if profile == "" {
		return
	}
	snapshot.PendingCall.Supported = true
	snapshot.PendingCall.ReplyProfile = profile
	snapshot.PendingCall.Actions = []string{"respond"}
	snapshot.PendingCall.Reason = "This exact callback layout has an A4H-accepted reply profile; use diag_respond_pending_callback with the current revision"
	if profile == "a4h_editor_document" {
		snapshot.PendingCall.RequiredArguments = []string{"program"}
		snapshot.PendingCall.Reason += "; pass the report name as program so the current source bytes can be verified before replying"
	}
}

func (s *liveSession) respondPendingCallback(ctx context.Context, args pendingCallbackReplyArgs) (uiSnapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conn == nil {
		return uiSnapshot{}, errors.New("no DIAG session is open")
	}
	if args.ExpectedRevision == "" || args.ExpectedRevision != revisionForItems(
		s.state.screenItems, s.state.bulkItems, s.state.recentItems, s.state.screen.ControlPending) {
		return uiSnapshot{}, errors.New("screen revision changed; call diag_list_controls again")
	}
	profile := s.supportedPendingReplyLocked()
	var err error
	switch profile {
	case "a4h_frontend_initial":
		_, err = s.rebuildFirstControlLocked(ctx)
	case "a4h_frontend_property":
		_, err = s.answerSecondControlLocked(ctx)
	case "a4h_frontend_create_object":
		_, err = s.answerCreateControlLocked(ctx)
	case "a4h_status_help_object":
		_, err = s.answerCreateControlLocked(ctx)
	case "a4h_transport_display_object":
		_, err = s.answerCompactObjectLocked(ctx)
	case "a4h_classic_list_back_object":
		_, err = s.answerCompactObjectLocked(ctx)
	case "a4h_transport_create_object":
		_, err = s.answerCompactObjectLocked(ctx)
	case "a4h_editor_features":
		_, err = s.answerThirdControlLocked(ctx)
	case "a4h_editor_setup":
		_, err = s.answerFourthControlLocked(ctx)
	case "a4h_editor_no_table":
		_, err = s.answerNoTableControlLocked(ctx)
	case "a4h_editor_document":
		_, err = s.answerSixthControlLocked(ctx, args.Program)
	case "a4h_gui_version":
		_, err = s.answerObservedGuiVersionLocked(ctx)
	case "a4h_mode_one_followup":
		_, err = s.answerObservedModeOneFollowupLocked(ctx)
	case "a4h_gui_version_table":
		_, err = s.answerObservedVersionDataProviderLocked(ctx)
	case "a4h_grid_setup":
		_, err = s.answerObservedGridSetupLocked(ctx)
	case "a4h_grid_data":
		_, err = s.answerObservedGridDataLocked(ctx)
	case "a4h_grid_client_table":
		_, err = s.answerObservedClientTableLocked(ctx)
	case "a4h_grid_followup":
		_, err = s.answerObservedGridFollowupLocked(ctx)
	case "a4h_grid_registry", "a4h_grid_properties":
		_, err = s.answerObservedGridTailLocked(ctx)
	default:
		return uiSnapshot{}, errors.New("pending callback has no validated reply profile; inspect its wire data")
	}
	if err != nil {
		return uiSnapshot{}, err
	}
	s.lastReplyProfile = profile
	s.pendingOrigin = pendingActionOrigin{}
	return s.controlsFromCurrentLocked()
}
