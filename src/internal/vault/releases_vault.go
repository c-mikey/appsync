package vault

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/netutil"
)

const DefaultVaultTag = "vault-binaries"

var githubRepoPath = regexp.MustCompile(`^([A-Za-z0-9_.-]+)/([A-Za-z0-9_.-]+)$`)

func ParseGitHubOwnerRepo(repoURL string) (string, string, error) {
	const invalid = "请提供有效的 GitHub 仓库地址，例如 https://github.com/用户名/仓库名.git"
	raw := strings.TrimSpace(repoURL)
	var path string
	if strings.HasPrefix(raw, "git@github.com:") {
		path = strings.TrimPrefix(raw, "git@github.com:")
	} else {
		u, err := url.Parse(raw)
		if err != nil || u.Host != "github.com" || u.RawQuery != "" || u.Fragment != "" {
			return "", "", errors.New(invalid)
		}
		if (u.Scheme == "https" && u.User == nil) || (u.Scheme == "ssh" && u.User != nil && u.User.String() == "git") {
			path = strings.Trim(u.EscapedPath(), "/")
		}
	}
	match := githubRepoPath.FindStringSubmatch(path)
	if len(match) == 0 {
		return "", "", errors.New(invalid)
	}
	owner, repo := match[1], strings.TrimSuffix(match[2], ".git")
	if strings.Trim(owner, ".") == "" || strings.Trim(repo, ".") == "" {
		return "", "", errors.New(invalid)
	}
	return owner, repo, nil
}

func PackageDirToZip(sourceDir, destZipPath string) (string, int64, error) {
	archive, err := PlanPortableArchive(sourceDir)
	if err != nil {
		return "", 0, err
	}
	return archive.SaveZIP(destZipPath)
}

// Summary describes only the files that actually passed the archive filter.
func (p *PortableArchive) Summary() (count int, bytes int64) {
	for _, file := range p.files {
		bytes += file.info.Size()
	}
	return len(p.files), bytes
}

// SaveZIP writes a previously reviewed file set. Newly added files must not
// be incorporated after the user has approved the backup.
func (archive *PortableArchive) SaveZIP(destZipPath string) (string, int64, error) {
	if err := os.MkdirAll(filepath.Dir(destZipPath), 0o700); err != nil {
		return "", 0, err
	}
	file, err := os.OpenFile(destZipPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", 0, err
	}
	h := sha256.New()
	writeErr := archive.WriteZIP(io.MultiWriter(file, h))
	info, statErr := file.Stat()
	closeErr := file.Close()
	if err := errors.Join(writeErr, statErr, closeErr); err != nil {
		_ = os.Remove(destZipPath)
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), info.Size(), nil
}

func vaultClient() *http.Client {
	client := *netutil.AttemptClients(15 * time.Minute)[0].Client
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &client
}

// VerifyPrivateGitHubRepository checks visibility through the authenticated GitHub API.
func VerifyPrivateGitHubRepository(ctx context.Context, repoURL, token string) error {
	if strings.TrimSpace(token) == "" {
		return errors.New("请在设置中填入有该私有仓库权限的 GitHub Token")
	}
	owner, repo, err := ParseGitHubOwnerRepo(repoURL)
	if err != nil {
		return err
	}
	return verifyPrivateRepository(ctx, vaultClient(), repositoryAPI(owner, repo), token)
}

func repositoryAPI(owner, repo string) string {
	return "https://api.github.com/repos/" + owner + "/" + repo
}

func verifyPrivateRepository(ctx context.Context, client *http.Client, endpoint, token string) error {
	resp, err := githubRequest(ctx, client, http.MethodGet, endpoint, token, "", nil, 0)
	if err != nil {
		return fmt.Errorf("无法验证 GitHub 仓库的可见性: %w", err)
	}
	defer resp.Body.Close()
	var result struct {
		Private    bool   `json:"private"`
		Visibility string `json:"visibility"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&result) != nil {
		return fmt.Errorf("无法验证 GitHub 仓库的可见性（HTTP %d），已停止备份", resp.StatusCode)
	}
	if !result.Private || result.Visibility != "private" {
		return errors.New("仅能备份到已验证的私有 GitHub 仓库")
	}
	return nil
}

// UploadAssetToGitHubVault uploads a new version without removing any previous backups.
func UploadAssetToGitHubVault(ctx context.Context, repoURL, token, localFilePath, assetName string) (*model.BackupAsset, error) {
	return uploadAsset(ctx, vaultClient(), repoURL, token, localFilePath, assetName)
}

func uploadAsset(ctx context.Context, client *http.Client, repoURL, token, localFilePath, assetName string) (*model.BackupAsset, error) {
	if strings.TrimSpace(token) == "" {
		return nil, errors.New("请在设置中填入有该私有仓库权限的 GitHub Token")
	}
	owner, repo, err := ParseGitHubOwnerRepo(repoURL)
	if err != nil {
		return nil, err
	}
	api := repositoryAPI(owner, repo)
	if err := verifyPrivateRepository(ctx, client, api, token); err != nil {
		return nil, err
	}
	file, err := os.Open(localFilePath)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > 1900*1024*1024 {
		return nil, errors.New("备份文件必须是小于 1.9 GB 的有效文件")
	}
	h := sha256.New()
	size, err := io.Copy(h, io.LimitReader(file, info.Size()+1))
	if err != nil || size != info.Size() {
		return nil, errors.New("计算备份校验值失败")
	}
	sum := hex.EncodeToString(h.Sum(nil))
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	releaseID, err := ensureVaultRelease(ctx, client, api, token)
	if err != nil {
		return nil, err
	}
	ext := filepath.Ext(assetName)
	stem := strings.TrimSuffix(filepath.Base(assetName), ext)
	name := stem + "-" + sum[:12] + "-" + strings.ToLower(rand.Text()[:8]) + ext
	uploadURL := fmt.Sprintf("https://uploads.github.com/repos/%s/%s/releases/%d/assets?name=%s", owner, repo, releaseID, url.QueryEscape(name))
	resp, err := githubRequest(ctx, client, http.MethodPost, uploadURL, token, "application/octet-stream", file, size)
	if err != nil {
		return nil, fmt.Errorf("上传私有备份失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		return nil, fmt.Errorf("GitHub 上传失败（HTTP %d），已保留以前的备份", resp.StatusCode)
	}

	var asset struct {
		ID     int64  `json:"id"`
		Name   string `json:"name"`
		Size   int64  `json:"size"`
		Digest string `json:"digest"`
		State  string `json:"state"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&asset) != nil ||
		asset.ID <= 0 || asset.Name != name || asset.Size != size || asset.State != "uploaded" ||
		!strings.EqualFold(asset.Digest, "sha256:"+sum) {
		return nil, errors.New("未能验证新备份的文件大小和 SHA-256，已保留以前的备份")
	}
	return &model.BackupAsset{
		ReleaseTag: DefaultVaultTag,
		AssetName:  name,
		AssetID:    asset.ID,
		APIURL:     fmt.Sprintf("%s/releases/assets/%d", api, asset.ID),
		SHA256:     sum,
		SizeBytes:  size,
		UploadedAt: model.NowRFC3339(),
	}, nil
}

func ensureVaultRelease(ctx context.Context, client *http.Client, api, token string) (int64, error) {
	url := api + "/releases/tags/" + DefaultVaultTag
	resp, err := githubRequest(ctx, client, http.MethodGet, url, token, "", nil, 0)
	if err != nil {
		return 0, err
	}
	if resp.StatusCode == http.StatusOK {
		return readReleaseID(resp)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		return 0, fmt.Errorf("无法读取私有备份 Release（HTTP %d）", resp.StatusCode)
	}
	body, _ := json.Marshal(map[string]any{
		"tag_name": DefaultVaultTag,
		"name":     "AppSync 私有软件备份",
		"body":     "存放用户主动备份的绿色软件程序文件。",
		"draft":    false,
	})
	resp, err = githubRequest(ctx, client, http.MethodPost, api+"/releases", token, "application/json", bytes.NewReader(body), int64(len(body)))
	if err != nil {
		return 0, err
	}
	if resp.StatusCode != http.StatusCreated {
		resp.Body.Close()
		return 0, fmt.Errorf("创建私有备份 Release 失败（HTTP %d）", resp.StatusCode)
	}
	return readReleaseID(resp)
}

func readReleaseID(resp *http.Response) (int64, error) {
	defer resp.Body.Close()
	var release struct {
		ID int64 `json:"id"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&release); err != nil || release.ID <= 0 {
		return 0, errors.New("GitHub 未返回有效的备份 Release")
	}
	return release.ID, nil
}

func githubRequest(ctx context.Context, client *http.Client, method, url, token, contentType string, body io.Reader, size int64) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, url, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "AppSync")
	if body != nil {
		req.ContentLength = size
		req.Header.Set("Content-Type", contentType)
	}
	return client.Do(req)
}
