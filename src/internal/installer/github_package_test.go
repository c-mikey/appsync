//go:build windows || darwin

package installer

import (
	"context"
	"errors"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/netutil"
)

func testRelease(tag, digest string) *netutil.GitHubRelease {
	name := "Sip-" + strings.TrimPrefix(tag, "v") + "-" + runtime.GOOS + "-" + runtime.GOARCH + ".zip"
	return &netutil.GitHubRelease{
		ID: 1, TagName: tag,
		Assets: []netutil.GitHubAsset{{
			ID: 2, Name: name, Digest: "sha256:" + digest, Size: 1024,
			BrowserDownloadURL: "https://github.com/joeseesun/sip/releases/download/" + tag + "/" + name,
		}},
	}
}

func TestGitHubPreflightUsesOnlyRequestedVersionTags(t *testing.T) {
	app := model.AppEntry{Source: model.SourceInfo{GitHubRepo: "joeseesun/sip"}}
	digest := strings.Repeat("a", 64)
	var tags []string
	lookup := func(_ context.Context, repo, token, tag string) (*netutil.GitHubRelease, error) {
		if repo != app.Source.GitHubRepo || token != "test-token" {
			t.Fatal("preflight changed the selected repository or token")
		}
		tags = append(tags, tag)
		switch tag {
		case "v0.4.7":
			return testRelease(tag, digest), nil
		case "latest", "v0.5.4":
			t.Fatal("preflight consulted a different version")
		}
		return nil, netutil.ErrGitHubReleaseNotFound
	}
	pkg, err := preflightGitHubPackage(t.Context(), app, "0.4.7.0", "test-token", true, lookup)
	if err != nil || pkg.Version != "v0.4.7" || pkg.Kind != GitHubPackagePortable || pkg.Digest != digest {
		t.Fatalf("preflight did not resolve the selected portable package: %+v (%v)", pkg, err)
	}
	if want := []string{"0.4.7.0", "v0.4.7.0", "v0.4.7"}; !slices.Equal(tags, want) {
		t.Fatalf("unexpected tag lookups: %v", tags)
	}
	tags = nil
	if _, err := preflightGitHubPackage(t.Context(), app, "", "test-token", true, lookup); err == nil || len(tags) != 0 {
		t.Fatal("missing version triggered a tag lookup")
	}
	for _, tag := range githubTagCandidates("v0.4.7+build2") {
		if !strings.HasSuffix(tag, "+build2") {
			t.Fatalf("explicit build metadata was dropped from tag %q", tag)
		}
	}
}

func TestGitHubPreflightStopsOnLookupFailure(t *testing.T) {
	app := model.AppEntry{Source: model.SourceInfo{GitHubRepo: "joeseesun/sip"}}
	failure := errors.New("rate limited")
	var attempts int
	_, err := preflightGitHubPackage(t.Context(), app, "0.4.7", "", false, func(context.Context, string, string, string) (*netutil.GitHubRelease, error) {
		attempts++
		return nil, failure
	})
	if !errors.Is(err, failure) || attempts != 1 {
		t.Fatalf("expected lookup error to stop the preflight: %v (%d attempts)", err, attempts)
	}
}

func TestGitHubPackageRemainsPinnedAfterPreflight(t *testing.T) {
	const repo = "joeseesun/sip"
	const tag = "v0.4.7"
	digest := strings.Repeat("a", 64)
	app := model.AppEntry{Source: model.SourceInfo{GitHubRepo: repo}}
	before := testRelease(tag, digest)
	pkg, err := preflightGitHubPackage(t.Context(), app, tag, "", false, func(context.Context, string, string, string) (*netutil.GitHubRelease, error) {
		return before, nil
	})
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name   string
		change func(*netutil.GitHubRelease)
	}{
		{"unselected asset added", func(r *netutil.GitHubRelease) {
			r.Assets = append([]netutil.GitHubAsset{{Name: "Sip-windows-x64-setup.exe"}}, r.Assets...)
		}},
		{"digest changed", func(r *netutil.GitHubRelease) { r.Assets[0].Digest = "sha256:" + strings.Repeat("b", 64) }},
		{"asset replaced", func(r *netutil.GitHubRelease) { r.Assets[0].ID++ }},
		{"release replaced", func(r *netutil.GitHubRelease) { r.ID++ }},
		{"size changed", func(r *netutil.GitHubRelease) { r.Assets[0].Size++ }},
		{"release unpublished", func(r *netutil.GitHubRelease) { r.Draft = true }},
		{"asset removed", func(r *netutil.GitHubRelease) { r.Assets = nil }},
		{"tag changed", func(r *netutil.GitHubRelease) { r.TagName = "v0.5.4" }},
		{"URL changed", func(r *netutil.GitHubRelease) {
			r.Assets[0].BrowserDownloadURL = strings.Replace(r.Assets[0].BrowserDownloadURL, tag, "v0.5.4", 1)
		}},
		{"repository changed", func(r *netutil.GitHubRelease) {
			r.Assets[0].BrowserDownloadURL = strings.Replace(r.Assets[0].BrowserDownloadURL, repo, "another/sip", 1)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			after := testRelease(tag, digest)
			tc.change(after)
			err := recheckGitHubPackage(t.Context(), pkg, "", func(_ context.Context, gotRepo, _, gotTag string) (*netutil.GitHubRelease, error) {
				if gotTag != tag || gotRepo != repo {
					t.Fatal("execution requested a different version or repository")
				}
				return after, nil
			})
			if tc.name == "unselected asset added" {
				if err != nil {
					t.Fatalf("changed ordering should keep the confirmed package: %v", err)
				}
			} else if err == nil {
				t.Fatal("accepted a changed package")
			}
		})
	}
}

func TestOnlyAbsentStableTagsPermitASeparateVersionReview(t *testing.T) {
	app := model.AppEntry{DisplayName: "Capwise", ExeName: "Capwise.exe", Version: "0.3.30", InstallKind: model.InstallKindInstaller, Source: model.SourceInfo{GitHubRepo: capwiseRepository}}
	missing := func(context.Context, string, string, string) (*netutil.GitHubRelease, error) {
		return nil, netutil.ErrGitHubReleaseNotFound
	}
	_, err := preflightGitHubPackage(t.Context(), app, app.Version, "", false, missing)
	if !errors.Is(err, ErrGitHubVersionMissing) {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" || runtime.GOARCH != "amd64" {
		return
	}
	_, err = preflightGitHubPackage(t.Context(), app, app.Version, "", false, func(_ context.Context, _, _, tag string) (*netutil.GitHubRelease, error) {
		if tag == "v0.3.30" {
			return &netutil.GitHubRelease{TagName: tag, Assets: []netutil.GitHubAsset{{Name: "Capwise.dmg"}}}, nil
		}
		return nil, netutil.ErrGitHubReleaseNotFound
	})
	if !errors.Is(err, netutil.ErrGitHubReleaseNotFound) || errors.Is(err, ErrGitHubVersionMissing) {
		t.Fatal("a missing preview must not substitute another version", err)
	}
}

func TestCapwiseWindowsUpdateRequiresCorrespondingPreview(t *testing.T) {
	if runtime.GOOS != "windows" || runtime.GOARCH != "amd64" {
		t.Skip("Windows x64 only")
	}
	app := model.AppEntry{DisplayName: "Capwise", ExeName: "Capwise.exe", Version: "0.3.11", InstallKind: model.InstallKindInstaller, Source: model.SourceInfo{GitHubRepo: capwiseRepository}}
	const version = "v0.3.28"
	const preview = version + "-platform-preview.1"
	lookup := func(_ context.Context, repo, token, tag string) (*netutil.GitHubRelease, error) {
		if tag == version {
			return &netutil.GitHubRelease{TagName: tag, Assets: []netutil.GitHubAsset{{Name: "Capwise.dmg"}}}, nil
		}
		if tag != preview {
			t.Fatal(tag)
		}
		return &netutil.GitHubRelease{ID: 23, TagName: tag, Prerelease: true, Assets: []netutil.GitHubAsset{{
			ID: 34, Name: capwisePreviewName, Size: 271484088, Digest: "sha256:d8183adbb506028294629e8a547ec17da488be93369008d1fe771bfb279a37c7",
			BrowserDownloadURL: "https://github.com/" + repo + "/releases/download/" + tag + "/" + capwisePreviewName,
		}}}, nil
	}
	pkg, err := preflightGitHubPackage(t.Context(), app, version, "", false, lookup)
	if err != nil || pkg.Version != preview {
		t.Fatal(pkg, err)
	}
	job := installJob{app: app, version: version, githubPackage: pkg}
	if !job.matchesConfirmedGitHubPackage() {
		t.Fatal("rejected exact Windows preview")
	}
	job.version = "v0.3.27"
	if job.matchesConfirmedGitHubPackage() {
		t.Fatal("accepted mismatched Windows preview")
	}
}

func TestCapwisePreviewIsPinnedToWindowsAMD64AndStableVersion(t *testing.T) {
	if runtime.GOOS != "windows" || runtime.GOARCH != "amd64" {
		t.Skip("the Capwise preview is specific to Windows x64")
	}
	app := model.AppEntry{
		DisplayName: "Capwise", ExeName: "Capwise.exe", Version: capwiseVersion, InstallKind: model.InstallKindInstaller,
		Source: model.SourceInfo{GitHubRepo: capwiseRepository},
	}
	asset := netutil.GitHubAsset{
		ID: 12, Size: 1024, Name: capwisePreviewName, Digest: "sha256:" + capwisePreviewDigest,
		BrowserDownloadURL: "https://github.com/" + capwiseRepository + "/releases/download/" + capwisePreviewTag + "/" + capwisePreviewName,
	}
	for _, tc := range []struct {
		name          string
		repo          string
		appVersion    string
		targetVersion string
		digest        string
		portableOnly  bool
		wantPreview   bool
		wantPackage   bool
	}{
		{"official preview", capwiseRepository, capwiseVersion, capwiseVersion, asset.Digest, false, true, true},
		{"different repository", "fork/capwise", capwiseVersion, capwiseVersion, asset.Digest, false, false, false},
		{"different inventory version", capwiseRepository, "0.3.10", capwiseVersion, asset.Digest, false, false, false},
		{"different target version", capwiseRepository, capwiseVersion, "v0.3.11", asset.Digest, false, false, false},
		{"portable only", capwiseRepository, capwiseVersion, capwiseVersion, asset.Digest, true, false, false},
		{"unexpected digest", capwiseRepository, capwiseVersion, capwiseVersion, "sha256:" + strings.Repeat("b", 64), false, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			entry := app
			entry.Source.GitHubRepo, entry.Version = tc.repo, tc.appVersion
			var requestedPreview bool
			pkg, err := preflightGitHubPackage(t.Context(), entry, tc.targetVersion, "", tc.portableOnly, func(_ context.Context, _, _, tag string) (*netutil.GitHubRelease, error) {
				switch tag {
				case capwiseStableTag:
					return &netutil.GitHubRelease{TagName: tag, Assets: []netutil.GitHubAsset{{Name: "Capwise.dmg"}}}, nil
				case capwisePreviewTag:
					requestedPreview = true
					current := asset
					current.Digest = tc.digest
					return &netutil.GitHubRelease{ID: 11, TagName: tag, Prerelease: true, Assets: []netutil.GitHubAsset{current}}, nil
				default:
					return nil, netutil.ErrGitHubReleaseNotFound
				}
			})
			if requestedPreview != tc.wantPreview || (err == nil) != tc.wantPackage {
				t.Fatalf("unexpected preflight result: %+v (%v), preview looked up = %v", pkg, err, requestedPreview)
			}
			if tc.wantPackage {
				job := installJob{app: entry, version: tc.targetVersion, githubPackage: pkg}
				if !job.matchesGitHubPackageVersion() || !pkg.matchesCapwiseWindowsPreview() {
					t.Fatalf("official preview could not be installed: %+v", pkg)
				}
				job.githubPackage.Digest = strings.Repeat("b", 64)
				if job.matchesGitHubPackageVersion() {
					t.Fatal("changed preview digest could be installed")
				}
			}
		})
	}
}
