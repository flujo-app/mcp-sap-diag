package main

import "bytes"

// The four DATAASC rows returned by the native GUI 7.40 frontend for the
// observed GetGuiVersion DataProvider call. These are declared virtual
// frontend version fields; no SAP business data is copied from a capture.
var observedGuiVersionRows = []string{"7400", "1", "0", "1524627"}

func buildObservedGuiVersionDataRows() []byte {
	data := bytes.Repeat([]byte{' '}, 4*1024)
	for i, value := range observedGuiVersionRows {
		copy(data[i*1024:], value)
	}
	return data
}
