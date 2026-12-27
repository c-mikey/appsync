package syncer

import (
	"cmp"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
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
	RefreshMode string `json:"refreshMode,omitempty"` // Local UI only. Never written into a shared manifest.
}

// SaveLocalManifest 将本机清单写入 machines/<machineId>.json（分机存储，避免 Git 冲突）
func SaveLocalManifest(repoDir string, manifest model.MachineManifest) (string, error) {
	if !ValidMachineID(manifest.MachineID) {
		return "", fmt.Errorf("设备标识无效")
	}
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
	f, err := os.CreateTemp(machinesDir, ".manifest-*.tmp")
	if err != nil {
		return "", err
	}
	defer os.Remove(f.Name())
	_, writeErr := f.Write(append(data, '\n'))
	closeErr := f.Close()
	if writeErr != nil {
		return "", writeErr
	}
	if closeErr != nil {
		return "", closeErr
	}
	if err := os.Rename(f.Name(), target); err != nil {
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
		if err != nil || !ValidMachineID(m.MachineID) || m.MachineID+".json" != e.Name() {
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
	m = WithoutWindowsInboxApps(m)
	return &m, nil
}

// LoadMachineByID 按 machineId 读取同步仓库中的清单
func LoadMachineByID(repoDir string, machineID string) (*model.MachineManifest, error) {
	if !ValidMachineID(machineID) {
		return nil, fmt.Errorf("设备标识无效")
	}
	p := filepath.Join(repoDir, "machines", machineID+".json")
	manifest, err := LoadManifest(p)
	if err == nil && manifest.MachineID != machineID {
		return nil, fmt.Errorf("设备清单标识与文件名不一致")
	}
	return manifest, err
}

var machineIDPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$`)

func ValidMachineID(id string) bool {
	return machineIDPattern.MatchString(id)
}

// CompareManifests picks one local entry per remote entry and does not treat conflicting clues as proof of identity.
func CompareManifests(local, remote model.MachineManifest) model.DiffResult {
	local, remote = WithoutWindowsInboxApps(local), WithoutWindowsInboxApps(remote)
	result := model.DiffResult{
		LocalMachineID: local.MachineID, LocalMachineName: local.MachineName,
		RemoteMachineID: remote.MachineID, RemoteMachineName: remote.MachineName,
		ComparedAt: model.NowRFC3339(), RemoteUpdatedAt: remote.UpdatedAt, Freshness: "cached",
		RemoteStoreScanIncomplete: remote.StoreScanIncomplete && (remote.OS == "" || remote.OS == "windows"),
		Items:                     make([]model.DiffItem, 0, len(local.Apps)+len(remote.Apps)),
	}
	localKeys := make([]identityKeys, len(local.Apps))
	localAvailable := make([]bool, len(local.Apps))
	hasUsedApps := false
	for i, app := range local.Apps {
		if localAvailable[i] = hasInventoryEntry(app); localAvailable[i] {
			localKeys[i] = newIdentityKeys(app)
			hasUsedApps = hasUsedApps || app.ActuallyUsed
		}
	}
	type match struct {
		localIndex int
		strength   int
		rank       int
		conflict   bool
		candidates []int
	}
	matches := make([]match, len(remote.Apps))
	claims := make(map[int][]int)
	remoteIDs := make(map[string]int)
	for i, app := range remote.Apps {
		if app.UserState == model.StateIgnored || !hasInventoryEntry(app) {
			matches[i].localIndex = -2
			continue
		}
		key := newIdentityKeys(app)
		if id := fold(app.AppID); id != "" {
			remoteIDs[id]++
		}
		best := match{localIndex: -1}
		for j, available := range localAvailable {
			if !available {
				continue
			}
			if app.ExeName != "" && local.Apps[j].ExeName == "" && localKeys[j].packageID == "" {
				continue
			}
			strength, conflict := key.match(localKeys[j])
			if strength == 0 {
				continue
			}
			rank := strength * 2
			if !conflict {
				rank++
			}
			if rank < best.rank {
				continue
			}
			if rank == best.rank {
				best.conflict = true
				best.candidates = append(best.candidates, j)
				continue
			}
			best = match{localIndex: j, strength: strength, rank: rank, conflict: conflict, candidates: []int{j}}
		}
		matches[i] = best
		if best.localIndex >= 0 && !best.conflict {
			claims[best.localIndex] = append(claims[best.localIndex], i)
		}
	}
	for _, owners := range claims {
		if len(owners) <= 1 {
			continue
		}
		bestStrength, bestCount := 0, 0
		for _, owner := range owners {
			strength := matches[owner].strength
			if strength > bestStrength {
				bestStrength, bestCount = strength, 0
			}
			if strength == bestStrength {
				bestCount++
			}
		}
		for _, owner := range owners {
			matches[owner].conflict = bestCount != 1 || matches[owner].strength != bestStrength
		}
	}

	matched := make(map[int]bool)
	for i, app := range remote.Apps {
		m := matches[i]
		if m.localIndex == -2 {
			continue
		}
		item := model.DiffItem{AppID: app.AppID, DisplayName: app.DisplayName, RemoteVersion: app.Version, RemoteApp: &app}
		switch {
		case strings.TrimSpace(app.AppID) == "":
			item.Status = model.DiffAmbiguous
			item.InstallBlockedReason = "对方清单缺少软件标识"
			result.AmbiguousCount++
		case m.conflict || remoteIDs[fold(app.AppID)] > 1:
			item.Status = model.DiffAmbiguous
			item.InstallBlockedReason = "存在多条候选或来源身份冲突，请先核对软件"
			result.AmbiguousCount++
			for _, candidate := range m.candidates {
				matched[candidate] = true
			}
		case m.localIndex < 0:
			// An unknown version can block automatic installation, not presence detection.
			item.Status = model.DiffMissingOnLocal
			result.MissingCount++
		default:
			matched[m.localIndex] = true
			localApp := local.Apps[m.localIndex]
			item.LocalApp = &localApp
			item.LocalVersion = localApp.Version
			order, comparable := CompareAppVersions(localApp.Version, app.Version)
			switch {
			case !comparable:
				item.Status = model.DiffVersionUnknown
				result.VersionUnknownCount++
			case order < 0:
				item.Status = model.DiffOutdatedLocal
				result.OutdatedCount++
			case order > 0:
				item.Status = model.DiffLocalNewer
				result.LocalNewerCount++
			default:
				item.Status = model.DiffSynced
				result.SyncedCount++
			}
			if localApp.UserState == model.StateIgnored {
				item.InstallBlockedReason = "本机已忽略该软件"
			} else if localApp.CustomLocked {
				item.InstallBlockedReason = "本机软件已锁定自定义来源"
			} else if item.Status == model.DiffOutdatedLocal && m.strength < 3 {
				item.InstallBlockedReason = "仅按名称或文件名识别，请从本机软件详情核对更新"
			}
		}
		if app.CustomLocked && item.InstallBlockedReason == "" {
			item.InstallBlockedReason = "对方的软件已锁定自定义来源"
		}
		if item.Status == model.DiffVersionUnknown && item.InstallBlockedReason == "" {
			item.InstallBlockedReason = "版本无法确认"
		}
		result.Items = append(result.Items, item)
	}
	for i, app := range local.Apps {
		if matched[i] || app.UserState == model.StateIgnored || !localAvailable[i] || (hasUsedApps && !app.ActuallyUsed) {
			continue
		}
		result.Items = append(result.Items, model.DiffItem{
			AppID: app.AppID, DisplayName: app.DisplayName, Status: model.DiffLocalOnly,
			LocalVersion: app.Version, LocalApp: &app,
		})
		result.LocalOnlyCount++
	}
	order := map[model.DiffStatus]int{
		model.DiffMissingOnLocal: 0, model.DiffOutdatedLocal: 1, model.DiffAmbiguous: 2,
		model.DiffVersionUnknown: 3, model.DiffLocalNewer: 4, model.DiffLocalOnly: 5, model.DiffSynced: 6,
	}
	sort.SliceStable(result.Items, func(i, j int) bool {
		a, b := result.Items[i], result.Items[j]
		if a.Status != b.Status {
			return order[a.Status] < order[b.Status]
		}
		return strings.ToLower(a.DisplayName) < strings.ToLower(b.DisplayName)
	})
	return result
}

type identityKeys struct {
	id, repo, winget, packageID, publisher, signer, name, exe string
	legacySigner, product, productName                        string
}

func hasInventoryEntry(app model.AppEntry) bool {
	return !app.LocationUnavailable && !scanner.IsRegistrationOnly(app) && !scanner.IsFilteredInventoryEntry(app)
}

func newIdentityKeys(app model.AppEntry) identityKeys {
	key := identityKeys{
		id: fold(app.AppID), repo: fold(app.Source.GitHubRepo), winget: fold(app.Source.WingetID),
		packageID: fold(app.Source.MSIXFamily), publisher: scanner.NormalizePublisherKey(app.Publisher),
		signer: scanner.NormalizePublisherKey(app.SignerSubject), product: scanner.NormalizePublisherKey(app.PEProductName),
		name: scanner.CanonicalAppKey(app.DisplayName), productName: scanner.CanonicalAppKey(app.PEProductName),
		exe: nonGenericExeKey(app.ExeName),
	}
	if family := scanner.WindowsPackageFamily(app); family != "" {
		key.packageID = family
	}
	// Releases through 0.5.1 truncated quoted certificate names at the
	// first comma. Recognize only a standalone legal suffix, never an
	// arbitrary shared prefix or a different company.
	if base, suffix, ok := strings.Cut(app.SignerSubject, ","); ok {
		switch scanner.NormalizePublisherKey(suffix) {
		case "inc", "ltd", "llc":
			key.legacySigner = scanner.NormalizePublisherKey(base)
		}
	}
	provenance := fold(app.Source.ResolvedBy)
	if strings.HasPrefix(provenance, "ai") || strings.HasPrefix(provenance, "manual") || provenance == "watcher_event" ||
		app.Source.Kind == "cloud_share" || app.Source.Kind == scanner.MetadataWebsiteKind {
		if strings.HasPrefix(key.id, "gh.") || key.id == key.winget {
			key.id = ""
		}
		key.repo, key.winget = "", ""
	} else if provenance == "registry_url" || provenance == "go_buildinfo" || provenance == "zone_id" {
		if strings.HasPrefix(key.id, "gh.") {
			key.id = ""
		}
		key.repo = ""
	}
	return key
}

func SameStrongIdentity(a, b model.AppEntry) bool {
	if !hasInventoryEntry(a) || !hasInventoryEntry(b) {
		return false
	}
	strength, conflict := newIdentityKeys(a).match(newIdentityKeys(b))
	return strength >= 3 && !conflict
}

func fold(value string) string {
	return strings.ToLower(strings.TrimSpace(value))
}

func (a identityKeys) match(b identityKeys) (strength int, conflict bool) {
	same := func(key, other string) bool { return key != "" && key == other }
	different := func(key, other string) bool { return key != "" && other != "" && key != other }
	legacyMatch := same(a.publisher, b.publisher) && same(a.product, b.product) && same(a.exe, b.exe) &&
		(same(a.legacySigner, b.signer) || same(b.legacySigner, a.signer))
	sameName, sameExe, sameProduct := same(a.name, b.name), same(a.exe, b.exe), same(a.productName, b.productName)
	corroboratedExecutable := sameExe && sameProduct && same(a.publisher, b.publisher)
	conflict = different(a.repo, b.repo) || different(a.winget, b.winget) || different(a.packageID, b.packageID) ||
		different(a.publisher, b.publisher) || (different(a.signer, b.signer) && !legacyMatch)
	switch {
	case same(a.packageID, b.packageID):
		return 4, false
	case (same(a.repo, b.repo) || same(a.winget, b.winget)) && (sameName || (sameExe && sameProduct)):
		return 4, conflict
	case corroboratedExecutable:
		return 3, conflict
	case same(a.id, b.id):
		conflict = conflict || (different(a.name, b.name) && different(a.exe, b.exe) && !sameProduct)
		if strings.HasPrefix(a.id, "app.") || strings.HasPrefix(a.id, "portable.") {
			return 2, conflict
		}
		return 3, conflict
	case sameName:
		return 2, conflict || (different(a.exe, b.exe) && different(a.productName, b.productName))
	case sameExe:
		return 1, true
	default:
		return 0, false
	}
}

var genericExeNames = map[string]bool{
	"app.exe": true, "main.exe": true, "client.exe": true, "launcher.exe": true,
	"start.exe": true, "run.exe": true, "index.exe": true, "electron.exe": true,
}

func nonGenericExeKey(exeName string) string {
	low := fold(exeName)
	if genericExeNames[low] {
		return ""
	}
	return low
}

var versionPattern = regexp.MustCompile(`^([0-9]+(?:\.[0-9]+)*)(?:-([0-9A-Za-z]+(?:[.\-][0-9A-Za-z]+)*))?(?:\+[0-9A-Za-z]+(?:[.\-][0-9A-Za-z]+)*)?$`)

// CompareAppVersions compares numeric and semantic versions. Unknown labels never imply equality.
func CompareAppVersions(a, b string) (int, bool) {
	parse := func(value string) []string {
		return versionPattern.FindStringSubmatch(strings.TrimLeft(scanner.NormalizeVersion(value), "vV"))
	}
	pa, pb := parse(a), parse(b)
	if pa == nil || pb == nil {
		return 0, false
	}
	compareNumeric := func(a, b string) int {
		a, b = strings.TrimLeft(a, "0"), strings.TrimLeft(b, "0")
		if len(a) != len(b) {
			return cmp.Compare(len(a), len(b))
		}
		return strings.Compare(a, b)
	}
	digits := func(value string) bool {
		return strings.Trim(value, "0123456789") == ""
	}
	numbersA, numbersB := strings.Split(pa[1], "."), strings.Split(pb[1], ".")
	for i := 0; i < max(len(numbersA), len(numbersB)); i++ {
		x, y := "", ""
		if i < len(numbersA) {
			x = numbersA[i]
		}
		if i < len(numbersB) {
			y = numbersB[i]
		}
		if comparison := compareNumeric(x, y); comparison != 0 {
			return comparison, true
		}
	}
	if pa[2] == "" || pb[2] == "" {
		return strings.Compare(pb[2], pa[2]), true
	}
	// SemVer compares a number numerically and ranks it below a nonnumeric component.
	preA, preB := strings.Split(pa[2], "."), strings.Split(pb[2], ".")
	for i := 0; i < min(len(preA), len(preB)); i++ {
		x, y := preA[i], preB[i]
		var comparison int
		switch {
		case digits(x) && digits(y):
			comparison = compareNumeric(x, y)
		case digits(x):
			comparison = -1
		case digits(y):
			comparison = 1
		default:
			comparison = strings.Compare(x, y)
		}
		if comparison != 0 {
			return comparison, true
		}
	}
	return cmp.Compare(len(preA), len(preB)), true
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
