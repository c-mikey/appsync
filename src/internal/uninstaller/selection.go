package uninstaller

import "errors"

func ValidateSelection(selected, current []LeftoverItem) error {
	_, err := ResolveSelection(selected, current)
	return err
}

// ResolveSelection returns the current scan's records for the selected targets.
func ResolveSelection(selected, current []LeftoverItem) ([]LeftoverItem, error) {
	type target struct {
		kind        LeftoverKind
		path, value string
	}
	allowed := make(map[target]LeftoverItem, len(current))
	for _, item := range current {
		allowed[target{item.Kind, item.Path, item.ValueName}] = item
	}
	resolved := make([]LeftoverItem, 0, len(selected))
	for _, item := range selected {
		k := target{item.Kind, item.Path, item.ValueName}
		currentItem, ok := allowed[k]
		if !ok || k.path == "" || (k.kind == LeftoverRegValue && k.value == "") {
			return nil, errors.New("清理目标已改变，请重新扫描并核对所选项目")
		}
		resolved = append(resolved, currentItem)
		delete(allowed, k)
	}
	return resolved, nil
}
