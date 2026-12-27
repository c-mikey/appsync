package selfupdate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"runtime"
	"strings"

	"golang.org/x/mod/semver"
)

func normalizeVer(v string) string {
	v = strings.TrimSpace(v)
	if strings.HasPrefix(v, "v") || strings.HasPrefix(v, "V") {
		return v[1:]
	}
	return v
}

func validReleaseVersions(latest, current string) error {
	if !semver.IsValid("v"+latest) || !semver.IsValid("v"+current) {
		return errors.New("无法核对 AppSync 版本号，请稍后重新检查")
	}
	return nil
}

// CompareSemVer follows the same release and prerelease ordering on both OSes.
func CompareSemVer(a, b string) int {
	return semver.Compare("v"+normalizeVer(a), "v"+normalizeVer(b))
}

func releaseAssetName(tag string) string {
	if runtime.GOOS == "darwin" {
		return fmt.Sprintf("AppSync-%s-darwin-%s.zip", tag, runtime.GOARCH)
	}
	return fmt.Sprintf("AppSync-%s-windows-%s.exe", tag, runtime.GOARCH)
}

var errAssetPending = errors.New("新版本暂时缺少适用于本机的安装包或有效的 SHA-256 校验值，请稍后重新检查。")

func validateRelease(info SelfUpdateInfo) error {
	if !info.HasUpdate {
		return nil
	}
	digest, err := hex.DecodeString(info.ExpectedSHA256)
	if info.DownloadURL == "" || !strings.EqualFold(info.AssetName, releaseAssetName("v"+info.LatestVersion)) || err != nil || len(digest) != sha256.Size {
		return errAssetPending
	}
	return nil
}

func updating(stage string) bool {
	return stage == "downloading" || stage == "verifying" || stage == "applying" || stage == "restarting"
}

// A checksum file alone cannot establish that the fallback URL exists.
func checkAssetURL(ctx context.Context, client *http.Client, info SelfUpdateInfo) error {
	if err := validateRelease(info); err != nil || !info.HasUpdate {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, info.DownloadURL, nil)
	if err != nil {
		return err
	}
	response, err := client.Do(req)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusNotFound || response.ContentLength == 0 && response.StatusCode == http.StatusOK {
		return errAssetPending
	}
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("检查安装包失败，HTTP %d", response.StatusCode)
	}
	return nil
}
