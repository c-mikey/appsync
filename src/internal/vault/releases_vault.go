package vault

import (
	"archive/zip"
	"bytes"
	"context"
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

// ParseGitHubOwnerRepo 从用户配置的 GitHub 私有仓库 URL 提取 owner 与 repo
func ParseGitHubOwnerRepo(repoURL string) (string, string, error) {
	re := regexp.MustCompile(`(?i)github\.com[:/]([A-Za-z0-9_.-]+)/([A-Za-z0-9_.-]+)`)
	m := re.FindStringSubmatch(strings.TrimSpace(repoURL))
	if len(m) < 3 {
		return "", "", errors.New("当前同步仓库不是有效的 GitHub 仓库地址（格式如 https://github.com/用户名/仓库名.git）")
	}
	return m[1], strings.TrimSuffix(m[2], ".git"), nil
}

// PackageDirToZip 将绿色免安装软件目录打包为本地临时 ZIP 并计算 SHA-256（供私有 Release 兜底备份）
func PackageDirToZip(sourceDir, destZipPath string) (string, int64, error) {
	st, err := os.Stat(sourceDir)
	if err != nil || !st.IsDir() {
		return "", 0, fmt.Errorf("软件目录不存在: %s", sourceDir)
	}
	_ = os.MkdirAll(filepath.Dir(destZipPath), 0o755)
	f, err := os.Create(destZipPath)
	if err != nil {
		return "", 0, err
	}

	zw := zip.NewWriter(f)
	baseDir := filepath.Clean(sourceDir)
	walkErr := filepath.Walk(baseDir, func(path string, info os.FileInfo, err error) error {
		if err != nil || info == nil || info.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(baseDir, path)
		if err != nil {
			return nil
		}
		hdr, err := zip.FileInfoHeader(info)
		if err != nil {
			return nil
		}
		hdr.Name = filepath.ToSlash(rel)
		hdr.Method = zip.Deflate
		fw, err := zw.CreateHeader(hdr)
		if err != nil {
			return err
		}
		sf, err := os.Open(path)
		if err != nil {
			return nil
		}
		_, cpErr := io.Copy(fw, sf)
		sf.Close()
		return cpErr
	})
	closeErr := zw.Close()
	_ = f.Close()
	if walkErr != nil {
		return "", 0, walkErr
	}
	if closeErr != nil {
		return "", 0, closeErr
	}

	// 计算 SHA-256 与大小
	zf, err := os.Open(destZipPath)
	if err != nil {
		return "", 0, err
	}
	defer zf.Close()
	h := sha256.New()
	n, err := io.Copy(h, zf)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

// UploadAssetToGitHubVault 将本地打包好的 ZIP 或安装包上传到用户私有 GitHub 仓库的 vault-binaries Release（单文件 ≤ 2GB，不污染 Git 历史）
func UploadAssetToGitHubVault(ctx context.Context, repoURL, token, localFilePath, assetName string) (*model.BackupAsset, error) {
	if strings.TrimSpace(token) == "" {
		return nil, errors.New("请先在「设置」中填入 GitHub Personal Access Token（需私有仓库 repo 权限，仅本机 DPAPI 加密保存）")
	}
	owner, repo, err := ParseGitHubOwnerRepo(repoURL)
	if err != nil {
		return nil, err
	}
	st, err := os.Stat(localFilePath)
	if err != nil {
		return nil, err
	}
	if st.Size() > 1900*1024*1024 {
		return nil, errors.New("文件超过 GitHub Releases 单文件 2GB 上限，建议使用局域网配对直传")
	}

	client := netutil.AttemptClients(15 * time.Minute)[0].Client
	relID, existingAssets, err := ensureVaultRelease(ctx, client, owner, repo, token)
	if err != nil {
		return nil, err
	}

	// 若已有同名旧附件，先删除旧附件避免 422 冲突
	for _, a := range existingAssets {
		if strings.EqualFold(a.Name, assetName) {
			_ = deleteAsset(ctx, client, owner, repo, token, a.ID)
		}
	}

	// 计算 SHA-256
	fHash, err := os.Open(localFilePath)
	if err != nil {
		return nil, err
	}
	h := sha256.New()
	_, _ = io.Copy(h, fHash)
	fHash.Close()
	sumHex := hex.EncodeToString(h.Sum(nil))

	// 上传二进制附件
	fUp, err := os.Open(localFilePath)
	if err != nil {
		return nil, err
	}
	defer fUp.Close()

	uploadURL := fmt.Sprintf(
		"https://uploads.github.com/repos/%s/%s/releases/%d/assets?name=%s",
		owner, repo, relID, url.QueryEscape(assetName),
	)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, uploadURL, fUp)
	if err != nil {
		return nil, err
	}
	req.ContentLength = st.Size()
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("User-Agent", "AppSync-Windows/1.0")

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("上传私有兜底包失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("GitHub 上传返回 HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var uploaded struct {
		ID  int64  `json:"id"`
		URL string `json:"url"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&uploaded)

	return &model.BackupAsset{
		ReleaseTag: DefaultVaultTag,
		AssetName:  assetName,
		AssetID:    uploaded.ID,
		APIURL:     uploaded.URL,
		SHA256:     sumHex,
		SizeBytes:  st.Size(),
		UploadedAt: model.NowRFC3339(),
	}, nil
}

type releaseAsset struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

func ensureVaultRelease(ctx context.Context, client *http.Client, owner, repo, token string) (int64, []releaseAsset, error) {
	getURL := fmt.Sprintf("https://api.github.com/repos/%s/%s/releases/tags/%s", owner, repo, DefaultVaultTag)
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, getURL, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "AppSync-Windows/1.0")

	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		var rel struct {
			ID     int64          `json:"id"`
			Assets []releaseAsset `json:"assets"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&rel); err != nil {
			return 0, nil, err
		}
		return rel.ID, rel.Assets, nil
	}

	// 不存在则自动创建专用私有 Release（tag: vault-binaries）
	createBody, _ := json.Marshal(map[string]any{
		"tag_name": DefaultVaultTag,
		"name":     "AppSync 私有软件兜底包仓库（自动管理）",
		"body":     "存放用户主动备份的绿色免安装版/自定义安装包（单文件 ≤ 2GB，不占用 Git 历史体积）。",
		"draft":    false,
	})
	createURL := fmt.Sprintf("https://api.github.com/repos/%s/%s/releases", owner, repo)
	creq, _ := http.NewRequestWithContext(ctx, http.MethodPost, createURL, bytes.NewReader(createBody))
	creq.Header.Set("Authorization", "Bearer "+token)
	creq.Header.Set("Accept", "application/vnd.github+json")
	creq.Header.Set("Content-Type", "application/json")
	creq.Header.Set("User-Agent", "AppSync-Windows/1.0")

	cresp, err := client.Do(creq)
	if err != nil {
		return 0, nil, err
	}
	defer cresp.Body.Close()
	if cresp.StatusCode >= 400 {
		b, _ := io.ReadAll(io.LimitReader(cresp.Body, 512))
		return 0, nil, fmt.Errorf("创建私有兜底 Release 失败 HTTP %d: %s", cresp.StatusCode, strings.TrimSpace(string(b)))
	}
	var created struct {
		ID int64 `json:"id"`
	}
	_ = json.NewDecoder(cresp.Body).Decode(&created)
	return created.ID, nil, nil
}

func deleteAsset(ctx context.Context, client *http.Client, owner, repo, token string, assetID int64) error {
	delURL := fmt.Sprintf("https://api.github.com/repos/%s/%s/releases/assets/%d", owner, repo, assetID)
	req, _ := http.NewRequestWithContext(ctx, http.MethodDelete, delURL, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "AppSync-Windows/1.0")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	return nil
}
