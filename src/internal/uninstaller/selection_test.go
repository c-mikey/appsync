package uninstaller

import "testing"

func TestSelectionMustStillBelongToProduct(t *testing.T) {
	item := LeftoverItem{Path: "example", Kind: LeftoverFile}
	if ValidateSelection([]LeftoverItem{item}, []LeftoverItem{item}) != nil {
		t.Fatal("unchanged selection rejected")
	}
	for _, current := range [][]LeftoverItem{nil, {{Path: "example", Kind: LeftoverDir}}, {{Path: "another", Kind: LeftoverFile}}} {
		if ValidateSelection([]LeftoverItem{item}, current) == nil {
			t.Fatal("stale item accepted")
		}
	}
}
