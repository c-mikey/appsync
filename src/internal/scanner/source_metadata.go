package scanner

import (
	"strings"

	"github.com/appsync-project/appsync/internal/model"
)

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
		updaterRepo = updater.GitHubRepo
		updaterHome = updater.HomepageURL
	}
	if strings.Contains(goModule, "/") {
		clues = append(clues, "go_buildinfo")
	}

	source.HomepageURL = firstNonEmpty(registryHome, electronHome, updaterHome)
	registryRepo := extractGitHubReleaseRepo(registryURL)
	switch {
	case electronRepo != "" && updaterRepo != "" && !strings.EqualFold(electronRepo, updaterRepo):
		clues = append(clues, "conflicting_updater_repositories")
	case electronRepo != "":
		source.GitHubRepo = electronRepo
		source.ResolvedBy = "electron_meta"
		exact = append(exact, "electron_github:"+electronRepo)
	case updaterRepo != "":
		source.GitHubRepo = updaterRepo
		source.ResolvedBy = "app_updater_meta"
		exact = append(exact, "app_updater_github:"+updaterRepo)
	case registryRepo != "":
		source.GitHubRepo = registryRepo
		source.ResolvedBy = "registry_url"
		exact = append(exact, "registry_release_url")
	}
	if source.GitHubRepo != "" {
		source.Kind = "github_release"
		source.Confidence = .95
		return source, exact, clues
	}

	switch {
	case registryHome != "":
		source.ResolvedBy = "registry_url"
		exact = append(exact, "registry_url")
	case electronHome != "":
		source.ResolvedBy = "electron_meta"
		exact = append(exact, "electron_homepage")
	case updaterHome != "":
		source.ResolvedBy = "app_updater_meta"
		exact = append(exact, "app_updater_homepage")
	}
	if source.HomepageURL != "" {
		source.Kind = "official_web"
		source.Confidence = .85
	}
	return source, exact, clues
}
