//go:build windows || darwin

package installer

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/netutil"
	"github.com/appsync-project/appsync/internal/scanner"
)

const (
	GitHubPackagePortable  = "portable"
	GitHubPackageInstaller = "installer"
	GitHubPackageDiskImage = "disk_image"

	capwiseRepository    = "joeseesun/capwise"
	capwiseVersion       = "0.3.11"
	capwiseStableTag     = "v0.3.11"
	capwisePreviewTag    = "v0.3.11-platform-preview.1"
	capwisePreviewName   = "Capwise-Windows-x64-Setup.exe"
	capwisePreviewDigest = "61abc88ff6f9aceb2da0788a255fd58de923d0d2cd82e1dbffad0e485446324f"
)

// GitHubPackage identifies the attachment presented for confirmation.
type GitHubPackage struct {
	Repository string `json:"repository"`
	Version    string `json:"version"`
	Name       string `json:"name"`
	Digest     string `json:"digest"`
	URL        string `json:"url"`
	Kind       string `json:"kind"`
	ReleaseID  int64  `json:"releaseId"`
	AssetID    int64  `json:"assetId"`
	Size       int64  `json:"size"`
}

type taggedReleaseLookup func(context.Context, string, string, string) (*netutil.GitHubRelease, error)

// PreflightGitHubPackage resolves the exact version and verifies attachment metadata without installing it.
func PreflightGitHubPackage(ctx context.Context, app model.AppEntry, version, token string, portableOnly bool) (GitHubPackage, error) {
	return preflightGitHubPackage(ctx, app, version, token, portableOnly, netutil.ResolveGitHubTaggedRelease)
}

func preflightGitHubPackage(ctx context.Context, app model.AppEntry, version, token string, portableOnly bool, lookup taggedReleaseLookup) (GitHubPackage, error) {
	if !automaticSource(app) {
		return GitHubPackage{}, errors.New("GitHub 来源尚未确认或已被锁定")
	}
	repo := strings.TrimSpace(app.Source.GitHubRepo)
	tags := githubTagCandidates(version)
	if len(tags) == 0 {
		return GitHubPackage{}, errors.New("没有可确认的 GitHub 版本，请刷新后重新确认")
	}
	for _, tag := range tags {
		release, err := lookup(ctx, repo, token, tag)
		if errors.Is(err, netutil.ErrGitHubReleaseNotFound) {
			continue
		}
		if err != nil {
			return GitHubPackage{}, fmt.Errorf("无法读取 GitHub 发布标签 %s：%w", tag, err)
		}
		if release.TagName != tag {
			return GitHubPackage{}, errors.New("GitHub 返回的发布标签已变更，请刷新后重新确认")
		}
		asset := platformReleaseAsset(release.Assets, runtime.GOARCH, portableOnly)
		if asset.Name == "" {
			if tag == capwiseStableTag && allowsCapwiseWindowsPreview(app, version, portableOnly) {
				return preflightCapwiseWindowsPreview(ctx, token, lookup)
			}
			reason := "所选版本没有适用于当前系统和架构的附件"
			if portableOnly {
				reason = "所选版本没有可用于保留原入口的附件"
			}
			return GitHubPackage{}, &manualPackageError{reason: reason, page: release.HTMLURL}
		}
		return confirmedGitHubPackage(ctx, repo, release, asset)
	}
	return GitHubPackage{}, fmt.Errorf("无法在 GitHub 找到所选版本 %s，请刷新后重新确认", version)
}

func allowsCapwiseWindowsPreview(app model.AppEntry, version string, portableOnly bool) bool {
	return runtime.GOOS == "windows" && runtime.GOARCH == "amd64" && !portableOnly &&
		app.Source.GitHubRepo == capwiseRepository && strings.TrimSpace(version) == capwiseVersion &&
		strings.TrimSpace(app.Version) == capwiseVersion && app.InstallKind == model.InstallKindInstaller &&
		app.DisplayName == "Capwise" && strings.EqualFold(app.ExeName, "Capwise.exe")
}

func (p GitHubPackage) matchesCapwiseWindowsPreview() bool {
	return p.Version == capwisePreviewTag && p.Name == capwisePreviewName &&
		p.Digest == capwisePreviewDigest && p.Kind == GitHubPackageInstaller
}

func preflightCapwiseWindowsPreview(ctx context.Context, token string, lookup taggedReleaseLookup) (GitHubPackage, error) {
	release, err := lookup(ctx, capwiseRepository, token, capwisePreviewTag)
	if err != nil {
		return GitHubPackage{}, fmt.Errorf("无法读取 Capwise 的 Windows x64 预览发布：%w", err)
	}
	if release.TagName == capwisePreviewTag {
		for _, asset := range release.Assets {
			if asset.Name != capwisePreviewName {
				continue
			}
			pkg, err := confirmedGitHubPackage(ctx, capwiseRepository, release, asset)
			if err != nil {
				return GitHubPackage{}, err
			}
			if pkg.matchesCapwiseWindowsPreview() {
				return pkg, nil
			}
			break
		}
	}
	return GitHubPackage{}, &manualPackageError{reason: "Capwise 的 Windows x64 预览附件已变更，请重新确认", page: release.HTMLURL}
}

func githubTagCandidates(version string) []string {
	version = scanner.NormalizeVersion(version)
	normalized := strings.TrimLeft(version, "vV")
	if !sameReleaseVersion(normalized, normalized) {
		return nil
	}
	var tags []string
	for _, tag := range []string{version, "v" + normalized, normalized} {
		if !slices.Contains(tags, tag) {
			tags = append(tags, tag)
		}
	}
	if !strings.ContainsAny(normalized, "-+") {
		parts := strings.Split(normalized, ".")
		for len(parts) > 3 && strings.Trim(parts[len(parts)-1], "0") == "" {
			parts = parts[:len(parts)-1]
			short := strings.Join(parts, ".")
			tags = append(tags, "v"+short, short)
		}
	}
	return tags
}

func githubPackageKind(name string) string {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".zip":
		return GitHubPackagePortable
	case ".dmg":
		return GitHubPackageDiskImage
	case ".exe", ".msi", ".pkg":
		return GitHubPackageInstaller
	}
	return ""
}

func confirmedGitHubPackage(ctx context.Context, repo string, release *netutil.GitHubRelease, asset netutil.GitHubAsset) (GitHubPackage, error) {
	kind := githubPackageKind(asset.Name)
	if kind == "" || !validPackageName(asset.Name) || !netutil.GitHubReleaseAssetMatches(repo, release.TagName, asset) {
		return GitHubPackage{}, errors.New("附件与所选 GitHub 仓库、发布标签或文件名不符，请重新确认")
	}
	digest, err := netutil.GitHubReleaseAssetSHA256(ctx, release, asset)
	if err != nil {
		return GitHubPackage{}, &manualPackageError{reason: "无法确认 GitHub 附件的发布摘要：" + err.Error(), page: release.HTMLURL}
	}
	return GitHubPackage{
		Repository: repo, Version: release.TagName, Name: asset.Name, Digest: digest, URL: asset.BrowserDownloadURL,
		Kind: kind, ReleaseID: release.ID, AssetID: asset.ID, Size: asset.Size,
	}, nil
}

func (j installJob) getConfirmedGitHubPackage() (string, func(), error) {
	j.progress("github_release", StatusResolving, 10, "正在核对已确认的 GitHub 发布附件")
	pkg := j.githubPackage
	repo := strings.TrimSpace(j.app.Source.GitHubRepo)
	asset := netutil.GitHubAsset{Name: pkg.Name, BrowserDownloadURL: pkg.URL}
	if pkg.Repository != repo || !j.matchesGitHubPackageVersion() ||
		pkg.Kind != githubPackageKind(pkg.Name) || platformReleaseAsset([]netutil.GitHubAsset{asset}, runtime.GOARCH, j.targetDir != "").Name == "" {
		return "", nil, &manualPackageError{reason: "缺少匹配所选版本和安装方式的 GitHub 附件，请重新确认"}
	}
	if err := recheckGitHubPackage(j.ctx, pkg, j.token, netutil.ResolveGitHubTaggedRelease); err != nil {
		return "", nil, err
	}
	return j.getPackage("github_release", pkg.Name, pkg.URL, pkg.Digest, nil)
}

func (j installJob) matchesGitHubPackageVersion() bool {
	if slices.Contains(githubTagCandidates(j.version), j.githubPackage.Version) {
		return true
	}
	return allowsCapwiseWindowsPreview(j.app, j.version, j.targetDir != "") && j.githubPackage.matchesCapwiseWindowsPreview()
}

func recheckGitHubPackage(ctx context.Context, pkg GitHubPackage, token string, lookup taggedReleaseLookup) error {
	release, err := lookup(ctx, pkg.Repository, token, pkg.Version)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return &manualPackageError{reason: "无法复核已确认的 GitHub 发布标签，请刷新后重新确认：" + err.Error()}
	}
	if release.TagName == pkg.Version {
		for _, asset := range release.Assets {
			if asset.Name != pkg.Name {
				continue
			}
			confirmed, err := confirmedGitHubPackage(ctx, pkg.Repository, release, asset)
			if err == nil && confirmed == pkg {
				return nil
			}
			break
		}
	}
	return &manualPackageError{reason: "GitHub 发布附件已变更，请刷新后重新确认", page: release.HTMLURL}
}
