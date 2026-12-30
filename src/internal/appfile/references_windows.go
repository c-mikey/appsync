package appfile

import (
	"errors"
	"fmt"
	"strings"

	"golang.org/x/sys/windows/registry"
)

const (
	RunKeyPath   = `Software\Microsoft\Windows\CurrentVersion\Run`
	RunValueName = "AppSync"
	MenuKeyPath  = `Software\Classes\exefile\shell\AppSyncEnroll`
)

type referenceKey interface {
	GetStringValue(name string) (string, uint32, error)
	SetStringValue(name, value string) error
	Close() error
}

type openReferenceKey func(path string, access uint32) (referenceKey, error)

func moveReferences(oldPath, newPath string) error {
	return moveReferencesWith(func(path string, access uint32) (referenceKey, error) {
		return registry.OpenKey(registry.CURRENT_USER, path, access)
	}, oldPath, newPath)
}

func moveReferencesWith(open openReferenceKey, oldPath, newPath string) (resultErr error) {
	for _, ref := range [...]struct{ key, name, prefix, suffix string }{
		{RunKeyPath, RunValueName, `"`, `" --minimized`},
		{MenuKeyPath + `\command`, "", `"`, `" --enroll "%1"`},
		{MenuKeyPath, "Icon", "", ""},
	} {
		current, err := readReference(open, ref.key, ref.name)
		if err != nil {
			return fmt.Errorf("read %s value %q: %w", ref.key, ref.name, err)
		}
		path, hasPrefix := strings.CutPrefix(current, ref.prefix)
		path, hasSuffix := strings.CutSuffix(path, ref.suffix)
		if !hasPrefix || !hasSuffix || path == "" || !strings.EqualFold(path, oldPath) {
			continue
		}
		key, err := open(ref.key, registry.QUERY_VALUE|registry.SET_VALUE)
		if errors.Is(err, registry.ErrNotExist) {
			continue
		}
		if err != nil {
			return fmt.Errorf("open %s value %q for migration: %w", ref.key, ref.name, err)
		}
		defer key.Close()
		next := ref.prefix + newPath + ref.suffix
		changed, err := replaceReference(key, ref.name, current, next)
		if err != nil {
			return fmt.Errorf("migrate %s value %q: %w", ref.key, ref.name, err)
		}
		if changed {
			defer func() {
				if resultErr != nil {
					if _, rollbackErr := replaceReference(key, ref.name, next, current); rollbackErr != nil {
						resultErr = errors.Join(resultErr, fmt.Errorf("restore %s value %q: %w", ref.key, ref.name, rollbackErr))
					}
				}
			}()
		}
	}
	return nil
}

func readReference(open openReferenceKey, path, name string) (string, error) {
	key, err := open(path, registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer key.Close()
	return readReferenceValue(key, name)
}

func readReferenceValue(key referenceKey, name string) (string, error) {
	value, kind, err := key.GetStringValue(name)
	if errors.Is(err, registry.ErrNotExist) || errors.Is(err, registry.ErrUnexpectedType) {
		return "", nil
	}
	if err == nil && kind != registry.SZ {
		return "", nil
	}
	return value, err
}

func replaceReference(key referenceKey, name, expected, next string) (bool, error) {
	current, err := readReferenceValue(key, name)
	if err != nil || current != expected {
		return false, err
	}
	if err := key.SetStringValue(name, next); err != nil {
		return false, err
	}
	return true, nil
}
