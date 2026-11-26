package main

import "github.com/oisee/open-diag-go/pkg/diag"

// encodeDIAGLZH wraps encoded DIAG items in a generated SAP-LZH stream.
// The inner compressor is locally round-tripped before this frame is sent;
// live SAP acceptance must be checked separately for each use.
func encodeDIAGLZH(header diag.Header, items []diag.Item) ([]byte, error) {
	body := diag.EncodeItems(items)
	compressed, err := compressControlLZH(body)
	if err != nil {
		return nil, err
	}
	header.Compress = 2
	out := append([]byte(nil), header.Bytes()...)
	return append(out, compressed...), nil
}
