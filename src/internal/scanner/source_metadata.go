package scanner

import (
	"slices"
	"strings"

	"github.com/appsync-project/appsync/internal/model"
)

// MetadataWebsiteKind identifies a website reported by the installation or
// application metadata that has not been corroborated as a product source.
const MetadataWebsiteKind = "metadata_web"

// SourceReviewRequired keeps a local conflict from becoming an automatic
// download after the raw evidence has been removed from a shared snapshot.
// A user confirmation or an independent package registration can stand alone.
func SourceReviewRequired(app model.AppEntry) bool {
	switch strings.ToLower(strings.TrimSpace(app.Source.ResolvedBy)) {
	case "manual_user", "manual", "winget_registration", "msix", "homebrew_cask", "mas_receipt":
		return false
	case "review_required":
		return true
	}
	return slices.Contains(app.ClueSignals, "conflicting_updater_repositories") ||
		slices.Contains(app.ClueSignals, "restricted_updater")
}

func sourceFromLocalMetadata(electron *ElectronPedigree, updater *AppUpdaterPedigree, registryURL, goModule string) (model.SourceInfo, []string, []string) {
	source := model.SourceInfo{Kind: "unknown"}
	var exact, clues []string

	registryHome := metadataHomepage(registryURL)
	var electronHome, electronRepo, updaterHome, updaterRepo string
	if electron != nil {
		electronRepo = electron.GitHubRepo()
		electronHome = metadataHomepage(electron.Homepage)
		if electronRepo == "" && extractGitHubRepoFromURL(electron.Repository) != "" {
			clues = append(clues, "electron_repository")
		}
		if electronRepo == "" && publicMetadataURL(electron.URL) != nil {
			clues = append(clues, "electron_update_feed")
		}
	}
	if updater != nil {
		updaterRepo = validGitHubRepo(updater.GitHubRepo)
		updaterHome = metadataHomepage(updater.HomepageURL)
	}
	if strings.Contains(goModule, "/") {
		clues = append(clues, "go_buildinfo")
	}

	registryRepo := extractGitHubReleaseRepo(registryURL)
	if registryRepo != "" {
		// URLInfoAbout identifies a page the installer reported. An asset URL
		// does not establish the updater's release repository.
		registryHome = "https://github.com/" + registryRepo + "/releases"
	}
	switch {
	case electron != nil && electron.Restricted:
		source.ResolvedBy = "review_required"
		return source, nil, append(clues, "restricted_updater")
	case (updater != nil && updater.ConflictingRepoClaims) || (electronRepo != "" && updaterRepo != "" && !strings.EqualFold(electronRepo, updaterRepo)):
		source.ResolvedBy = "review_required"
		return source, nil, append(clues, "conflicting_updater_repositories")
	case electronRepo != "":
		source.GitHubRepo = electronRepo
		source.HomepageURL = electronHome
		source.ResolvedBy = "electron_meta"
		exact = append(exact, "electron_github:"+electronRepo)
	case updaterRepo != "":
		source.GitHubRepo = updaterRepo
		source.HomepageURL = updaterHome
		source.ResolvedBy = "app_updater_meta"
		exact = append(exact, "app_updater_github:"+updaterRepo)
	}
	if source.GitHubRepo != "" {
		source.Kind = "github_release"
		source.Confidence = .95
		return source, exact, clues
	}

	switch {
	case registryHome != "":
		source.HomepageURL, source.ResolvedBy = registryHome, "registry_url"
		clues = append(clues, "registry_url")
	case electronHome != "":
		source.HomepageURL, source.ResolvedBy = electronHome, "electron_meta"
		clues = append(clues, "electron_homepage")
	case updaterHome != "":
		source.HomepageURL, source.ResolvedBy = updaterHome, "app_updater_meta"
		clues = append(clues, "app_updater_homepage")
	}
	if source.HomepageURL != "" {
		source.Kind = MetadataWebsiteKind
	}
	return source, exact, clues
}

// NormalizeLegacyWebsiteSource updates older snapshots which described a
// metadata-only website as an official source. Package and updater identities
// retain their own evidence. This also covers repositories read solely from
// the old URLInfoAbout field.
func NormalizeLegacyWebsiteSource(app *model.AppEntry) {
	src := &app.Source
	if app.CustomLocked || src.WingetID != "" || src.MSIXFamily != "" || src.ShareCode != "" || src.Kind == "cloud_share" {
		return
	}
	provenance := strings.ToLower(strings.TrimSpace(src.ResolvedBy))
	if src.GitHubRepo != "" {
		if provenance != "registry_url" {
			return
		}
		if repo := validGitHubRepo(src.GitHubRepo); repo != "" && src.HomepageURL == "" && src.DownloadPageURL == "" {
			src.HomepageURL = "https://github.com/" + repo + "/releases"
		}
		src.GitHubRepo = ""
		if src.HomepageURL == "" && src.DownloadPageURL == "" {
			src.Kind, src.Confidence = "unknown", 0
			app.SourceStatus, app.PedigreeTier = model.SourceUnresolved, model.Tier3Unknown
		}
	}
	if src.HomepageURL == "" && src.DownloadPageURL == "" {
		return
	}
	if isWebsiteMetadataProvenance(provenance) {
		src.Kind, src.Confidence, src.ResolvedBy = MetadataWebsiteKind, 0, provenance
		app.SourceStatus, app.PedigreeTier = model.SourceNeedsAI, model.Tier2Clues
	}
}

func isWebsiteMetadataProvenance(value string) bool {
	switch value {
	case "registry_url", "electron_meta", "app_updater_meta", "go_buildinfo", "zone_id":
		return true
	}
	return false
}
