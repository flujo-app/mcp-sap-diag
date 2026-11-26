package main

import (
	"context"
	"errors"
	"strings"

	"github.com/oisee/open-diag-go/pkg/diag"
)

// This is the GUI 7.40 frontend geometry returned by the native A4H GUI for
// the observed GetGuiVersion callback. It declares a virtual frontend profile;
// no server data or captured reply frame is replayed.
const observedGuiVersionXML = `<?xml version="1.0" encoding="sap*"?><DATAMANAGER> <COPY id="copy">  <GUI id="gui">   <METRICS id="metrics" X1 ="7" X0 ="377" X3 ="1809" X2 ="7" Y2 ="22" Y3 ="1080" Y0 ="377" Y1 ="15"/>   <DIMENSIONS id="dimensions" X0 ="254" Y0 ="45"/>  </GUI> </COPY></DATAMANAGER>`

var observedGuiMetricsOnlyXML = strings.Replace(observedGuiVersionXML,
	`   <DIMENSIONS id="dimensions" X0 ="254" Y0 ="45"/>`, "", 1)

var observedGuiVersionVerbs = []string{
	"CreateObject", "CreateObject", "CreateObject", "SetDataFromUrl",
	"GetDataAsFormat", "AssignProperty2", "FreeObject", "FreeObject", "GetGuiVersion",
}

func matchesObservedGuiVersionRequest(request controlRequest) bool {
	if len(request.verbs) != len(observedGuiVersionVerbs) ||
		len(request.resultDescriptor) != 22*controlDescriptorRecordBytes ||
		len(request.valuePool) != 23*controlValueRecordBytes {
		return false
	}
	for i, want := range observedGuiVersionVerbs {
		if request.verbs[i].Name != want {
			return false
		}
	}
	infoClass, err := callbackParameterFromRequest(request, 1, 0)
	return err == nil && strings.TrimSpace(infoClass.ValueText) == "000000000 SAPGUI.InfoCtrl.1"
}

// answerObservedGuiVersionResearch tests one native-derived A4H callback
// response using the logical result pool builder shared by other callbacks.
// It is not a general debugger or frontend version service.
func (s *liveSession) answerObservedGuiVersionResearch(ctx context.Context) (screen, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.answerObservedGuiVersionLocked(ctx)
}

func (s *liveSession) answerObservedGuiVersionLocked(ctx context.Context) (screen, error) {
	if s.conn == nil || !s.state.screen.ControlPending {
		return screen{}, errors.New("no Control Framework request is pending")
	}
	item, ok := s.state.latest(diag.ItemAPPL, 0x08, 0x00)
	if !ok {
		return screen{}, errors.New("pending frame has no RFC_TR.00 request")
	}
	request, err := decodeControlRequest(item.Value)
	if err != nil {
		return screen{}, err
	}
	if !matchesObservedGuiVersionRequest(request) {
		return screen{}, errors.New("GUI version callback differs from the observed A4H operations, tables, or SAPGUI.InfoCtrl.1 class")
	}
	// The native reply to this exact callback uses O1..O4 even after earlier
	// GUI callbacks. Its OLE handle namespace is scoped to this call.
	paramsPlain, valuesPlain, nextHandles, slots, err := buildCallbackLogicalResults(request, newControlHandleState())
	if err != nil {
		return screen{}, err
	}
	if slots != 5 {
		return screen{}, errors.New("GUI version callback has an unexpected result slot count")
	}
	return s.sendModeOneCallbackReplyLocked(ctx, request, []byte(observedGuiVersionXML),
		paramsPlain, valuesPlain, nextHandles)
}
