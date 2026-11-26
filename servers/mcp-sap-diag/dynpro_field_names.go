package main

import (
	"strings"

	"github.com/oisee/open-diag-go/pkg/diag"
)

// dynproFieldNames keeps atom indexes instead of collapsing repeated ABAP
// names into a map entry. Step loops and table controls can repeat one name
// in several visible rows; the row-specific PAI shape is not yet validated.
func dynproFieldNames(atoms []diag.Atom) map[int]string {
	names := map[int]string{}
	lastField := -1
	for i, atom := range atoms {
		switch atom.EType {
		case diag.AtomInputField, diag.AtomOutputField, diag.AtomCheckbox,
			diag.AtomRadioButton, 0x7e:
			lastField = i
		case diag.AtomFieldName:
			if lastField >= 0 {
				if name := strings.ToUpper(atom.Value()); name != "" {
					names[lastField] = name
				}
				lastField = -1
			}
		case diag.AtomXMLProperty:
			// Property metadata can appear between an atom and its field name.
		default:
			lastField = -1
		}
	}
	return names
}

func dynproFieldNameCounts(items []diag.Item) map[string]int {
	counts := map[string]int{}
	for _, item := range items {
		if (item.Type != diag.ItemAPPL4 && item.Type != diag.ItemAPPL) ||
			item.ID != 0x09 || item.SID != 0x02 {
			continue
		}
		atoms, _ := diag.ParseDyntAtoms(item.Value)
		for _, name := range dynproFieldNames(atoms) {
			counts[name]++
		}
	}
	return counts
}
