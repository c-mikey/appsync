package scanner

import (
	"regexp"
	"strings"
	"testing"

	"github.com/appsync-project/appsync/internal/model"
)

func TestStoreListingsUseExactFamilyNotDisplayName(t *testing.T) {
	validID := regexp.MustCompile(`^[A-Z0-9]{12}$`)
	for family, id := range storeProductIDs {
		if !msixFamilyPattern.MatchString(family) || !validID.MatchString(id) || IsWindowsInboxFamily(family) {
			t.Fatalf("invalid Microsoft Store mapping: %q %q", family, id)
		}
	}
	for _, tc := range []struct{ family, target string }{
		{"OpenAI.Codex_2p2nqsd0c76g0", "9PLM9XGG6VKS"},
		{"OpenAI.ChatGPT-Desktop_2p2nqsd0c76g0", "9NT1R1C2HH7J"},
		{"OpenAI.Codex_abcdefgh12345", ""},
		{"Microsoft.WindowsCalculator_8wekyb3d8bbwe", ""},
		{"Microsoft.SkypeApp_kzf8qxf38zg5c", ""},
	} {
		a := model.AppEntry{InstallKind: model.InstallKindMSIX, AppID: "msix." + strings.ToLower(tc.family), DisplayName: "ChatGPT",
			Source: model.SourceInfo{Kind: "msix", MSIXFamily: tc.family, ResolvedBy: "msix"}}
		want := ""
		if tc.target != "" {
			want = "ms-windows-store://pdp/?ProductId=" + tc.target
		}
		if got := StoreListingURI(a); got != want {
			t.Errorf("family %q: got %q want %q", tc.family, got, want)
		}
	}
}

func TestStoreFallbackRequiresStoreSignatureAndRejectsForeignFields(t *testing.T) {
	const family = "Example.Editor_abcdefgh12345"
	app := model.AppEntry{AppID: "msix.example.editor_abcdefgh12345", InstallKind: model.InstallKindMSIX,
		Source: model.SourceInfo{Kind: "msix", MSIXFamily: family, ResolvedBy: "msix"}}
	if StoreListingURI(app) != "" {
		t.Fatal("side-loaded package received a Store link")
	}
	app.ExactSignals = []string{"package_signature:store"}
	if got := StoreListingURI(app); got != "ms-windows-store://pdp/?PFN="+family {
		t.Fatal(got)
	}
	for _, edit := range []func(*model.AppEntry){
		func(a *model.AppEntry) { a.AppID = "msix.other_abcdefgh12345" },
		func(a *model.AppEntry) { a.Source.MSIXFamily += "&mode=mini" },
		func(a *model.AppEntry) { a.Source.HomepageURL = "https://example.org/" },
		func(a *model.AppEntry) { a.Source.GitHubRepo = "example/another" },
		func(a *model.AppEntry) { a.Source.ResolvedBy = "ai" },
		func(a *model.AppEntry) { a.CustomLocked = true },
		func(a *model.AppEntry) { a.InstallKind = model.InstallKindPortable },
		func(a *model.AppEntry) { a.Source.Kind = "app_store" },
	} {
		a := app
		edit(&a)
		if got := StoreListingURI(a); got != "" {
			t.Fatalf("unconfirmed product opened: %s", got)
		}
	}
}
