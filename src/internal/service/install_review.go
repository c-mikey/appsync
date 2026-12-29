package service

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/appsync-project/appsync/internal/installer"
	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/netutil"
	"github.com/appsync-project/appsync/internal/peer"
	"github.com/appsync-project/appsync/internal/scanner"
)

type InstallReviewItem struct {
	AppID        string `json:"appId"`
	DisplayName  string `json:"displayName"`
	LocalVersion string `json:"localVersion"`
	Version      string `json:"version"`
	Channel      string `json:"channel"`
	Source       string `json:"source"`
	Kind         string `json:"kind"`
	Tag          string `json:"tag"`
	Prerelease   bool   `json:"prerelease"`
	File         string `json:"file"`
	Digest       string `json:"digest"`
	Target       string `json:"target"`
	ChooseRoot   bool   `json:"chooseRoot"`
	Reason       string `json:"reason"`
	ManualURL    string `json:"manualUrl,omitempty"`
	Alternative  string `json:"alternative,omitempty"`
	DownloadURL  string `json:"downloadUrl,omitempty"`
}

type InstallReview struct {
	ID    string              `json:"id"`
	Root  string              `json:"root"`
	Roots []string            `json:"roots"`
	Items []InstallReviewItem `json:"items"`
}

// Only opaque, single-use confirmation IDs cross back from the webview.
type installPlan struct {
	id, machine, root string
	expires           time.Time
	items             map[string]model.DiffItem
	update            checkedUpdate
	packages          map[string]installer.GitHubPackage
	catalog           map[string]installer.CatalogPackage
	channels          map[string]string
	peerDigests       map[string]string
	vaultRepo         string
	versions          map[string]string
	updateMeta        scanner.LocalAppMeta
}

func (s *AppService) PrepareInstall(request context.Context, machine string, ids []string, root string) (*InstallReview, error) {
	if err := request.Err(); err != nil {
		return nil, err
	}
	if len(ids) == 0 || (machine == "" && len(ids) != 1) {
		return nil, errors.New("请先选择软件")
	}
	cfg, err := s.store.Load()
	if err != nil {
		return nil, err
	}
	roots := s.portableRoots(cfg.PortableDirs)
	if root == "" {
		root = s.installRoot(cfg)
	}
	if !slices.Contains(roots, root) {
		return nil, errors.New("可用目录已改变，请重新选择")
	}
	plan := &installPlan{
		id: rand.Text(), machine: machine, root: root,
		items: map[string]model.DiffItem{}, packages: map[string]installer.GitHubPackage{},
		catalog:  map[string]installer.CatalogPackage{},
		channels: map[string]string{}, versions: map[string]string{}, peerDigests: map[string]string{}, vaultRepo: cfg.SyncRepoURL,
	}
	review := &InstallReview{ID: plan.id, Root: root, Roots: roots}
	s.mu.Lock()
	if s.lastScan == nil {
		s.mu.Unlock()
		return nil, errors.New("请先扫描本机")
	}
	items := actionableItems(s.confirmedDiffs[machine])
	if machine == "" {
		idx := s.appIndexLocked(ids[0])
		plan.update = s.checkedUpdates[ids[0]]
		if idx < 0 || plan.update.version == "" || appIdentity(&s.lastScan.Manifest.Apps[idx]) != plan.update.before {
			s.mu.Unlock()
			return nil, errors.New("更新信息已变更，请重新检查更新")
		}
		a := s.lastScan.Manifest.Apps[idx]
		channel := plan.update.channel
		if channel != "github_release" && channel != "winget" && channel != "winget_manifest" {
			s.mu.Unlock()
			return nil, errors.New("没有已确认的本机更新来源")
		}
		items[a.AppID] = model.DiffItem{AppID: a.AppID, DisplayName: a.DisplayName, Status: model.DiffOutdatedLocal, LocalVersion: a.Version, RemoteVersion: plan.update.version, RemoteApp: &a, LocalApp: &a, InstallChannel: channel}
	}
	for _, id := range ids {
		item, ok := items[id]
		if !ok || (machine != "" && !eligibleItem(item)) {
			s.mu.Unlock()
			return nil, errors.New("清单已改变，请返回列表重新选择")
		}
		if len(ids) > 1 && (item.InstallChannel == "website" || item.InstallChannel == "microsoft_store") {
			s.mu.Unlock()
			return nil, errors.New("需要手动获取的软件请单独打开，不能批量安装")
		}
		if _, exists := plan.items[id]; exists {
			continue
		}
		plan.items[id] = item
		row := InstallReviewItem{AppID: id, DisplayName: item.DisplayName, Version: item.RemoteVersion, LocalVersion: item.LocalVersion, Channel: item.InstallChannel}
		if item.LocalApp != nil {
			local := s.localMeta[item.LocalApp.AppID]
			plan.updateMeta = local
			if item.InstallChannel != "website" && item.LocalApp.InstallKind == model.InstallKindPortable {
				dir, e := peer.PortableShareDir(local, roots)
				if e != nil {
					row.Reason = e.Error()
				} else {
					row.Target = dir
				}
			}
			if item.InstallChannel != "website" && (item.LocalApp.InstallKind == model.InstallKindUnknown || item.LocalApp.InstallKind == model.InstallKindMSIX) {
				row.Reason = "请通过软件本身或系统更新，无法安全覆盖现有安装"
			}
		}
		review.Items = append(review.Items, row)
	}
	if err := request.Err(); err != nil {
		s.mu.Unlock()
		return nil, err
	}
	s.pendingInstall = plan
	s.mu.Unlock()
	token := s.store.DecryptGitHubToken(cfg)
	var paired *peer.PairedPeerInfo
	if s.peerMgr != nil && machine != "" {
		if info, ok := s.peerMgr.GetPairedPeer(machine); ok && info.MachineID == machine {
			paired = &info
		}
	}
	ctx, cancel := context.WithTimeout(request, 60*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	slots := make(chan struct{}, 4)
	packages := make([]installer.GitHubPackage, len(review.Items))
	catalog := make([]installer.CatalogPackage, len(review.Items))
	for i := range review.Items {
		if review.Items[i].Reason != "" {
			continue
		}
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
			review.Items[i].Reason = "安装包核对超时，请稍后重新核对"
			continue
		}
		wg.Go(func() {
			defer func() { <-slots }()
			row := &review.Items[i]
			item := plan.items[row.AppID]
			if ctx.Err() != nil {
				row.Reason = "安装包核对超时，请稍后重新核对"
				return
			}
			if row.Channel == "winget_manifest" {
				catalog[i] = prepareCatalog(ctx, row, item, plan.updateMeta)
			} else {
				packages[i] = preparePackage(ctx, row, item, root, token)
				if row.Reason == "" && row.Channel == "lan_peer" {
					digest, e := installer.PreflightPeerEntry(ctx, *item.RemoteApp, paired)
					if e != nil {
						row.Reason = e.Error()
					} else {
						row.Digest = digest
						row.File = item.RemoteApp.ExeName
					}
				}
				if row.Reason == "" && row.Channel == "private_vault" {
					preparePrivateVault(row, *item.RemoteApp, cfg.SyncRepoURL, token)
				}
			}
			if ctx.Err() != nil && row.Reason != "" {
				row.Reason = "安装包核对超时，请稍后重新核对"
			}
		})
	}
	wg.Wait()
	markConflictingPortableTargets(review.Items)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pendingInstall != plan {
		return nil, errors.New("请使用最近一次核对的安装信息")
	}
	if err := request.Err(); err != nil {
		s.pendingInstall = nil
		return nil, err
	}
	for i, row := range review.Items {
		if row.Reason != "" {
			delete(plan.items, row.AppID)
			continue
		}
		plan.channels[row.AppID] = row.Channel
		plan.versions[row.AppID] = row.Version
		if row.Channel == "lan_peer" {
			plan.peerDigests[row.AppID] = row.Digest
		}
		if row.Channel == "github_release" {
			plan.packages[row.AppID] = packages[i]
		}
		if row.Channel == "winget_manifest" {
			plan.catalog[row.AppID] = catalog[i]
		}
	}
	plan.expires = time.Now().Add(10 * time.Minute)
	return review, nil
}

func prepareCatalog(ctx context.Context, row *InstallReviewItem, item model.DiffItem, local scanner.LocalAppMeta) installer.CatalogPackage {
	app := *item.RemoteApp
	row.Source = "WinGet 公开目录 · " + app.Source.WingetID
	if app.Source.WingetID == "Tencent.TIM" {
		row.Source = "腾讯 TIM 官方下载页"
	}
	if product, ok := scanner.WindowsCatalogProduct(app); ok {
		row.ManualURL = product.Homepage
	}
	if row.Target != "" || (item.LocalApp != nil && item.LocalApp.InstallKind != model.InstallKindInstaller) {
		row.Reason = "无法用厂商安装程序覆盖此安装类型"
		return installer.CatalogPackage{}
	}
	var target installer.CatalogTarget
	if item.LocalApp != nil {
		var err error
		target, err = installer.InstalledCatalogTarget(local)
		if err != nil {
			row.Reason = err.Error()
			return installer.CatalogPackage{}
		}
		row.Target = target.Entry
	}
	pkg, err := installer.PreflightCatalog(ctx, app, row.Version, item.LocalApp == nil, target)
	if err != nil {
		row.Reason = err.Error()
		return installer.CatalogPackage{}
	}
	if !versionMatches(pkg.Version, row.Version) {
		row.Alternative = "对方版本 " + row.Version + " 暂不可用，可改装 " + pkg.Version
	}
	row.Kind, row.Version, row.File, row.Digest, row.DownloadURL = "installer", pkg.Version, pkg.Name, pkg.Digest, pkg.URL
	row.Prerelease = strings.Contains(strings.ToLower(pkg.URL), "/beta/")
	scope := map[string]string{"user": "当前用户", "machine": "所有用户", "": "由安装程序决定范围"}[pkg.Scope]
	row.Tag = "· " + scope + " · " + strings.TrimSpace(pkg.Architecture+" "+pkg.Locale)
	if err := installer.CheckCatalogDownload(ctx, pkg); err != nil {
		row.Reason = err.Error()
	}
	return pkg
}

func preparePackage(ctx context.Context, row *InstallReviewItem, item model.DiffItem, root, token string) (pkg installer.GitHubPackage) {
	app := *item.RemoteApp
	row.Kind = row.Channel
	switch row.Channel {
	case "github_latest":
		row.Source = app.Source.GitHubRepo
		if item.LocalApp != nil || app.Version != "" || !trustedLatest(app) {
			row.Reason = "该项目未确认可用的发布来源"
			return
		}
		row.ManualURL = "https://github.com/" + row.Source + "/releases"
		release, err := netutil.ResolveGitHubLatestRelease(ctx, row.Source, token)
		if err != nil || release == nil || release.Prerelease || release.Draft || !versionMatches(release.TagName, release.TagName) {
			row.Reason = "无法确认 GitHub 最新正式版"
			return
		}
		row.Channel, row.Version = "github_release", release.TagName
		row.Alternative = "对方未记录版本，安装最新正式版 " + release.TagName
		fallthrough
	case "github_release":
		row.Source = app.Source.GitHubRepo
		if item.LocalApp == nil && !confirmedGitHubSource(app) {
			row.Reason = "无法在本机核实软件与仓库的对应关系，请查看发布页"
			return
		}
		if gitHubRepoPattern.MatchString(row.Source) && !strings.Contains(row.Source, "..") {
			row.ManualURL = "https://github.com/" + row.Source + "/releases"
		}
		var err error
		pkg, err = reviewGitHubPackage(ctx, row, item, token, installer.PreflightGitHubPackage, netutil.ResolveGitHubLatestRelease)
		if err != nil {
			row.Reason = err.Error()
			// Only a genuinely absent architecture may offer an alternate
			// catalog. Never bypass a changed asset or a failed integrity check.
			if runtime.GOOS == "windows" && item.LocalApp != nil && row.Target == "" && app.Source.WingetID != "" && errors.Is(err, installer.ErrNoCompatibleAsset) {
				if resolved, lookupErr := installer.ResolveWingetVersion(ctx, app.Source.WingetID, row.Version); lookupErr == nil && versionMatches(row.Version, resolved) {
					row.Kind, row.Channel, row.Version, row.Source, row.Reason = "winget", "winget", resolved, app.Source.WingetID, ""
				} else if lookupErr != nil {
					row.Reason += "。备选来源无法使用：" + lookupErr.Error()
				}
			}
			return
		}
		if item.InstallChannel == "github_latest" && (pkg.Prerelease || pkg.Version != row.Version) {
			row.Reason = "发布内容已变更，无法确认最新正式版，请重新核对"
			return
		}
		row.Prerelease = pkg.Prerelease
		row.File, row.Tag, row.Digest, row.Kind = pkg.Name, pkg.Version, pkg.Digest, pkg.Kind
		if runtime.GOOS == "windows" && row.Kind == "portable" && item.LocalApp != nil && row.Target == "" {
			row.Reason = "发布的是便携包，不能覆盖本机安装版。请从发布页选择安装程序"
		}
	case "winget":
		row.Source = app.Source.WingetID
		if item.LocalApp == nil && !confirmedPeerWinGetSource(app) {
			row.Reason = "无法核实 WinGet 包名与软件的对应关系，请核对产品网站"
			return
		}
		if page := installer.ManualDownloadPage(app.Source); strings.HasPrefix(page, "https://") {
			row.ManualURL = page
		}
		if row.Target != "" {
			row.Reason = "WinGet 无法覆盖原便携目录"
		} else if resolved, err := installer.ResolveWingetVersion(ctx, row.Source, row.Version); err != nil {
			row.Reason = err.Error()
		} else if !versionMatches(resolved, row.Version) {
			row.Reason = "WinGet 返回的版本与目标不符"
		} else {
			row.Version = resolved
		}
	case "microsoft_store":
		if runtime.GOOS != "windows" || item.LocalApp != nil || scanner.StoreListingURI(app) == "" {
			row.Reason = "无法核对 Microsoft Store 应用标识"
			return
		}
		row.Source = "Microsoft Store · " + app.Source.MSIXFamily
		return
	case "website":
		row.Source = installer.ManualDownloadPage(app.Source)
		if row.Source == "" {
			row.Reason = "没有可用的手动下载页，请核对来源"
		}
		return
	case "lan_peer", "private_vault":
		row.Kind = "portable"
		if row.Channel == "private_vault" {
			row.Source = "私有备份"
		} else {
			row.Source = "局域网配对电脑"
		}
	default:
		row.Reason = "没有可用的安装方式"
	}
	if runtime.GOOS == "windows" && row.Kind == "portable" && row.Target == "" && row.Reason == "" {
		row.ChooseRoot = true
		row.Target = installer.PortableInstallDirectory(root, app.DisplayName)
		if e := installer.ValidatePortableInstallDirectory(row.Target); e != nil {
			row.Reason = e.Error()
		} else if !strings.EqualFold(filepath.Ext(app.ExeName), ".exe") || filepath.Base(app.ExeName) != app.ExeName {
			row.Reason = "清单中没有可核实的主程序名称，请在对方刷新后重试"
		} else if _, err := os.Lstat(row.Target); !os.IsNotExist(err) {
			row.Reason = "目标已存在或无法访问。请更换目录，避免覆盖原文件"
		}
	}
	return
}

func (s *AppService) takeInstallPlan(id string, ids []string) (*installPlan, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.pendingInstall
	if p == nil || p.id != id || !time.Now().Before(p.expires) || len(ids) == 0 {
		return nil, errors.New("确认已过期，请重新核对安装信息")
	}
	for _, appID := range ids {
		if _, ok := p.items[appID]; !ok {
			return nil, errors.New("所选软件未通过安装核对")
		}
	}
	s.pendingInstall = nil
	return p, nil
}

func (s *AppService) StartBatchInstall(id string, ids []string) (installer.InstallBatchState, error) {
	p, err := s.takeInstallPlan(id, ids)
	if err != nil {
		return installer.InstallBatchState{}, err
	}
	cfg, err := s.store.Load()
	if err != nil {
		return installer.InstallBatchState{}, err
	}
	if !slices.Contains(s.portableRoots(cfg.PortableDirs), p.root) {
		return installer.InstallBatchState{}, errors.New("安装目录已变更，请重新确认")
	}
	if p.machine == "" {
		return s.upgradeLocalApp(ids[0], p)
	}
	return s.startReviewedBatch(p, ids)
}

// Only reveal an entry verified by the current batch. Never run the application.
func (s *AppService) RevealInstalledApp(id string) error {
	for _, task := range s.installMgr.GetState().Tasks {
		if task.AppID != id || task.Status != installer.StatusDone || task.TargetPath == "" {
			continue
		}
		path := task.TargetPath
		if !filepath.IsAbs(path) || !entryAvailable(path) {
			break
		}
		var cmd *exec.Cmd
		switch runtime.GOOS {
		case "windows":
			cmd = exec.Command("explorer.exe", "/select,", path)
		case "darwin":
			cmd = exec.Command("/usr/bin/open", "-R", path)
		default:
			return fmt.Errorf("请手动打开所在文件夹")
		}
		if err := cmd.Start(); err != nil {
			return err
		}
		return cmd.Process.Release()
	}
	return errors.New("无法定位程序，请刷新本机列表后查看")
}
