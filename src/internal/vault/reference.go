package vault

import (
	"crypto/sha256"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/netutil"
)

var backupAddress = regexp.MustCompile(`(?i)^https://api\.github\.com/repos/([a-z0-9_.-]+)/([a-z0-9_.-]+)/releases/assets/([1-9][0-9]*)$`)

func referenceKey(endpoint, digest string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(strings.ToLower(endpoint)+"\n"+digest)))
}

// SharedReference strips the repository path and the local backup name.
// On the receiving PC only its own configured repository can supply the URL.
// This fingerprint is for matching, not a credential or proof of authenticity.
func SharedReference(a *model.BackupAsset) *model.BackupAsset {
	if a == nil || a.AssetID <= 0 || a.SizeBytes <= 0 || a.SizeBytes > 1900*1024*1024 ||
		a.ReleaseTag != DefaultVaultTag || a.Version == "" {
		return nil
	}
	digest := netutil.SHA256Hex(a.SHA256)
	if digest == "" {
		return nil
	}
	key := netutil.SHA256Hex(a.RepositoryKey)
	if a.APIURL != "" {
		parts := backupAddress.FindStringSubmatch(a.APIURL)
		if parts == nil || strings.Trim(parts[1], ".") == "" || strings.Trim(parts[2], ".") == "" || parts[3] != fmt.Sprint(a.AssetID) ||
			!filepath.IsLocal(a.AssetName) || filepath.Base(a.AssetName) != a.AssetName || strings.ContainsAny(a.AssetName, "/\\:") ||
			!strings.EqualFold(filepath.Ext(a.AssetName), ".zip") {
			return nil
		}
		key = referenceKey(a.APIURL, digest)
	}
	if key == "" {
		return nil
	}
	return &model.BackupAsset{RepositoryKey: key, Version: a.Version, ReleaseTag: DefaultVaultTag, AssetID: a.AssetID, SHA256: digest, SizeBytes: a.SizeBytes}
}

// ResolveReference derives the download address locally and never accepts an
// arbitrary URL, filename or credential scope supplied by another device.
func ResolveReference(ref *model.BackupAsset, repoURL string) *model.BackupAsset {
	asset := SharedReference(ref)
	owner, repo, err := ParseGitHubOwnerRepo(repoURL)
	if asset == nil || err != nil {
		return nil
	}
	endpoint := fmt.Sprintf("%s/releases/assets/%d", repositoryAPI(owner, repo), asset.AssetID)
	if asset.RepositoryKey != referenceKey(endpoint, asset.SHA256) {
		return nil
	}
	asset.APIURL = endpoint
	asset.AssetName = fmt.Sprintf("appsync-%d.zip", asset.AssetID)
	return asset
}
