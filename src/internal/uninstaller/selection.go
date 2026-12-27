package uninstaller

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

var errChangedTarget = errors.New("清理目标已改变，请重新扫描并核对所选项目")

type targetSnapshot struct {
	file     os.FileInfo
	metadata string
	size     int64
}

func (a targetSnapshot) matches(b targetSnapshot) bool {
	if a.metadata != b.metadata {
		return false
	}
	if a.file == nil || b.file == nil {
		return a.file == nil && b.file == nil && a.metadata != ""
	}
	return os.SameFile(a.file, b.file) && a.file.Mode() == b.file.Mode() &&
		a.file.Size() == b.file.Size() && a.file.ModTime().Equal(b.file.ModTime())
}

func fileTargetSnapshot(path string, info os.FileInfo) (targetSnapshot, bool) {
	// On Windows this loads the file ID while the preview still refers to it.
	if !os.SameFile(info, info) {
		return targetSnapshot{}, false
	}
	snapshot := targetSnapshot{file: info}
	if !info.IsDir() {
		identity, err := cleanupEntryIdentity(path, info)
		snapshot.metadata = identity
		snapshot.size = info.Size()
		return snapshot, err == nil
	}
	digest := sha256.New()
	err := filepath.WalkDir(path, func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		st, err := entry.Info()
		if err != nil {
			return err
		}
		identity, err := cleanupEntryIdentity(name, st)
		if err != nil {
			return err
		}
		fmt.Fprintf(digest, "%q %s %d %d %d\n", name, identity, st.Mode(), st.Size(), st.ModTime().UnixNano())
		if st.Mode().IsRegular() {
			snapshot.size += st.Size()
		}
		return nil
	})
	if err != nil {
		return targetSnapshot{}, false
	}
	snapshot.metadata = string(digest.Sum(nil))
	return snapshot, true
}

// ValidatePreview requires item IDs and targets issued together by the latest preview.
func ValidatePreview(selected, preview []LeftoverItem) error {
	if len(selected) == 0 {
		return errors.New("请选择需要清理的项目")
	}
	byID := make(map[string]LeftoverItem, len(preview))
	for _, item := range preview {
		byID[item.ID] = item
	}
	for _, item := range selected {
		p, ok := byID[item.ID]
		if !ok || item.ID == "" || item.Kind != p.Kind || item.Path != p.Path || item.ValueName != p.ValueName {
			return errChangedTarget
		}
		delete(byID, item.ID)
	}
	return nil
}

// ResolvePreview rejects objects replaced after preview, even at the same path.
func ResolvePreview(selected, preview, current []LeftoverItem) ([]LeftoverItem, error) {
	if err := ValidatePreview(selected, preview); err != nil {
		return nil, err
	}
	before, err := ResolveSelection(selected, preview)
	if err != nil {
		return nil, err
	}
	after, err := ResolveSelection(selected, current)
	if err != nil {
		return nil, err
	}
	for i, item := range after {
		if !item.snapshot.matches(before[i].snapshot) {
			return nil, errChangedTarget
		}
	}
	return after, nil
}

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
			return nil, errChangedTarget
		}
		resolved = append(resolved, currentItem)
		delete(allowed, k)
	}
	return resolved, nil
}
