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

func TestResolveSelectionUsesCurrentScanDetails(t *testing.T) {
	selected := LeftoverItem{Path: "example", Kind: LeftoverFile, SizeBytes: 999}
	current := LeftoverItem{Path: "example", Kind: LeftoverFile, SizeBytes: 5}
	items, err := ResolveSelection([]LeftoverItem{selected}, []LeftoverItem{current})
	if err != nil || len(items) != 1 || items[0].SizeBytes != current.SizeBytes {
		t.Fatalf("selection reused stale metadata: %+v, %v", items, err)
	}
}
