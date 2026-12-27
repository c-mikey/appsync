package scanner

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestMetadataPrefersAnExplicitUpdaterRepositoryOverTheRegistrationWebsite(t *testing.T) {
	electron := &ElectronPedigree{Provider: "github", Owner: "vendor", Repo: "editor", Homepage: "https://editor.example.com/"}
	source, exact, clues := sourceFromLocalMetadata(electron, nil, "https://unrelated.example.org/", "")
	if source.Kind != "github_release" || source.GitHubRepo != "vendor/editor" || source.HomepageURL != electron.Homepage ||
		!slices.Equal(exact, []string{"electron_github:vendor/editor"}) || len(clues) != 0 {
		t.Fatalf("unconfirmed website was paired with the updater or erased its evidence: %+v %v %v", source, exact, clues)
	}
	source, exact, clues = sourceFromLocalMetadata(nil, nil, "https://github.com/vendor/editor/releases/download/v1.0/Editor.exe", "")
	if source.Kind != MetadataWebsiteKind || source.HomepageURL != "https://github.com/vendor/editor/releases" || source.GitHubRepo != "" ||
		len(exact) != 0 || !slices.Equal(clues, []string{"registry_url"}) {
		t.Fatalf("the registration's release link acquired download authority: %+v %v %v", source, exact, clues)
	}
}

func TestConflictingUpdaterClaimsRemainUnresolved(t *testing.T) {
	for _, tc := range []struct{ name, body, extra string }{
		{name: "ordered Tauri endpoints", body: `{"endpoints":["https://github.com/vendor/editor/releases/latest/download/latest.json","https://github.com/another/editor/releases/latest/download/latest.json"]}`},
		{name: "NSH channels",
			body: `{"github":"vendor/editor","channels":{"stable":"https://github.com/vendor/editor/releases/latest/download/latest.json","beta":"https://github.com/another/editor/releases/latest/download/latest.json"}}`},
		{name: "different metadata files", body: `{"github":"vendor/editor"}`, extra: `{"github":"another/editor"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "updater.json"), []byte(tc.body), 0o600); err != nil {
				t.Fatal(err)
			}
			if tc.extra != "" {
				if err := os.WriteFile(filepath.Join(dir, "app-update.json"), []byte(tc.extra), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			updater := DetectAppUpdaterPedigree(filepath.Join(dir, "Editor.exe"))
			if updater == nil || !updater.ConflictingRepoClaims || updater.GitHubRepo != "" {
				t.Fatalf("conflicting reports yielded an installer repository: %+v", updater)
			}
			source, exact, clues := sourceFromLocalMetadata(nil, updater, "", "")
			if source.Kind != "unknown" || len(exact) != 0 || !slices.Contains(clues, "conflicting_updater_repositories") {
				t.Fatalf("conflicting updater claims were lost or considered exact: %+v %v %v", source, exact, clues)
			}
		})
	}
}

func TestElectronReadsOnePublicProvider(t *testing.T) {
	for _, tc := range []struct {
		body string
		want string
	}{
		{"provider: github\nowner: 'Vendor' # owner\nrepo: \"App\" # editor", "Vendor/App"},
		{"provider: generic\nurl: https://github.com/vendor/app/releases/download/stable/latest.yml", "vendor/app"},
		{"provider: github\nowner: vendor\nrepo: app\nhost: github.acme.internal", ""},
		{"provider: github\nowner: vendor\nrepo: app\nprivate: true", ""},
		{"provider: github\nowner: vendor\nrepo: app\ntoken: test-only", ""},
		{"provider: github\nowner: vendor\nrepo: app\nrepo: app-beta", ""},
		{"provider: github\nowner: vendor\nrepo: app\n---\nrepo: other", ""},
		{"provider: github\nowner: vendor\nnested:\n  repo: app", ""},
		{"provider: github\nowner: vendor\nrepo: app\nurl: https://github.com/other/app/releases", ""},
		{"provider: s3\nurl: https://github.com/vendor/app/releases", ""},
	} {
		ep := parseElectronUpdater([]byte(tc.body))
		if got := ep.GitHubRepo(); got != tc.want {
			t.Fatalf("got %q, expected %q from %q", got, tc.want, tc.body)
		}
		if ep.Restricted {
			s, exact, _ := sourceFromLocalMetadata(&ep, &AppUpdaterPedigree{GitHubRepo: "vendor/other"}, "https://vendor.example.com", "")
			if s.ResolvedBy != "review_required" || s.GitHubRepo != "" || s.HomepageURL != "" || len(exact) != 0 {
				t.Fatalf("restricted source acquired another download: %+v", s)
			}
		}
	}
}

func TestMetadataBoundAndNoPartialRepository(t *testing.T) {
	root := t.TempDir()
	resources := filepath.Join(root, "resources")
	if err := os.MkdirAll(resources, 0700); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(resources, "app-update.yml")
	prefix := "provider: github\nowner: vendor\nrepo: app\n#"
	body := prefix + strings.Repeat("a", (256<<10)-len(prefix))
	for _, d := range []string{body, body + "x"} {
		if err := os.WriteFile(p, []byte(d), 0600); err != nil {
			t.Fatal(err)
		}
		ep := DetectElectronPedigree(filepath.Join(root, "Editor.exe"))
		if (ep.GitHubRepo() == "vendor/app") != (len(d) == 256<<10) {
			t.Fatalf("read invalid metadata prefix at %d bytes", len(d))
		}
	}
	if _, err := readSourceMetadata(resources, 4096); err == nil {
		t.Fatal("directory accepted as metadata")
	}
}
