package uninstaller

import "errors"

// ValidateSelection requires a freshly rediscovered target, not just a row id
// from the previous scan. A registry value and its parent key are distinct.
func ValidateSelection(selected, current []LeftoverItem) error {
	type target struct {
		kind        LeftoverKind
		path, value string
	}
	allowed := make(map[target]bool, len(current))
	for _, item := range current {
		allowed[target{item.Kind, item.Path, item.ValueName}] = true
	}
	for _, item := range selected {
		k := target{item.Kind, item.Path, item.ValueName}
		if !allowed[k] || k.path == "" || (k.kind == LeftoverRegValue && k.value == "") {
			return errors.New("清理目标已改变，请重新扫描并核对所选项目")
		}
		delete(allowed, k)
	}
	return nil
}
