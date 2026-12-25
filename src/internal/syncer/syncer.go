package syncer

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/scanner"
)

// MachineSummary 同步仓库中每台设备的摘要信息
type MachineSummary struct {
	MachineID   string `json:"machineId"`
	MachineName string `json:"machineName"`
	UpdatedAt   string `json:"updatedAt"`
	AppCount    int    `json:"appCount"`
	IsCurrent   bool   `json:"isCurrent"`
}

// SaveLocalManifest 将本机清单写入 machines/<machineId>.json（分机存储，避免 Git 冲突）
func SaveLocalManifest(repoDir string, manifest model.MachineManifest) (string, error) {
	machinesDir := filepath.Join(repoDir, "machines")
	if err := os.MkdirAll(machinesDir, 0o755); err != nil {
		return "", err
	}
	schemaFile := filepath.Join(repoDir, "schema-version.json")
	if _, err := os.Stat(schemaFile); os.IsNotExist(err) {
		_ = os.WriteFile(schemaFile, []byte(`{"schemaVersion":"1.0"}`+"\n"), 0o644)
	}

	target := filepath.Join(machinesDir, manifest.MachineID+".json")
	data, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(target, append(data, '\n'), 0o644); err != nil {
		return "", err
	}
	return target, nil
}

// ListMachines 列出同步仓库中所有已同步的设备清单
func ListMachines(repoDir string, currentMachineID string) ([]MachineSummary, error) {
	machinesDir := filepath.Join(repoDir, "machines")
	entries, err := os.ReadDir(machinesDir)
	if err != nil {
		if os.IsNotExist(err) {
			return []MachineSummary{}, nil
		}
		return nil, err
	}
	out := make([]MachineSummary, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		m, err := LoadManifest(filepath.Join(machinesDir, e.Name()))
		if err != nil {
			continue
		}
		out = append(out, MachineSummary{
			MachineID:   m.MachineID,
			MachineName: m.MachineName,
			UpdatedAt:   m.UpdatedAt,
			AppCount:    len(m.Apps),
			IsCurrent:   m.MachineID == currentMachineID,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].IsCurrent != out[j].IsCurrent {
			return out[i].IsCurrent
		}
		return out[i].MachineName < out[j].MachineName
	})
	return out, nil
}

// LoadManifest 读取单台设备清单
func LoadManifest(filePath string) (*model.MachineManifest, error) {
	raw, err := os.ReadFile(filePath)
	if err != nil {
		return nil, err
	}
	var m model.MachineManifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	return &m, nil
}

// LoadMachineByID 按 machineId 读取同步仓库中的清单
func LoadMachineByID(repoDir string, machineID string) (*model.MachineManifest, error) {
	p := filepath.Join(repoDir, "machines", machineID+".json")
	return LoadManifest(p)
}

// CompareManifests 确定性计算两台设备的软件差异（零 AI 消耗，按 appId / GitHub / Winget / 规范化去版本号基础名 / 唯一 exe 名多层精准匹配）
func CompareManifests(local, remote model.MachineManifest) model.DiffResult {
	localByID := make(map[string]model.AppEntry, len(local.Apps))
	localByName := make(map[string]model.AppEntry, len(local.Apps))
	localByCanon := make(map[string]model.AppEntry, len(local.Apps))
	localByRepo := make(map[string]model.AppEntry, len(local.Apps))
	localByWinget := make(map[string]model.AppEntry, len(local.Apps))
	localByExe := make(map[string]model.AppEntry, len(local.Apps))

	for _, a := range local.Apps {
		if a.UserState == model.StateIgnored {
			continue
		}
		localByID[a.AppID] = a
		if nk := normalizeKey(a.DisplayName); nk != "" {
			localByName[nk] = a
		}
		if ck := scanner.CanonicalAppKey(a.DisplayName); ck != "" {
			localByCanon[ck] = a
		}
		if a.Source.GitHubRepo != "" {
			localByRepo[strings.ToLower(strings.TrimSpace(a.Source.GitHubRepo))] = a
		}
		if a.Source.WingetID != "" {
			localByWinget[strings.ToLower(strings.TrimSpace(a.Source.WingetID))] = a
		}
		if ek := uniqueExeKey(a.ExeName); ek != "" {
			localByExe[ek] = a
		}
	}

	matchLocal := func(rApp model.AppEntry) (model.AppEntry, bool) {
		if l, ok := localByID[rApp.AppID]; ok {
			return l, true
		}
		if rApp.Source.GitHubRepo != "" {
			if l, ok := localByRepo[strings.ToLower(strings.TrimSpace(rApp.Source.GitHubRepo))]; ok {
				return l, true
			}
		}
		if rApp.Source.WingetID != "" {
			if l, ok := localByWinget[strings.ToLower(strings.TrimSpace(rApp.Source.WingetID))]; ok {
				return l, true
			}
		}
		if nk := normalizeKey(rApp.DisplayName); nk != "" {
			if l, ok := localByName[nk]; ok {
				return l, true
			}
		}
		if ck := scanner.CanonicalAppKey(rApp.DisplayName); ck != "" {
			if l, ok := localByCanon[ck]; ok {
				return l, true
			}
		}
		if ek := uniqueExeKey(rApp.ExeName); ek != "" {
			if l, ok := localByExe[ek]; ok {
				return l, true
			}
		}
		return model.AppEntry{}, false
	}

	remoteMatchedLocal := make(map[string]bool)
	items := make([]model.DiffItem, 0, len(remote.Apps)+len(local.Apps))

	res := model.DiffResult{
		LocalMachineID:    local.MachineID,
		LocalMachineName:  local.MachineName,
		RemoteMachineID:   remote.MachineID,
		RemoteMachineName: remote.MachineName,
		ComparedAt:        model.NowRFC3339(),
	}

	for i := range remote.Apps {
		rApp := remote.Apps[i]
		if rApp.UserState == model.StateIgnored || scanner.IsFilteredNoiseEntry(rApp.DisplayName, rApp.ExeName) {
			continue
		}
		lApp, ok := matchLocal(rApp)
		if !ok {
			rCopy := rApp
			items = append(items, model.DiffItem{
				AppID:         rApp.AppID,
				DisplayName:   rApp.DisplayName,
				Status:        model.DiffMissingOnLocal,
				RemoteVersion: rApp.Version,
				RemoteApp:     &rCopy,
			})
			res.MissingCount++
			continue
		}

		remoteMatchedLocal[lApp.AppID] = true
		if ck := scanner.CanonicalAppKey(lApp.DisplayName); ck != "" {
			remoteMatchedLocal["canon:"+ck] = true
		}
		rCopy, lCopy := rApp, lApp
		if compareVersion(rApp.Version, lApp.Version) > 0 {
			items = append(items, model.DiffItem{
				AppID:         rApp.AppID,
				DisplayName:   rApp.DisplayName,
				Status:        model.DiffOutdatedLocal,
				LocalVersion:  lApp.Version,
				RemoteVersion: rApp.Version,
				LocalApp:      &lCopy,
				RemoteApp:     &rCopy,
			})
			res.OutdatedCount++
		} else {
			items = append(items, model.DiffItem{
				AppID:         rApp.AppID,
				DisplayName:   rApp.DisplayName,
				Status:        model.DiffSynced,
				LocalVersion:  lApp.Version,
				RemoteVersion: rApp.Version,
				LocalApp:      &lCopy,
				RemoteApp:     &rCopy,
			})
			res.SyncedCount++
		}
	}

	hasAnyActuallyUsed := false
	for _, a := range local.Apps {
		if a.ActuallyUsed {
			hasAnyActuallyUsed = true
			break
		}
	}
	for i := range local.Apps {
		lApp := local.Apps[i]
		ck := scanner.CanonicalAppKey(lApp.DisplayName)
		// 「本机独有」在真实扫描清单中仅展示真正在用的软件；而匹配远端软件时始终拿全部本机已装软件比对，杜绝 Tailscale 等后台软件被误判为「本机缺失」
		if (hasAnyActuallyUsed && !lApp.ActuallyUsed) || lApp.UserState == model.StateIgnored || remoteMatchedLocal[lApp.AppID] || (ck != "" && remoteMatchedLocal["canon:"+ck]) {
			continue
		}
		lCopy := lApp
		items = append(items, model.DiffItem{
			AppID:        lApp.AppID,
			DisplayName:  lApp.DisplayName,
			Status:       model.DiffLocalOnly,
			LocalVersion: lApp.Version,
			LocalApp:     &lCopy,
		})
		res.LocalOnlyCount++
	}

	// 按优先级排序：待安装 -> 可更新 -> 本机独有 -> 已同步
	order := map[model.DiffStatus]int{
		model.DiffMissingOnLocal: 0,
		model.DiffOutdatedLocal:  1,
		model.DiffLocalOnly:      2,
		model.DiffSynced:         3,
	}
	sort.Slice(items, func(i, j int) bool {
		if order[items[i].Status] != order[items[j].Status] {
			return order[items[i].Status] < order[items[j].Status]
		}
		return strings.ToLower(items[i].DisplayName) < strings.ToLower(items[j].DisplayName)
	})

	res.Items = items
	return res
}

func normalizeKey(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || (r >= 0x4e00 && r <= 0x9fff) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

var genericExeNames = map[string]bool{
	"app.exe":      true,
	"main.exe":     true,
	"client.exe":   true,
	"launcher.exe": true,
	"start.exe":    true,
	"run.exe":      true,
	"index.exe":    true,
	"electron.exe": true,
}

func uniqueExeKey(exeName string) string {
	low := strings.ToLower(strings.TrimSpace(exeName))
	if low == "" || genericExeNames[low] {
		return ""
	}
	return low
}

// compareVersion 轻量语义化版本号比较（兼容逗号分隔格式如 "1, 4, 25, 306"）：a > b 返回 1，a < b 返回 -1，相等返回 0
func compareVersion(a, b string) int {
	a = strings.TrimPrefix(strings.TrimPrefix(scanner.NormalizeVersion(a), "v"), "V")
	b = strings.TrimPrefix(strings.TrimPrefix(scanner.NormalizeVersion(b), "v"), "V")
	if a == "" || b == "" || a == b {
		return 0
	}
	pa := strings.FieldsFunc(a, func(r rune) bool { return r == '.' || r == '-' || r == '_' || r == ',' || r == ' ' })
	pb := strings.FieldsFunc(b, func(r rune) bool { return r == '.' || r == '-' || r == '_' || r == ',' || r == ' ' })
	n := len(pa)
	if len(pb) > n {
		n = len(pb)
	}
	for i := 0; i < n; i++ {
		var sa, sb string
		if i < len(pa) {
			sa = pa[i]
		}
		if i < len(pb) {
			sb = pb[i]
		}
		na, ea := strconv.Atoi(sa)
		nb, eb := strconv.Atoi(sb)
		if ea == nil && eb == nil {
			if na > nb {
				return 1
			}
			if na < nb {
				return -1
			}
		} else if sa != sb {
			if sa > sb {
				return 1
			}
			return -1
		}
	}
	return 0
}

// CreateDemoRemoteManifest 在尚未连接第二台电脑时，生成一份示例远程机器清单用于本地体验对比界面
func CreateDemoRemoteManifest(repoDir string) error {
	demo := model.MachineManifest{
		SchemaVersion: model.CurrentSchemaVersion,
		MachineID:     "demo-office-pc",
		MachineName:   "示例：公司电脑（演示用）",
		OS:            "windows",
		Arch:          "amd64",
		UpdatedAt:     model.NowRFC3339(),
		Apps: []model.AppEntry{
			{
				AppID:           "voidtools.everything",
				DisplayName:     "Everything",
				Version:         "1.4.1.1026",
				Publisher:       "voidtools",
				InstallKind:     model.InstallKindPortable,
				DiscoverySource: "portable_dir",
				ActuallyUsed:    true,
				PedigreeTier:    model.Tier1Exact,
				SourceStatus:    model.SourceIdentified,
				Source: model.SourceInfo{
					Kind:        "winget",
					WingetID:    "voidtools.Everything",
					HomepageURL: "https://www.voidtools.com/",
					Confidence:  0.99,
					ResolvedBy:  "winget",
				},
				UserState:  model.StateTracked,
				LastSeenAt: model.NowRFC3339(),
			},
			{
				AppID:           "obsidian.obsidian",
				DisplayName:     "Obsidian",
				Version:         "1.8.4",
				Publisher:       "Obsidian",
				InstallKind:     model.InstallKindInstaller,
				DiscoverySource: "registry",
				ActuallyUsed:    true,
				PedigreeTier:    model.Tier1Exact,
				SourceStatus:    model.SourceIdentified,
				Source: model.SourceInfo{
					Kind:        "github_release",
					WingetID:    "Obsidian.Obsidian",
					GitHubRepo:  "obsidianmd/obsidian-releases",
					HomepageURL: "https://obsidian.md",
					Confidence:  0.99,
					ResolvedBy:  "electron_meta",
				},
				UserState:  model.StateTracked,
				LastSeenAt: model.NowRFC3339(),
			},
			{
				AppID:           "local.picgo-portable",
				DisplayName:     "PicGo（绿色版）",
				Version:         "2.4.0",
				Publisher:       "Molunerfinn",
				InstallKind:     model.InstallKindPortable,
				DiscoverySource: "portable_dir",
				ActuallyUsed:    true,
				PedigreeTier:    model.Tier1Exact,
				SourceStatus:    model.SourceIdentified,
				Source: model.SourceInfo{
					Kind:       "github_release",
					GitHubRepo: "Molunerfinn/PicGo",
					Confidence: 0.98,
					ResolvedBy: "electron_meta",
				},
				UserState:  model.StateTracked,
				LastSeenAt: model.NowRFC3339(),
			},
		},
	}
	_, err := SaveLocalManifest(repoDir, demo)
	if err != nil {
		return fmt.Errorf("写入示例清单失败: %w", err)
	}
	return nil
}
