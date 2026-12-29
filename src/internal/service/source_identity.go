package service

import (
	"reflect"
	"slices"
	"strings"

	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/scanner"
)

// App IDs can change after rediscovery. Executable paths can be reused by
// unrelated products. Neither alone identifies the owner of a manual edit.
type overrideIdentity struct {
	Name      string `json:"name,omitempty"`
	Product   string `json:"product,omitempty"`
	Entry     string `json:"entry,omitempty"`
	Publisher string `json:"publisher,omitempty"`
	Signer    string `json:"signer,omitempty"`
	Family    string `json:"packageFamily,omitempty"`
}

func savedIdentity(app model.AppEntry) overrideIdentity {
	norm := func(s string) string { return strings.ToLower(strings.TrimSpace(s)) }
	// Manually enrolled entries from older builds stored a full certificate
	// subject. The scanner uses the signer's simple name.
	signer := scanner.SignerCommonName(app.SignerSubject)
	return overrideIdentity{
		Name:    scanner.CanonicalAppKey(app.DisplayName),
		Product: scanner.CanonicalAppKey(app.PEProductName),
		Entry:   norm(app.ExeName), Publisher: scanner.NormalizePublisherKey(app.Publisher),
		Signer: scanner.NormalizePublisherKey(signer), Family: norm(app.Source.MSIXFamily),
	}
}

func (old overrideIdentity) matches(app model.AppEntry) bool {
	now := savedIdentity(app)
	if old.Family != "" && old.Family != now.Family ||
		old.Publisher != "" && old.Publisher != now.Publisher ||
		old.Signer != "" && old.Signer != now.Signer ||
		old.Entry != "" && old.Entry != now.Entry ||
		old.Product != "" && now.Product != "" && old.Product != now.Product {
		return false
	}
	return old.Family != "" && old.Family == now.Family ||
		old.Product != "" && old.Product == now.Product ||
		old.Name != "" && old.Name == now.Name && (old.Product == "" || now.Product != "")
}

func overrideFor(app model.AppEntry, path string, overrides map[string]AppOverride) (AppOverride, bool) {
	byID, hasID := overrides[app.AppID]
	if path != "" {
		if byPath, ok := overrides["exe:"+path]; ok {
			if byPath.Identity != nil && byPath.Identity.matches(app) ||
				byPath.Identity == nil && hasID && reflect.DeepEqual(byPath, byID) {
				return byPath, true
			}
			return AppOverride{}, false
		}
	}
	if !hasID || byID.Identity != nil && !byID.Identity.matches(app) {
		return AppOverride{}, false
	}

	// Older builds also stored a copy under the scanner ID. Once a path
	// record exists for this product, the ID alone cannot identify a copy.
	for key, saved := range overrides {
		if !strings.HasPrefix(key, "exe:") {
			continue
		}
		if saved.Identity != nil && saved.Identity.matches(app) ||
			saved.Identity == nil && reflect.DeepEqual(saved, byID) {
			return AppOverride{}, false
		}
	}
	return byID, true
}

// Require independent evidence, even when a previous model suggested the
// same repository. Do not promote a registration website or a build module.
func independentlyKnownSource(app model.AppEntry) model.SourceInfo {
	if sourceIsManual(app.Source) || app.Source.MSIXFamily != "" || app.CustomLocked ||
		scanner.SourceReviewRequired(app) {
		return model.SourceInfo{}
	}
	src := app.Source
	switch src.ResolvedBy {
	case "app_updater_meta", "electron_meta":
		if src.GitHubRepo != "" && src.Kind == "github_release" {
			return src
		}
	case "winget_registration", "winget_catalog":
		if src.WingetID != "" && (slices.Contains(app.ExactSignals, "install_channel:winget") || slices.Contains(app.ExactSignals, "winget_catalog_match")) {
			return src
		}
	}
	candidate := app
	// Keep a registration website as evidence for the same product rules
	// used by the scanner. Dropping a conflicting site would let an AI
	// suggestion pass a check that the next scan would reject.
	if !metadataWebsiteOnly(src) || sourceIsUnconfirmedAI(src) {
		candidate.Source = model.SourceInfo{}
	}
	applyVerifiedSource(&candidate)
	scanner.ApplyProductCatalog(&candidate)
	if !hasSource(candidate.Source) || metadataWebsiteOnly(candidate.Source) {
		scanner.ApplyKnownOfficialSource(candidate, &candidate.Source)
	}
	if !sourceIsUnconfirmedAI(src) && !metadataWebsiteOnly(src) &&
		(src.GitHubRepo != "" && !strings.EqualFold(src.GitHubRepo, candidate.Source.GitHubRepo) ||
			src.WingetID != "" && !strings.EqualFold(src.WingetID, candidate.Source.WingetID)) {
		return model.SourceInfo{}
	}
	return candidate.Source
}
