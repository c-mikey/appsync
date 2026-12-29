//go:build windows || darwin

package service

import (
	"path/filepath"
	"strings"

	"github.com/appsync-project/appsync/internal/config"
	"github.com/appsync-project/appsync/internal/installer"
	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/vault"
)

// AddPortableDirectory is used only after the user chooses to include this
// folder in future scans. A subsequent review binds the new destination.
func (s *AppService) AddPortableDirectory(path string) (*config.PublicConfig, error) {
	if err := installer.ValidatePortableInstallRoot(path); err != nil {
		return nil, err
	}
	pub, err := s.store.AppendPortableDirectory(path, s.defaultPortableRoot())
	if err != nil {
		return nil, err
	}
	if s.watchEng != nil {
		s.watchEng.UpdateOptions(s.portableRoots(pub.PortableDirs), pub.ExtraDownloadDirs, pub.EnableCloudLinkClip)
	}
	return pub, nil
}

func markConflictingPortableTargets(items []InstallReviewItem) {
	used := make(map[string]int)
	for i := range items {
		row := &items[i]
		if !row.ChooseRoot || row.Reason != "" || row.Target == "" {
			continue
		}
		key := strings.ToLower(filepath.Clean(row.Target))
		if other, exists := used[key]; exists {
			const message = "两款软件的安装目录相同。请返回列表分别选择，并使用不同的文件夹"
			row.Reason, items[other].Reason = message, message
		} else {
			used[key] = i
		}
	}
}

func preparePrivateVault(row *InstallReviewItem, app model.AppEntry, repoURL, token string) {
	owner, repo, err := vault.ParseGitHubOwnerRepo(repoURL)
	if err != nil || token == "" {
		row.Reason = "请先在设置中连接保存此备份的 GitHub 私有仓库，并填写访问令牌"
		return
	}
	asset := vault.ResolveReference(app.BackupAsset, repoURL)
	if app.InstallKind != model.InstallKindPortable || !backupMatchesVersion(app) || asset == nil {
		row.Reason = "无法核实备份所属仓库、版本或文件摘要，请在来源电脑重新备份"
		return
	}
	row.Source = "私有备份 · " + owner + "/" + repo
	row.Digest = asset.SHA256
}
