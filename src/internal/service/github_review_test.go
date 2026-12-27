//go:build windows || darwin

package service

import (
	"context"
	"errors"
	"github.com/appsync-project/appsync/internal/installer"
	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/netutil"
	"strings"
	"testing"
)

func TestGitHubAlternativeRequiresNewReviewOfANewerStablePackage(t *testing.T) {
	for _, tc := range []struct {
		name, tag       string
		canCheck, valid bool
	}{
		{"missing", "v2.0.0", true, true},
		{"same", "v1.0.0", true, false},
		{"older", "v0.9.0", true, false},
		{"preview", "v3.0.0", true, false},
		{"unmarked preview", "v3.0.0-rc.1", true, false},
		{"different release", "v2.0.0", true, false},
		{"changed repository", "v2.0.0", true, false},
		{"changed to prerelease", "v2.0.0", true, false},
		{"invalid digest", "v2.0.0", true, false},
		{"original digest error", "", false, false},
		{"network error", "", false, false},
		{"local update", "", false, false},
		{"foreign repository", "", false, false},
		{"unverified product", "", false, false},
		{"incompatible asset", "", false, false},
		{"preview not found", "", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := model.AppEntry{AppID: "Sip", DisplayName: "Sip", ExeName: "Sip.exe", PEProductName: "Sip", Version: "1.0.0", Source: model.SourceInfo{GitHubRepo: "joeseesun/sip"}}
			item := model.DiffItem{RemoteApp: &a, Status: model.DiffMissingOnLocal}
			row := InstallReviewItem{Channel: "github_release", Version: a.Version}
			switch tc.name {
			case "local update":
				item.LocalApp = &a
			case "foreign repository":
				a.Source.GitHubRepo = "wrong/sip"
			case "unverified product":
				a.PEProductName = "Helper"
			}
			checked := false
			latest := func(context.Context, string, string) (*netutil.GitHubRelease, error) {
				checked = true
				return &netutil.GitHubRelease{ID: 4, TagName: tc.tag, Prerelease: tc.name == "preview"}, nil
			}
			exact := func(_ context.Context, app model.AppEntry, version, token string, portableOnly bool) (installer.GitHubPackage, error) {
				if version == a.Version {
					err := installer.ErrGitHubVersionMissing
					switch tc.name {
					case "network error":
						err = context.DeadlineExceeded
					case "original digest error":
						err = errors.New("digest check failed")
					case "incompatible asset":
						err = installer.ErrNoCompatibleAsset
					case "preview not found":
						err = netutil.ErrGitHubReleaseNotFound
					}
					return installer.GitHubPackage{}, err
				}
				pkg := installer.GitHubPackage{ReleaseID: 4, Repository: app.Source.GitHubRepo, Version: version, Digest: strings.Repeat("a", 64)}
				switch tc.name {
				case "different release":
					pkg.ReleaseID++
				case "changed repository":
					pkg.Repository = "changed/sip"
				case "changed to prerelease":
					pkg.Prerelease = true
				case "invalid digest":
					return installer.GitHubPackage{}, errors.New("cannot verify digest")
				}
				return pkg, nil
			}
			pkg, err := reviewGitHubPackage(t.Context(), &row, item, "", exact, latest)
			if tc.canCheck != checked || (err == nil) != tc.valid {
				t.Fatalf("checked=%v: %v", checked, err)
			}
			if tc.valid {
				if row.Version != tc.tag || row.Alternative == "" || pkg.Version != row.Version {
					t.Fatal("changed version not presented for confirmation")
				}
			} else if row.Version != a.Version || row.Alternative != "" || pkg.Version != "" {
				t.Fatal("invalid fallback presented")
			}
		})
	}
}
