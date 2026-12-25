package netutil

import (
	"strings"
	"testing"
)

func TestGitHubAssetDigestValidation(t *testing.T) {
	want := strings.Repeat("ab", 32)
	asset := GitHubAsset{
		Name: "Sip.zip", BrowserDownloadURL: "https://github.com/example/app/releases/download/v1/Sip.zip",
		Digest: "sha256:" + strings.ToUpper(want),
	}
	release := &GitHubRelease{Assets: []GitHubAsset{asset}}
	if got, err := GitHubReleaseAssetSHA256(t.Context(), release, asset); err != nil || got != want {
		t.Fatalf("digest = %q, %v", got, err)
	}
	asset.Digest = "sha256:abc"
	if _, err := GitHubReleaseAssetSHA256(t.Context(), release, asset); err == nil {
		t.Fatal("accepted a truncated digest")
	}
	asset.Digest = "sha256:" + want
	asset.BrowserDownloadURL = "https://example.net/example/app/releases/download/v1/Sip.zip"
	if _, err := GitHubReleaseAssetSHA256(t.Context(), release, asset); err == nil {
		t.Fatal("accepted a non-GitHub release URL")
	}
	asset.BrowserDownloadURL = "https://github.com/example/app/releases/download/v1/Other.zip"
	if _, err := GitHubReleaseAssetSHA256(t.Context(), release, asset); err == nil {
		t.Fatal("accepted a digest for a URL belonging to another asset")
	}
}

func TestPublishedSHA256MatchesOnlyTheSelectedAsset(t *testing.T) {
	want := strings.Repeat("a", 64)
	other := strings.Repeat("b", 64)
	for _, test := range []struct {
		body, want string
		detached   bool
		conflict   bool
	}{
		{body: other + "  other.zip\n" + want + " *Sip.zip", want: want},
		{body: "SHA256 (Sip.zip) = " + want, want: want},
		{body: want, detached: true, want: want},
		{body: want, detached: false},
		{body: other + "  other.zip", detached: true},
		{body: want + "  Sip.zip\n" + other + "  Sip.zip", conflict: true},
	} {
		got, err := parsePublishedSHA256(test.body, "Sip.zip", test.detached)
		if (err != nil) != test.conflict || got != test.want {
			t.Fatalf("parse(%q) = %q, %v", test.body, got, err)
		}
	}
}
