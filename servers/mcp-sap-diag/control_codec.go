package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"

	"github.com/klauspost/compress/flate"
	"github.com/oisee/vibing-steampunk/pkg/sapcompress"
)

// An independent SAP-LZH reference decoder rejected a DEFLATE reference at
// distance 23259 and reported 16122 as its largest supported distance. The
// standard Go encoder searches a 32 KiB window; a restricted window is needed
// for compatibility with that decoder. The current encoder was also accepted
// in a live A4H RFC_TR.01 VARS table containing 55268 plain bytes. Other SAP
// releases need validation.
const controlLZHWindow = 16122

// compressControlLZH produces the SAP-LZH stream used inside RFC_TR tables.
// It wraps restricted-window DEFLATE with the observed eight-byte SAP header,
// three noise bits, and one courtesy byte. It does not add the five zero bytes
// counted by RFC_TR table metadata; buildControlReplyTable adds those.
func compressControlLZH(plain []byte) ([]byte, error) {
	if len(plain) == 0 || len(plain) > maxFrame {
		return nil, errors.New("Control Framework plain table must be between 1 byte and 16 MiB")
	}
	var deflated bytes.Buffer
	w, err := flate.NewWriterWindow(&deflated, controlLZHWindow)
	if err != nil {
		return nil, fmt.Errorf("create SAP-LZH table compressor: %w", err)
	}
	if _, err := w.Write(plain); err != nil {
		return nil, fmt.Errorf("compress SAP-LZH table: %w", err)
	}
	if err := w.Close(); err != nil {
		return nil, fmt.Errorf("finish SAP-LZH table: %w", err)
	}
	if deflated.Len()+10 > maxFrame {
		return nil, errors.New("compressed Control Framework table exceeds 16 MiB")
	}

	stream := make([]byte, 8, 8+deflated.Len()+2)
	binary.LittleEndian.PutUint32(stream[:4], uint32(len(plain)))
	copy(stream[4:], []byte{0x12, 0x1f, 0x9d, 0x02})

	// The first two low bits are the count of additional noise bits. Three
	// one-bits then precede the first DEFLATE block. The value 0b11111 is
	// the observed 5-bit prefix, carried into the shifted bit stream.
	carry := byte(0x1f)
	for _, b := range deflated.Bytes() {
		stream = append(stream, b<<5|carry)
		carry = b >> 3
	}
	stream = append(stream, carry, 0)

	// This confirms framing and the expected output length. The local reader
	// accepts more DEFLATE variants than SAP, so live validation still matters.
	check, err := sapcompress.Decompress(stream)
	if err != nil || !bytes.Equal(check, plain) {
		return nil, errors.New("SAP-LZH table compressor failed its local round trip")
	}
	return stream, nil
}
