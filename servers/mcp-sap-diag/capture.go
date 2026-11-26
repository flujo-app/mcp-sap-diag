package main

import (
	"bufio"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"

	"github.com/oisee/open-diag-go/pkg/diag"
)

type captureRecord struct {
	Direction string `json:"direction"`
	Dir       string `json:"dir"`
	Hex       string `json:"hex"`
}

type itemShape struct {
	Key    string `json:"key"`
	Length int    `json:"length"`
}

type frameShape struct {
	Index       int         `json:"index"`
	Direction   string      `json:"direction"`
	Bytes       int         `json:"bytes"`
	Control     string      `json:"control,omitempty"`
	DPBytes     int         `json:"dp_bytes,omitempty"`
	Mode        byte        `json:"mode,omitempty"`
	ComFlag     byte        `json:"com_flag,omitempty"`
	ModeStat    byte        `json:"mode_stat,omitempty"`
	MsgInfo     byte        `json:"msg_info,omitempty"`
	Compression byte        `json:"compression,omitempty"`
	Items       []itemShape `json:"items,omitempty"`
	ParseError  string      `json:"parse_error,omitempty"`
}

// summarizeCapture prints only protocol structure. The input file remains
// sensitive: a real logon frame includes a cleartext password and tokens.
func summarizeCapture(path string) error {
	var f *os.File
	if path == "-" {
		f = os.Stdin
	} else {
		var err error
		f, err = os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
	}
	scan := bufio.NewScanner(f)
	scan.Buffer(make([]byte, 64<<10), 2*maxFrame+4096)
	out := json.NewEncoder(os.Stdout)
	firstClient := true
	index := 0
	for scan.Scan() {
		var record captureRecord
		if err := json.Unmarshal(scan.Bytes(), &record); err != nil {
			return fmt.Errorf("capture line %d: %w", index+1, err)
		}
		if record.Hex == "" {
			continue // metadata-only event, no payload
		}
		if record.Direction == "" {
			switch record.Dir {
			case "C->S":
				record.Direction = "gui_to_sap"
			case "S->C":
				record.Direction = "sap_to_gui"
			default:
				return fmt.Errorf("capture line %d has unknown direction %q", index+1, record.Dir)
			}
		}
		if len(record.Hex) > 2*maxFrame {
			return fmt.Errorf("capture line %d exceeds NI payload limit", index+1)
		}
		payload, err := hex.DecodeString(record.Hex)
		if err != nil {
			return fmt.Errorf("capture line %d has invalid hex: %w", index+1, err)
		}
		index++
		shape := frameShape{Index: index, Direction: record.Direction, Bytes: len(payload)}
		if control, ok := diag.NIControl(payload); ok {
			shape.Control = control
		} else {
			clientHello := firstClient && record.Direction == "gui_to_sap"
			msg, err := diag.ParseMessage(payload, clientHello)
			if err != nil {
				shape.ParseError = err.Error()
			} else {
				shape.DPBytes = len(msg.DP)
				shape.Mode = msg.Header.Mode
				shape.ComFlag = msg.Header.ComFlag
				shape.ModeStat = msg.Header.ModeStat
				shape.MsgInfo = msg.Header.MsgInfo
				shape.Compression = msg.Header.Compress
				for _, it := range diag.ParseItems(msg.Body) {
					shape.Items = append(shape.Items, itemShape{Key: it.Key(), Length: len(it.Value)})
				}
			}
			if record.Direction == "gui_to_sap" {
				firstClient = false
			}
		}
		if err := out.Encode(shape); err != nil {
			return err
		}
	}
	return scan.Err()
}
