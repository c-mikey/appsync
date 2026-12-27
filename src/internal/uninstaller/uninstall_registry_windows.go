//go:build windows

package uninstaller

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"strings"
	"unicode/utf16"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

func openCleanupRegistryKey(path string, access uint32) (registry.Key, error) {
	hive, subkey, _ := strings.Cut(path, `\`)
	root := registry.CURRENT_USER
	if strings.EqualFold(hive, "HKLM") {
		root = registry.LOCAL_MACHINE
	}
	return registry.OpenKey(root, subkey, access)
}

func captureRunValue(key registry.Key, name string) (targetSnapshot, error) {
	size, _, err := key.GetValue(name, nil)
	if err != nil {
		return targetSnapshot{}, err
	}
	if size < 2 || size > 65536 || size%2 != 0 {
		return targetSnapshot{}, errChangedTarget
	}
	data := make([]byte, size+1)
	length, kind, err := key.GetValue(name, data[1:])
	if err != nil {
		return targetSnapshot{}, err
	}
	if size != length || (kind != registry.SZ && kind != registry.EXPAND_SZ) {
		return targetSnapshot{}, errChangedTarget
	}
	data[0] = byte(kind)
	return targetSnapshot{metadata: string(data)}, nil
}

func runValueCommand(snapshot targetSnapshot) string {
	data := []byte(snapshot.metadata[1:])
	units := make([]uint16, len(data)/2)
	for i := range units {
		units[i] = binary.LittleEndian.Uint16(data[i*2:])
	}
	return windows.UTF16ToString(units)
}

func runValueExport(item LeftoverItem) ([]byte, error) {
	metadata := item.snapshot.metadata
	if !isSafeRegistryItem(item) || item.Kind != LeftoverRegValue || len(metadata) < 3 || len(metadata)%2 != 1 {
		return nil, errChangedTarget
	}
	kind := metadata[0]
	if kind != registry.SZ && kind != registry.EXPAND_SZ {
		return nil, errChangedTarget
	}
	_, subkey, _ := strings.Cut(item.Path, `\`)
	name := strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(item.ValueName)
	var content strings.Builder
	fmt.Fprintf(&content, "Windows Registry Editor Version 5.00\r\n\r\n[HKEY_CURRENT_USER\\%s]\r\n\"%s\"=hex(%x):", subkey, name, kind)
	for i, value := range []byte(metadata[1:]) {
		if i > 0 {
			content.WriteByte(',')
			if i%16 == 0 {
				content.WriteString("\\\r\n  ")
			}
		}
		fmt.Fprintf(&content, "%02x", value)
	}
	content.WriteString("\r\n\r\n")
	encoded := []byte{0xff, 0xfe}
	for _, value := range utf16.Encode([]rune(content.String())) {
		encoded = binary.LittleEndian.AppendUint16(encoded, value)
	}
	return encoded, nil
}

func backupWindowsRegistryItem(ctx context.Context, item LeftoverItem, path string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if item.Kind == LeftoverRegValue {
		expected, err := runValueExport(item)
		if err != nil {
			return err
		}
		if err := os.WriteFile(path, expected, 0600); err != nil {
			return err
		}
		written, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if !bytes.Equal(expected, written) {
			return errors.New("注册表值备份写入不完整")
		}
		return verifyRegExport(path, item.Path)
	}
	if err := runHidden(ctx, "reg", "export", item.Path, path, "/y"); err != nil {
		return err
	}
	return verifyRegExport(path, item.Path)
}

func removeWindowsRegistryItem(ctx context.Context, item LeftoverItem) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if item.Kind == LeftoverRegValue {
		key, err := openCleanupRegistryKey(item.Path, registry.QUERY_VALUE|registry.SET_VALUE)
		if err != nil {
			return err
		}
		defer key.Close()
		current, err := captureRunValue(key, item.ValueName)
		if err != nil || !item.snapshot.matches(current) {
			return errChangedTarget
		}
		if err := key.DeleteValue(item.ValueName); err != nil {
			return err
		}
		if _, _, err := key.GetValue(item.ValueName, nil); !errors.Is(err, registry.ErrNotExist) {
			return errors.New("无法确认注册表值已移除")
		}
		return nil
	}
	if err := runHidden(ctx, "reg", "delete", item.Path, "/f"); err != nil {
		return err
	}
	key, err := openCleanupRegistryKey(item.Path, registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return nil
	}
	if err == nil {
		key.Close()
	}
	return errors.New("无法确认注册表项已移除")
}
