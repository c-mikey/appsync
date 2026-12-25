package installer

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/appsync-project/appsync/internal/netutil"
	"github.com/appsync-project/appsync/internal/scanner"
	"golang.org/x/sys/windows"
)

var wingetPackageID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_+-]*(\.[A-Za-z0-9][A-Za-z0-9_+-]*)+$`)

var errWingetNoPackage = errors.New("WinGet 源找不到匹配的软件包或版本")

// ResolveWingetVersion verifies the selected version has a current-platform
// installer and returns its exact identifier from the community catalog.
func ResolveWingetVersion(ctx context.Context, id, version string) (string, error) {
	id, version = strings.TrimSpace(id), scanner.NormalizeVersion(version)
	if !wingetPackageID.MatchString(id) || !windowPackageID.MatchString(version) {
		return "", errors.New("WinGet 软件包标识或所选版本无效")
	}
	output, err := queryWinget(ctx, "show", id, "--versions")
	if err != nil {
		return "", err
	}
	resolved := resolveWingetVersion(output, id, version)
	if resolved == "" {
		return "", fmt.Errorf("WinGet 源找不到唯一匹配版本 %s", version)
	}
	if err := confirmWingetInstaller(ctx, id, resolved); err != nil {
		return "", err
	}
	return resolved, nil
}

// AvailableWingetUpgrade returns the available upgrade for the exact installed
// package, with WinGet's default handling of pins and unknown versions.
func AvailableWingetUpgrade(ctx context.Context, id, installedVersion string) (string, error) {
	id = strings.TrimSpace(id)
	if !wingetPackageID.MatchString(id) || !windowPackageID.MatchString(scanner.NormalizeVersion(installedVersion)) {
		return "", errors.New("无法确认本机软件的 WinGet 标识或版本")
	}
	output, err := queryWinget(ctx, "list", id, "--upgrade-available")
	if errors.Is(err, errWingetNoPackage) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	latest, err := wingetUpgradeFromOutput(output, id, installedVersion)
	if err != nil || latest == "" {
		return "", err
	}
	if err := confirmWingetInstaller(ctx, id, latest); err != nil {
		return "", err
	}
	return latest, nil
}

func confirmWingetInstaller(ctx context.Context, id, version string) error {
	output, err := queryWinget(ctx, "show", id, "--version", version)
	if err != nil {
		return err
	}
	if !matchesWingetInstaller(output, id, version) {
		return fmt.Errorf("WinGet 无法确认版本 %s 在本机有可用安装包", version)
	}
	return nil
}

func queryWinget(ctx context.Context, command, id string, flags ...string) (string, error) {
	exe, err := exec.LookPath("winget.exe")
	if err != nil {
		return "", errors.New("本机缺少可用的 WinGet")
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	args := []string{command, "--id", id, "--exact", "--source", "winget", "--disable-interactivity"}
	cmd := exec.CommandContext(ctx, exe, append(args, flags...)...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	cmd.WaitDelay = time.Second
	output, err := cmd.Output()
	if err == nil {
		return string(output), nil
	}
	if ctx.Err() != nil {
		return "", fmt.Errorf("WinGet 查询未完成：%w", ctx.Err())
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		code := uint32(exit.ExitCode())
		switch code {
		case 0x8A150014, 0x8A150017:
			return "", errWingetNoPackage
		case 0x8A15000F:
			return "", errors.New("WinGet 源缺少所需数据（0x8A15000F）")
		case 0x8A150046:
			return "", errors.New("WinGet 源协议尚未确认")
		default:
			return "", fmt.Errorf("WinGet 查询失败（0x%08X）", code)
		}
	}
	return "", fmt.Errorf("无法启动 WinGet 查询：%w", err)
}

func resolveWingetVersion(output, id, version string) string {
	identity := "[" + strings.ToLower(id) + "]"
	var equivalent string
	ambiguous := false
	foundIdentity, inTable := false, false
	for line := range strings.Lines(output) {
		line = strings.TrimSpace(line)
		if !foundIdentity {
			foundIdentity = strings.HasSuffix(strings.ToLower(line), identity)
			continue
		}
		if !inTable {
			inTable = isWingetTableSeparator(line)
			continue
		}
		if line == version {
			return line
		}
		if windowPackageID.MatchString(line) && sameWingetVersion(line, version) {
			if equivalent != "" && line != equivalent {
				ambiguous = true
			}
			equivalent = line
		}
	}
	if ambiguous {
		return ""
	}
	return equivalent
}

func sameWingetVersion(a, b string) bool {
	a, b = scanner.NormalizeVersion(a), scanner.NormalizeVersion(b)
	if a == b {
		return true
	}
	// Numeric aliases are safe only when prerelease and build identifiers also match.
	suffix := func(version string) string {
		if index := strings.IndexAny(version, "+-"); index >= 0 {
			return version[index:]
		}
		return ""
	}
	return suffix(a) == suffix(b) && sameReleaseVersion(a, b)
}

func matchesWingetInstaller(output, id, version string) bool {
	identity := "[" + strings.ToLower(id) + "]"
	foundIdentity, foundVersion := false, false
	for line := range strings.Lines(output) {
		trimmed := strings.TrimSpace(line)
		if !foundIdentity {
			foundIdentity = strings.HasSuffix(strings.ToLower(trimmed), identity)
			continue
		}
		index := strings.IndexAny(trimmed, ":：")
		if index < 0 {
			continue
		}
		value := strings.TrimSpace(strings.TrimLeft(trimmed[index:], ":："))
		if !foundVersion {
			if value != version {
				return false
			}
			foundVersion = true
			continue
		}
		if strings.HasPrefix(line, "  ") && len(value) == 64 && netutil.SHA256Hex(value) != "" {
			return true
		}
	}
	return false
}

func wingetUpgradeFromOutput(output, id, installedVersion string) (string, error) {
	var version string
	matched, inTable := false, false
	for line := range strings.Lines(output) {
		if !inTable {
			inTable = isWingetTableSeparator(strings.TrimSpace(line))
			continue
		}
		fields := strings.Fields(line)
		// WinGet can omit its Source column when a single source was selected.
		if len(fields) > 0 && strings.EqualFold(fields[len(fields)-1], "winget") {
			fields = fields[:len(fields)-1]
		}
		if len(fields) < 4 || !strings.EqualFold(fields[len(fields)-3], id) {
			continue
		}
		if matched || !sameWingetVersion(fields[len(fields)-2], installedVersion) {
			return "", errors.New("WinGet 未能唯一对应清单中的本机安装及版本")
		}
		version = fields[len(fields)-1]
		if !windowPackageID.MatchString(version) {
			return "", errors.New("WinGet 未提供可确认的更新版本")
		}
		matched = true
	}
	return version, nil
}

func isWingetTableSeparator(line string) bool {
	return len(line) >= 3 && strings.Trim(line, "- ") == ""
}
