package watcher

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

var manualMu sync.Mutex

func ReadManualRecords(dataDir string) ([]ManualEnrollRecord, error) {
	raw, err := os.ReadFile(filepath.Join(dataDir, "manual-apps.json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var records []ManualEnrollRecord
	if err := json.Unmarshal(raw, &records); err != nil {
		return nil, fmt.Errorf("手工收录记录无法读取，已保留原文件: %w", err)
	}
	return records, nil
}

func LoadManualRecords(dataDir string) []ManualEnrollRecord {
	records, _ := ReadManualRecords(dataDir)
	return records
}

func SaveManualRecord(dataDir string, rec ManualEnrollRecord) error {
	manualMu.Lock()
	defer manualMu.Unlock()
	list, err := ReadManualRecords(dataDir)
	if err != nil {
		return err
	}
	path := filepath.Clean(rec.Meta.RawExePath)
	if !filepath.IsAbs(path) {
		return errors.New("手工收录需要完整路径")
	}
	index := -1
	collision := false
	for i, prev := range list {
		old := filepath.Clean(prev.Meta.RawExePath)
		if old == path || (runtime.GOOS == "windows" && strings.EqualFold(old, path)) {
			index = i
			rec.Entry.AppID = prev.Entry.AppID
			break
		}
		if prev.Entry.AppID == rec.Entry.AppID {
			collision = true
		}
	}
	if index < 0 && collision {
		rec.Entry.AppID += "." + rand.Text()
	}
	rec.Meta.AppID = rec.Entry.AppID
	rec.Meta.Manual = true
	if index < 0 {
		list = append(list, rec)
	} else {
		list[index] = rec
	}
	if err := os.MkdirAll(dataDir, 0700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(dataDir, ".manual-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), filepath.Join(dataDir, "manual-apps.json"))
}
