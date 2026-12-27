//go:build windows || darwin

package installer

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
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
	Prerelease bool   `json:"prerelease"`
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

// ErrGitHubVersionMissing is returned only when *every* exact tag was
// absent. A failed integrity check or a missing preview is a different error.
var ErrGitHubVersionMissing = errors.New("GitHub 未找到所选版本")

// ErrNoCompatibleAsset means the confirmed release has no appropriate package for the requested installation.
var ErrNoCompatibleAsset = errors.New("所选发布没有兼容安装包")

// PreflightGitHubPackage resolves the exact version and verifies attachment metadata without installing it.
func PreflightGitHubPackage(ctx context.Context, app model.AppEntry, version, token string, portableOnly bool) (GitHubPackage, error) {
	return preflightGitHubPackage(ctx, app, version, token, portableOnly, netutil.ResolveGitHubTaggedRelease)
}

func preflightGitHubPackage(ctx context.Context, app model.AppEntry, version, token string, portableOnly bool, lookup taggedReleaseLookup) (GitHubPackage, error) {
	if !automaticSource(app) {
		return GitHubPackage{}, errors.New("GitHub 来源尚未确认或已被锁定")
	}
	repo := strings.TrimSpace(app.Source.GitHubRepo)
	if runtime.GOOS == "windows" && strings.EqualFold(repo, "pingdotgg/t3code") && !scanner.IsT3CodeWindowsBeta(app) {
		return GitHubPackage{}, errors.New("无法核实 T3 Code 桌面版的发布者或版本系列，请在发布页核对")
	}
	tags := githubTagCandidates(version)
	if strings.EqualFold(repo, "git-for-windows/git") {
		tags = gitWindowsTags(version)
	}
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
		if release.Draft {
			return GitHubPackage{}, errors.New("所选 GitHub 发布尚未公开")
		}
		asset := platformReleaseAsset(repo, tag, release.Assets, runtime.GOARCH, portableOnly)
		if asset.Name == "" {
			if tag == "v"+strings.TrimPrefix(version, "v") && !release.Prerelease && allowsCapwiseWindowsPreview(app, version, portableOnly) {
				return preflightCapwiseWindowsPreview(ctx, token, tag+"-platform-preview.1", lookup)
			}
			reason := "所选版本没有可确认适用于当前系统和架构的安装包"
			if portableOnly {
				reason = "所选版本没有可用于保留原入口的附件"
			}
			return GitHubPackage{}, &manualPackageError{reason: reason, page: release.HTMLURL, cause: ErrNoCompatibleAsset}
		}
		return confirmedGitHubPackage(ctx, repo, release, asset)
	}
	return GitHubPackage{}, fmt.Errorf("%w %s，请查看发布页", ErrGitHubVersionMissing, version)
}

var capwiseReleaseVersion = regexp.MustCompile(`^v?[0-9]+\.[0-9]+\.[0-9]+$`)

// Capwise ships the Windows x64 installer under a separate preview tag.
// Require the exact stable release first, and never search other versions.
func allowsCapwiseWindowsPreview(app model.AppEntry, version string, portableOnly bool) bool {
	if !capwiseReleaseVersion.MatchString(version) {
		return false
	}
	if strings.TrimPrefix(version, "v") == capwiseVersion && (version != capwiseVersion || app.Version != capwiseVersion) {
		return false
	}
	return runtime.GOOS == "windows" && runtime.GOARCH == "amd64" && !portableOnly &&
		app.Source.GitHubRepo == capwiseRepository && app.InstallKind == model.InstallKindInstaller &&
		app.DisplayName == "Capwise" && strings.EqualFold(app.ExeName, "Capwise.exe")
}

func (p GitHubPackage) matchesCapwiseWindowsPreview() bool {
	stable, ok := strings.CutSuffix(p.Version, "-platform-preview.1")
	if !ok || !p.Prerelease || !capwiseReleaseVersion.MatchString(stable) || p.Repository != capwiseRepository || p.Name != capwisePreviewName || p.Kind != GitHubPackageInstaller {
		return false
	}
	if p.Version == capwisePreviewTag {
		return p.Digest == capwisePreviewDigest
	}
	return len(p.Digest) == 64
}

func preflightCapwiseWindowsPreview(ctx context.Context, token, tag string, lookup taggedReleaseLookup) (GitHubPackage, error) {
	release, err := lookup(ctx, capwiseRepository, token, tag)
	if err != nil {
		return GitHubPackage{}, fmt.Errorf("无法读取 Capwise 的 Windows x64 预览发布：%w", err)
	}
	if release.TagName == tag && release.Prerelease && !release.Draft {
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
	if release.Draft || release.ID <= 0 || asset.ID <= 0 || asset.Size <= 0 {
		return GitHubPackage{}, &manualPackageError{reason: "GitHub 发布附件缺少完整的标识或大小，无法自动安装", page: release.HTMLURL}
	}
	if asset.Size > maxDownloadSize {
		return GitHubPackage{}, &manualPackageError{reason: "安装附件超过允许大小", page: release.HTMLURL}
	}
	digest, err := netutil.GitHubReleaseAssetSHA256(ctx, release, asset)
	if err != nil {
		return GitHubPackage{}, &manualPackageError{reason: "无法确认 GitHub 附件的发布摘要：" + err.Error(), page: release.HTMLURL}
	}
	return GitHubPackage{
		Repository: repo, Prerelease: release.Prerelease, Version: release.TagName, Name: asset.Name, Digest: digest, URL: asset.BrowserDownloadURL,
		Kind: kind, ReleaseID: release.ID, AssetID: asset.ID, Size: asset.Size,
	}, nil
}

func (j installJob) getConfirmedGitHubPackage() (string, func(), error) {
	j.progress("github_release", StatusResolving, 10, "正在核对已确认的 GitHub 发布附件")
	pkg := j.githubPackage
	if !j.matchesConfirmedGitHubPackage() {
		return "", nil, &manualPackageError{reason: "缺少匹配所选版本和安装方式的 GitHub 附件，请重新确认"}
	}
	if err := recheckGitHubPackage(j.ctx, pkg, j.token, netutil.ResolveGitHubTaggedRelease); err != nil {
		return "", nil, err
	}
	return j.getPackage("github_release", pkg.Name, pkg.URL, pkg.Digest, pkg.Size, nil)
}

func (j installJob) matchesConfirmedGitHubPackage() bool {
	pkg := j.githubPackage
	repo := strings.TrimSpace(j.app.Source.GitHubRepo)
	asset := netutil.GitHubAsset{Name: pkg.Name, BrowserDownloadURL: pkg.URL}
	return pkg.Repository == repo && j.matchesGitHubPackageVersion() && pkg.Kind == githubPackageKind(pkg.Name) &&
		platformReleaseAsset(repo, pkg.Version, []netutil.GitHubAsset{asset}, runtime.GOARCH, j.targetDir != "").Name != ""
}

func (j installJob) matchesGitHubPackageVersion() bool {
	if strings.EqualFold(j.app.Source.GitHubRepo, "git-for-windows/git") {
		return slices.Contains(gitWindowsTags(j.version), j.githubPackage.Version)
	}
	if slices.Contains(githubTagCandidates(j.version), j.githubPackage.Version) {
		return true
	}
	return allowsCapwiseWindowsPreview(j.app, j.version, j.targetDir != "") && j.githubPackage.Version == "v"+strings.TrimPrefix(j.version, "v")+"-platform-preview.1" && j.githubPackage.matchesCapwiseWindowsPreview()
}

// Git for Windows publishes vX.Y.Z.windows.N. Its Windows registration
// and installer use X.Y.Z for the first build and X.Y.Z.N thereafter.
var gitWindowsTag = regexp.MustCompile(`^v([0-9]+\.[0-9]+\.[0-9]+)\.windows\.([1-9][0-9]*)$`)
var gitWindowsBuild = regexp.MustCompile(`^v?([0-9]+\.[0-9]+\.[0-9]+)(?:\.([1-9][0-9]*))?$`)

func GitWindowsVersion(tag string) string {
	parts := gitWindowsTag.FindStringSubmatch(tag)
	if parts == nil {
		return ""
	}
	if parts[2] == "1" {
		return parts[1]
	}
	return parts[1] + "." + parts[2]
}

func gitWindowsTags(version string) []string {
	parts := gitWindowsBuild.FindStringSubmatch(version)
	if parts == nil {
		return nil
	}
	build := parts[2]
	if build == "" {
		build = "1"
	}
	return []string{"v" + parts[1] + ".windows." + build}
}

func recheckGitHubPackage(ctx context.Context, pkg GitHubPackage, token string, lookup taggedReleaseLookup) error {
	release, err := lookup(ctx, pkg.Repository, token, pkg.Version)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return &manualPackageError{reason: "无法复核已确认的 GitHub 发布标签，请刷新后重新确认：" + err.Error()}
	}
	if release.TagName == pkg.Version && (!pkg.matchesCapwiseWindowsPreview() || release.Prerelease) {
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
