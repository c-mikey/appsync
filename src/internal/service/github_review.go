//go:build windows || darwin

package service

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/appsync-project/appsync/internal/installer"
	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/netutil"
	"github.com/appsync-project/appsync/internal/syncer"
)

var stableGitHubTag = regexp.MustCompile(`^[vV]?[0-9]+(?:\.[0-9]+){1,3}$`)

type exactPackageLookup func(context.Context, model.AppEntry, string, string, bool) (installer.GitHubPackage, error)
type latestReleaseLookup func(context.Context, string, string) (*netutil.GitHubRelease, error)

// Only a missing, independently identified product can opt into a different
// version. A local update, a preview, or an unverifiable download stays pinned.
func reviewGitHubPackage(ctx context.Context, row *InstallReviewItem, item model.DiffItem, token string,
	exact exactPackageLookup, latest latestReleaseLookup) (installer.GitHubPackage, error) {
	app := *item.RemoteApp
	repo := app.Source.GitHubRepo
	pkg, err := exact(ctx, app, row.Version, token, row.Target != "")
	if !errors.Is(err, installer.ErrGitHubVersionMissing) || ctx.Err() != nil || item.LocalApp != nil ||
		item.Status != model.DiffMissingOnLocal || row.Target != "" || row.Alternative != "" ||
		row.Version != app.Version || !stableGitHubTag.MatchString(row.Version) || !confirmedGitHubSource(app) {
		return pkg, err
	}

	release, lookupErr := latest(ctx, repo, token)
	if lookupErr != nil || release == nil || release.Draft || release.Prerelease || ctx.Err() != nil {
		return installer.GitHubPackage{}, err
	}
	version := release.TagName
	if strings.EqualFold(repo, "git-for-windows/git") {
		version = installer.GitWindowsVersion(release.TagName)
	}
	cmp, known := syncer.CompareAppVersions(version, row.Version)
	if !stableGitHubTag.MatchString(version) || !known || cmp <= 0 {
		return installer.GitHubPackage{}, err
	}
	// Resolve the exact new tag through the same platform, metadata and
	// SHA-256 checks as the original. The latest listing alone is not proof.
	pkg, lookupErr = exact(ctx, app, version, token, false)
	if lookupErr != nil {
		return installer.GitHubPackage{}, fmt.Errorf("%w。新版也未通过核对：%v", err, lookupErr)
	}
	if pkg.Version != release.TagName || pkg.Repository != repo || pkg.Prerelease || pkg.Digest == "" ||
		release.ID > 0 && pkg.ReleaseID != release.ID {
		return installer.GitHubPackage{}, err
	}
	row.Alternative = "未找到对方的 " + row.Version + " 版，可改装正式版 " + version
	row.Version = version
	return pkg, nil
}
