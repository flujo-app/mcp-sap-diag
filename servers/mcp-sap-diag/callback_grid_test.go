package main

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func callbackGridTestCatalog(width int, names []string) []byte {
	out := bytes.Repeat([]byte{' '}, width*len(names))
	for index, name := range names {
		copy(out[index*width:], name)
	}
	return out
}

func callbackGridTestRow(slotBytes, rowNumber int, values []string) []byte {
	out := make([]byte, slotBytes*(len(values)+1))
	copy(out, callbackGridRowMarker)
	binary.LittleEndian.PutUint32(out[4:8], uint32(rowNumber))
	for column, value := range values {
		slot := out[(column+1)*slotBytes : (column+2)*slotBytes]
		binary.LittleEndian.PutUint32(slot[:4], uint32(column+1))
		binary.LittleEndian.PutUint32(slot[4:8], uint32(rowNumber))
		binary.LittleEndian.PutUint32(slot[8:12], uint32(column+2))
		copy(slot[12:slotBytes-52], bytes.Repeat([]byte{' '}, slotBytes-64))
		copy(slot[12:], value)
	}
	return out
}

func TestCallbackGridAdaptsToNativeAndHeadlessCellWidths(t *testing.T) {
	names := []string{"NAME", "USER_VALUE", "DEFAULT_VALUE", "DEFAULT_USUBS_VALUE", "DESCR"}
	for _, profile := range []struct{ catalog, slot int }{{576, 192}, {904, 448}} {
		catalog, ok := detectCallbackGridCatalog(callbackGridTestCatalog(profile.catalog, names), 1)
		if !ok || catalog.recordBytes != profile.catalog || len(catalog.columns) != 5 ||
			catalog.columns[4].Name != "DESCR" {
			t.Fatalf("%d-byte catalog was not recognized: %+v", profile.catalog, catalog)
		}
		first := callbackGridTestRow(profile.slot, 1,
			[]string{"Autostart", "", "0", "0", "Automatic instance start"})
		second := callbackGridTestRow(profile.slot, 2,
			[]string{"CPU_CORES", "", "8", "8", "Processor cores"})
		partial := callbackGridTestRow(profile.slot, 3,
			[]string{"DIR_ATRA", "/usr/sap/A4H/D00/data"})
		plain := append(append(first, second...), partial...)
		data, ok := detectCallbackGridData(plain, catalog, 2)
		if !ok || data.slotBytes != profile.slot || data.complete != 2 || data.partial != 2 ||
			len(data.rows) != 3 || data.rows[0].Cells[0].Text != "Autostart" ||
			data.rows[0].Cells[4].Text != "Automatic instance start" ||
			data.rows[1].Cells[2].Text != "8" || data.rows[0].Cells[0].ColourField != 2 ||
			data.rows[2].Complete || !data.rows[2].Cells[4].Missing {
			t.Fatalf("%d-byte cell layout was not decoded safely: %+v", profile.slot, data)
		}
		first[profile.slot+12] = 0xff
		unknown, ok := detectCallbackGridData(append(append(first, second...), partial...), catalog, 2)
		if !ok || unknown.rows[0].Cells[0].TextSupported || unknown.rows[0].Cells[0].RawPrefixHex == "" {
			t.Fatalf("unknown text bytes were silently interpreted: %+v", unknown)
		}
	}
}
