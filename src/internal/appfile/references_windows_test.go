package appfile

import (
	"errors"
	"reflect"
	"testing"

	"golang.org/x/sys/windows/registry"
)

const (
	oldReferencePath = `C:\应用 Files\AppSync-v0.5.8-windows-amd64.exe`
	newReferencePath = `C:\应用 Files\AppSync.exe`
	menuCommandKey   = MenuKeyPath + `\command`
)

func TestMoveReferencesRetargetsOwnedValues(t *testing.T) {
	store := &memoryReferences{keys: referenceFixture()}
	if err := moveReferencesWith(store.open, oldReferencePath, newReferencePath); err != nil {
		t.Fatal(err)
	}
	want := map[string]map[string]referenceValue{
		RunKeyPath:     {RunValueName: {`"C:\应用 Files\AppSync.exe" --minimized`, registry.SZ}},
		menuCommandKey: {"": {`"C:\应用 Files\AppSync.exe" --enroll "%1"`, registry.SZ}},
		MenuKeyPath:    {"": {"收录到 AppSync 软件清单", registry.SZ}, "Icon": {newReferencePath, registry.SZ}},
	}
	if !reflect.DeepEqual(store.keys, want) {
		t.Fatalf("migrated registry = %#v, want %#v", store.keys, want)
	}
	if err := moveReferencesWith(store.open, oldReferencePath, newReferencePath); err != nil {
		t.Fatal(err)
	}
	if store.writes != 3 {
		t.Fatalf("migration and retry wrote %d registry values, want 3", store.writes)
	}
}

func TestMoveReferencesSkipsOtherAndDisabledEntries(t *testing.T) {
	for _, tc := range []struct {
		name, path, valueName, value string
		kind                         uint32
	}{
		{"other portable copy", RunKeyPath, RunValueName, `"D:\Other\AppSync-v0.5.8-windows-amd64.exe" --minimized`, registry.SZ},
		{"modified startup argument", RunKeyPath, RunValueName, `"` + oldReferencePath + `" --MINIMIZED`, registry.SZ},
		{"extra enrollment argument", menuCommandKey, "", `"` + oldReferencePath + `" --enroll "%1" --minimized`, registry.SZ},
		{"path in an argument", menuCommandKey, "", `"C:\tools\Wrap.exe" --exe "` + oldReferencePath + `"`, registry.SZ},
		{"modified icon format", MenuKeyPath, "Icon", oldReferencePath + ",0", registry.SZ},
		{"expandable string", MenuKeyPath, "Icon", oldReferencePath, registry.EXPAND_SZ},
		{"nonstring value", MenuKeyPath, "Icon", oldReferencePath, registry.DWORD},
		{"different value name", RunKeyPath, "Other", `"` + oldReferencePath + `" --minimized`, registry.SZ},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := &memoryReferences{keys: map[string]map[string]referenceValue{
				tc.path: {tc.valueName: {tc.value, tc.kind}},
			}}
			if err := moveReferencesWith(store.open, oldReferencePath, newReferencePath); err != nil {
				t.Fatal(err)
			}
			if store.writes != 0 {
				t.Fatalf("migration wrote %d unowned registry values", store.writes)
			}
		})
	}
}

func TestMoveReferencesRestoresWritesOnFailure(t *testing.T) {
	store := &memoryReferences{keys: referenceFixture()}
	writeError := errors.New("icon write failed")
	store.setError = func(path, name, value string) error {
		if path == MenuKeyPath && name == "Icon" {
			return writeError
		}
		return nil
	}
	if err := moveReferencesWith(store.open, oldReferencePath, newReferencePath); !errors.Is(err, writeError) {
		t.Fatalf("migration error = %v, want %v", err, writeError)
	}
	if store.writes != 4 || !reflect.DeepEqual(store.keys, referenceFixture()) {
		t.Fatalf("partial migration did not restore the original values: %#v", store.keys)
	}
}

func TestMoveReferencesPreservesConcurrentChange(t *testing.T) {
	store := &memoryReferences{keys: referenceFixture()}
	other := referenceValue{`"D:\Other\AppSync.exe" --minimized`, registry.SZ}
	store.setError = func(path, name, value string) error {
		if path == MenuKeyPath && name == "Icon" {
			store.keys[RunKeyPath][RunValueName] = other
			return errors.New("icon write failed")
		}
		return nil
	}
	if err := moveReferencesWith(store.open, oldReferencePath, newReferencePath); err == nil {
		t.Fatal("migration unexpectedly succeeded")
	}
	want := referenceFixture()
	want[RunKeyPath][RunValueName] = other
	if !reflect.DeepEqual(store.keys, want) {
		t.Fatalf("rollback changed an independently updated value: %#v", store.keys)
	}
}

func referenceFixture() map[string]map[string]referenceValue {
	return map[string]map[string]referenceValue{
		RunKeyPath:     {RunValueName: {`"c:\应用 files\APPSYNC-v0.5.8-windows-amd64.exe" --minimized`, registry.SZ}},
		menuCommandKey: {"": {`"` + oldReferencePath + `" --enroll "%1"`, registry.SZ}},
		MenuKeyPath:    {"": {"收录到 AppSync 软件清单", registry.SZ}, "Icon": {oldReferencePath, registry.SZ}},
	}
}

type referenceValue struct {
	value string
	kind  uint32
}

type memoryReferences struct {
	keys     map[string]map[string]referenceValue
	writes   int
	setError func(path, name, value string) error
}

func (m *memoryReferences) open(path string, access uint32) (referenceKey, error) {
	if _, ok := m.keys[path]; !ok {
		return nil, registry.ErrNotExist
	}
	return memoryReferenceKey{m, path, access}, nil
}

type memoryReferenceKey struct {
	store  *memoryReferences
	path   string
	access uint32
}

func (k memoryReferenceKey) GetStringValue(name string) (string, uint32, error) {
	entry, ok := k.store.keys[k.path][name]
	if !ok {
		return "", 0, registry.ErrNotExist
	}
	if entry.kind != registry.SZ && entry.kind != registry.EXPAND_SZ {
		return "", entry.kind, registry.ErrUnexpectedType
	}
	return entry.value, entry.kind, nil
}

func (k memoryReferenceKey) SetStringValue(name, value string) error {
	if k.access&registry.SET_VALUE == 0 {
		return errors.New("registry key opened read-only")
	}
	if k.store.setError != nil {
		if err := k.store.setError(k.path, name, value); err != nil {
			return err
		}
	}
	k.store.keys[k.path][name] = referenceValue{value, registry.SZ}
	k.store.writes++
	return nil
}

func (k memoryReferenceKey) Close() error { return nil }
