//go:build windows || darwin

package service

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/peer"
	"github.com/appsync-project/appsync/internal/scanner"
	"github.com/appsync-project/appsync/internal/vault"
)

type BackupScope struct {
	ConfirmationID string `json:"confirmationId"`
	Folder         string `json:"folder"`
	Repository     string `json:"repository"`
	Version        string `json:"version"`
	Files          int    `json:"files"`
	Bytes          int64  `json:"bytes"`
}

type backupReview struct {
	scope    BackupScope
	identity appPlanIdentity
	meta     scanner.LocalAppMeta
	digest   string
	archive  *vault.PortableArchive
	expires  time.Time
}

func (s *AppService) backupEntry(id string) (model.AppEntry, scanner.LocalAppMeta, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	idx := s.appIndexLocked(id)
	if idx < 0 || s.lastScan.Manifest.Apps[idx].LocationUnavailable {
		return model.AppEntry{}, scanner.LocalAppMeta{}, errors.New("找不到要备份的本机软件")
	}
	return s.lastScan.Manifest.Apps[idx], s.localMeta[id], nil
}

// GetBackupScope freezes the list of shareable files without contacting GitHub.
func (s *AppService) GetBackupScope(ctx context.Context, appID string) (*BackupScope, error) {
	if !peer.SupportsPortableArchive(runtime.GOOS) {
		return nil, errors.New("当前备份格式无法完整保留 macOS 应用签名")
	}
	cfg, err := s.store.Load()
	if err != nil {
		return nil, err
	}
	if _, _, err := vault.ParseGitHubOwnerRepo(cfg.SyncRepoURL); err != nil || cfg.EncryptedGitHubToken == "" {
		return nil, errors.New("请先在设置中填写 GitHub 私有仓库和访问令牌")
	}
	if _, err := s.GetLastScan(); err != nil {
		return nil, err
	}
	app, meta, err := s.backupEntry(appID)
	if err != nil {
		return nil, err
	}
	if !versionMatches(app.Version, app.Version) {
		return nil, errors.New("无法确认当前软件的版本")
	}
	dir, err := peer.PortableTransferDir(meta, s.portableRoots(cfg.PortableDirs))
	if err != nil {
		return nil, err
	}
	archive, err := vault.PlanPortableAppArchive(dir, meta.RawExePath)
	if err != nil {
		return nil, err
	}
	digest, err := vault.PortableArchiveEntrySHA256(ctx, dir, meta.RawExePath)
	if err != nil {
		return nil, err
	}
	files, total := archive.Summary()
	scope := BackupScope{ConfirmationID: rand.Text(), Folder: dir, Repository: cfg.SyncRepoURL, Version: app.Version, Files: files, Bytes: total}
	s.mu.Lock()
	s.pendingBackup = &backupReview{scope: scope, identity: appIdentity(&app), meta: meta, digest: digest, archive: archive, expires: time.Now().Add(10 * time.Minute)}
	s.mu.Unlock()
	return &scope, nil
}

func (s *AppService) takeBackupReview(id, confirmationID string) (*backupReview, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.pendingBackup
	if p == nil || p.identity.ID != id || confirmationID == "" || p.scope.ConfirmationID != confirmationID || !time.Now().Before(p.expires) {
		return nil, errors.New("备份确认已失效，请重新核对备份范围")
	}
	s.pendingBackup = nil
	return p, nil
}

func (s *AppService) BackupAppToPrivateVault(ctx context.Context, appID, confirmationID string) (*model.BackupAsset, error) {
	if err := s.lockCleanup(); err != nil {
		return nil, err
	}
	defer s.cleanupMu.Unlock()
	p, err := s.takeBackupReview(appID, confirmationID)
	if err != nil {
		return nil, err
	}
	if _, err := s.scanLocalApps(ctx); err != nil {
		return nil, err
	}
	app, meta, err := s.backupEntry(appID)
	if err != nil {
		return nil, err
	}
	cfg, err := s.store.Load()
	if err != nil {
		return nil, err
	}
	token := s.store.DecryptGitHubToken(cfg)
	dir, dirErr := peer.PortableTransferDir(meta, s.portableRoots(cfg.PortableDirs))
	if dirErr != nil || p.scope.Folder != dir || p.scope.Repository != cfg.SyncRepoURL || p.identity != appIdentity(&app) ||
		!sameCleanupContext(meta, p.meta) || token == "" {
		return nil, errors.New("软件、目录或备份仓库已变更，请重新核对")
	}
	sameEntry := func() bool {
		digest, err := vault.PortableArchiveEntrySHA256(ctx, dir, meta.RawExePath)
		return err == nil && digest == p.digest
	}
	if !sameEntry() {
		return nil, errors.New("主程序已更换，请重新核对备份")
	}
	if err := vault.VerifyPrivateGitHubRepository(ctx, p.scope.Repository, token); err != nil {
		return nil, err
	}
	staging, err := os.MkdirTemp(s.store.DataDir(), ".vault-staging-")
	if err != nil {
		return nil, err
	}
	defer os.Remove(staging)
	archive := filepath.Join(staging, "program.zip")
	defer os.Remove(archive)
	if _, _, err := p.archive.SaveZIP(archive); err != nil {
		return nil, fmt.Errorf("打包软件目录失败：%w", err)
	}
	latest, err := s.store.Load()
	if err != nil {
		return nil, err
	}
	if latest.SyncRepoURL != cfg.SyncRepoURL || latest.EncryptedGitHubToken != cfg.EncryptedGitHubToken || !sameEntry() {
		return nil, errors.New("备份仓库、授权或文件已变化，未上传备份")
	}
	assetName := "pkg-" + strings.NewReplacer("/", "_", "\\", "_", " ", "_").Replace(appID) + ".zip"
	asset, err := vault.UploadAssetToGitHubVault(ctx, p.scope.Repository, token, archive, assetName)
	if err != nil {
		return nil, err
	}
	asset.Version = p.scope.Version
	unchanged := sameEntry()
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := s.appIndexLocked(appID)
	if !unchanged || idx < 0 || p.identity != appIdentity(&s.lastScan.Manifest.Apps[idx]) || !sameCleanupContext(meta, s.localMeta[appID]) {
		return nil, errors.New("备份已上传，本机软件已变更，请在仓库核对备份附件")
	}
	app = s.lastScan.Manifest.Apps[idx]
	app.BackupAsset = asset
	if err := s.persistAppOverrideLocked(app, false); err != nil {
		return nil, fmt.Errorf("备份已上传，保存本机备份记录失败：%w", err)
	}
	s.replaceAppLocked(idx, app)
	return asset, nil
}
