package main

import (
	"bytes"
	"errors"

	"github.com/oisee/open-diag-go/pkg/diag"
)

// A Control Framework transfer can split a length-prefixed string between
// RFC_TR.04 and RFC_TR.06 items. Preserve the bounded transfer as one stream.
func joinRFCTRChunks(chunks [][]byte) ([]byte, error) {
	total := 0
	for _, chunk := range chunks {
		if len(chunk) > maxFrame-total {
			return nil, errors.New("Control Framework transfer exceeds 16 MiB")
		}
		total += len(chunk)
	}
	if total == 0 {
		return nil, nil
	}
	return bytes.Join(chunks, nil), nil
}

// This remains a best-effort text scanner, not a widget or row decoder.
func scanRFCTRChunks(chunks [][]byte) ([]string, error) {
	joined, err := joinRFCTRChunks(chunks)
	if err != nil || len(joined) == 0 {
		return nil, err
	}
	return diag.SplitRFCTR(joined).Strings, nil
}
