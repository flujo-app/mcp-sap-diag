package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"

	"github.com/oisee/open-diag-go/pkg/diag"
)

type uiAtomWireArgs struct {
	ID               string `json:"id" jsonschema:"Dynpro control ID returned by diag_list_controls"`
	ExpectedRevision string `json:"expected_revision" jsonschema:"Revision returned by diag_list_controls"`
	Offset           int    `json:"offset" jsonschema:"Zero-based byte offset within the atom"`
	Limit            int    `json:"limit" jsonschema:"Bytes to read, 1 through 4096"`
	AllowUnparsed    bool   `json:"allow_unparsed,omitempty" jsonschema:"Explicitly allow raw bytes from a malformed atom tail; it may contain invisible values"`
}

type uiAtomWirePage struct {
	ID            string `json:"id"`
	Offset        int    `json:"offset"`
	TotalBytes    int    `json:"total_bytes"`
	Hex           string `json:"hex"`
	SHA256        string `json:"sha256"`
	HasMore       bool   `json:"has_more"`
	ParserStatus  string `json:"parser_status"`
	Limitation    string `json:"limitation,omitempty"`
	WithheldBytes int    `json:"withheld_bytes,omitempty"`
}

// readControlWire exposes one observed server-to-frontend dynpro atom, not a
// reconstructed encoding. The inventory's invisible-field check is applied
// before the bytes are selected, and both lookup and read hold the session lock.
func (s *liveSession) readControlWire(args uiAtomWireArgs) (uiAtomWirePage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.conn == nil {
		return uiAtomWirePage{}, errors.New("no DIAG session is open")
	}
	if args.Offset < 0 || args.Limit < 1 || args.Limit > 4096 {
		return uiAtomWirePage{}, errors.New("offset must be nonnegative and limit must be 1 through 4096")
	}
	snapshot, err := s.controlsFromCurrentLocked()
	if err != nil {
		return uiAtomWirePage{}, err
	}
	control, err := lookupUIControl(snapshot, uiControlIDArgs{
		ID: args.ID, ExpectedRevision: args.ExpectedRevision}, "read_wire")
	if err != nil {
		return uiAtomWirePage{}, err
	}
	if control.Source != "dynpro" || control.Redacted {
		return uiAtomWirePage{}, errors.New("raw atom read requires a visible dynpro control")
	}
	group := 0
	for _, item := range s.state.screenItems {
		if item.Type != diag.ItemAPPL4 || item.ID != 0x09 || item.SID != 0x02 {
			continue
		}
		if group != control.wireGroup {
			group++
			continue
		}
		atoms, parseErr := diag.ParseDyntAtoms(item.Value)
		if control.Kind == "unparsed_atom_tail" && control.wireIndex == -1 {
			if parseErr == nil {
				return uiAtomWirePage{}, errors.New("unparsed atom tail is no longer present")
			}
			start := 0
			for _, atom := range atoms {
				start += atom.Size
			}
			tail := item.Value[start:]
			sum := sha256.Sum256(tail)
			page := uiAtomWirePage{ID: control.ID, Offset: args.Offset,
				TotalBytes: len(tail), SHA256: hex.EncodeToString(sum[:]),
				ParserStatus: control.ParserStatus, Limitation: control.Limitation}
			if !args.AllowUnparsed {
				page.WithheldBytes = len(tail)
				return page, nil
			}
			if args.Offset > len(tail) {
				return uiAtomWirePage{}, fmt.Errorf("offset %d exceeds %d unparsed bytes", args.Offset, len(tail))
			}
			end := min(args.Offset+args.Limit, len(tail))
			page.Hex = hex.EncodeToString(tail[args.Offset:end])
			page.HasMore = end < len(tail)
			return page, nil
		}
		if parseErr != nil {
			// A valid atom before a malformed tail remains individually readable.
			if control.wireIndex < 0 || control.wireIndex >= len(atoms) {
				return uiAtomWirePage{}, fmt.Errorf("decoding dynpro group %d: %w", group, parseErr)
			}
		}
		if control.wireIndex < 0 || control.wireIndex >= len(atoms) {
			return uiAtomWirePage{}, errors.New("control atom is no longer present")
		}
		atom := atoms[control.wireIndex]
		if atom.Offset < 0 || atom.Size < diag.AtomHeaderLen ||
			atom.Offset+atom.Size > len(item.Value) {
			return uiAtomWirePage{}, errors.New("control atom has an invalid wire span")
		}
		wire := item.Value[atom.Offset : atom.Offset+atom.Size]
		if args.Offset > len(wire) {
			return uiAtomWirePage{}, fmt.Errorf("offset %d exceeds %d atom bytes", args.Offset, len(wire))
		}
		end := min(args.Offset+args.Limit, len(wire))
		sum := sha256.Sum256(wire)
		return uiAtomWirePage{ID: control.ID, Offset: args.Offset,
			TotalBytes: len(wire), Hex: hex.EncodeToString(wire[args.Offset:end]),
			SHA256: hex.EncodeToString(sum[:]), HasMore: end < len(wire),
			ParserStatus: control.ParserStatus, Limitation: control.Limitation}, nil
	}
	return uiAtomWirePage{}, errors.New("control atom group is no longer present")
}
