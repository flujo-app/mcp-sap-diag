package main

import (
	"errors"

	"github.com/oisee/open-diag-go/pkg/diag"
)

// buildGUI740Hello uses open-diag-go for the transport framing and declares
// the GUI 7.40 SUPPORTDATA profile observed in the native A4H debugger trace.
// The meaning of its individual capability values is not yet established.
func buildGUI740Hello(terminal, language string) ([]byte, error) {
	base := diag.BuildHello(terminal, language)
	message, err := diag.ParseMessage(base, true)
	if err != nil {
		return nil, err
	}
	items := diag.ParseItems(message.Body)
	const supportID, supportSID = 0x04, 0x04
	found := false
	for i := range items {
		if items[i].Type != diag.ItemAPPL || items[i].ID != supportID || items[i].SID != supportSID {
			continue
		}
		if len(items[i].Value) != 8 {
			return nil, errors.New("DIAG hello SUPPORTDATA is not the observed eight-byte layout")
		}
		items[i].Value = []byte{0, 22, 0, 7, 0, 16, 0, 7}
		found = true
		break
	}
	if !found {
		return nil, errors.New("DIAG hello has no SUPPORTDATA capability item")
	}
	out := append([]byte(nil), message.DP...)
	out = append(out, message.Header.Bytes()...)
	out = append(out, diag.EncodeItems(items)...)
	return out, nil
}
