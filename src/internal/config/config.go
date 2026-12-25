package config

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"github.com/appsync-project/appsync/internal/ai"
)

// AppConfig 本地运行配置（存在本机数据目录，绝不提交到 Git 同步仓库）
type AppConfig struct {
	WatcherPaused         bool            `json:"watcherPaused,omitempty"`
	MachineID             string          `json:"machineId"`
	MachineName           string          `json:"machineName"`
	SyncRepoURL           string          `json:"syncRepoUrl"`
	PortableDirs          []string        `json:"portableDirs"`
	ExtraDownloadDirs     []string        `json:"extraDownloadDirs"`     // 网盘下载/迅雷/IDM/微信接收等额外监控目录
	EnableCloudLinkClip   bool            `json:"enableCloudLinkClip"`   // 定向记忆剪贴板中的主流网盘链接+提取码（绝不存其他内容）
	MinimizeToTrayOnClose bool            `json:"minimizeToTrayOnClose"` // 点击窗口关闭按钮时隐藏至系统托盘继续后台监听
	ActiveAIProvider      ai.ProviderKind `json:"activeAiProvider"`
	APIPresetID           string          `json:"apiPresetId"`
	OpenAIBaseURL         string          `json:"openaiBaseUrl"`
	OpenAIModel           string          `json:"openaiModel"`
	CustomCLICmd          string          `json:"customCliCmd,omitempty"`
	CustomCLIArgs         string          `json:"customCliArgs,omitempty"`
	// EncryptedAPIKey / EncryptedGitHubToken 经 Windows DPAPI 加密后的 Base64，仅本机当前用户可解密
	EncryptedAPIKey      string `json:"encryptedApiKey,omitempty"`
	EncryptedGitHubToken string `json:"encryptedGitHubToken,omitempty"`
}

// PublicConfig 返回给前端展示的安全配置（不回传明文凭据）
type PublicConfig struct {
	MachineID             string          `json:"machineId"`
	MachineName           string          `json:"machineName"`
	SyncRepoURL           string          `json:"syncRepoUrl"`
	PortableDirs          []string        `json:"portableDirs"`
	ExtraDownloadDirs     []string        `json:"extraDownloadDirs"`
	EnableCloudLinkClip   bool            `json:"enableCloudLinkClip"`
	MinimizeToTrayOnClose bool            `json:"minimizeToTrayOnClose"`
	ActiveAIProvider      ai.ProviderKind `json:"activeAiProvider"`
	APIPresetID           string          `json:"apiPresetId"`
	OpenAIBaseURL         string          `json:"openaiBaseUrl"`
	OpenAIModel           string          `json:"openaiModel"`
	CustomCLICmd          string          `json:"customCliCmd"`
	CustomCLIArgs         string          `json:"customCliArgs"`
	HasAPIKey             bool            `json:"hasApiKey"`
	HasGitHubToken        bool            `json:"hasGitHubToken"`
	DataDir               string          `json:"dataDir"`
}

// SaveConfigRequest 前端提交的配置更新请求
type SaveConfigRequest struct {
	MachineName           string          `json:"machineName"`
	SyncRepoURL           string          `json:"syncRepoUrl"`
	PortableDirs          []string        `json:"portableDirs"`
	ExtraDownloadDirs     []string        `json:"extraDownloadDirs"`
	EnableCloudLinkClip   bool            `json:"enableCloudLinkClip"`
	MinimizeToTrayOnClose bool            `json:"minimizeToTrayOnClose"`
	ActiveAIProvider      ai.ProviderKind `json:"activeAiProvider"`
	APIPresetID           string          `json:"apiPresetId"`
	OpenAIBaseURL         string          `json:"openaiBaseUrl"`
	OpenAIModel           string          `json:"openaiModel"`
	CustomCLICmd          string          `json:"customCliCmd"`
	CustomCLIArgs         string          `json:"customCliArgs"`
	APIKey                string          `json:"apiKey,omitempty"`      // 留空则保持原值，填 "__CLEAR__" 则清除
	GitHubToken           string          `json:"githubToken,omitempty"` // 留空则保持原值，填 "__CLEAR__" 则清除
}

// Store 本地配置持久化
type Store struct {
	updateMu   sync.Mutex
	dataDir    string
	configPath string
}

// NewStore 初始化本地配置目录（优先保存在项目根目录 .localdata，保持自包含不越界）
func NewStore(dataDir string) (*Store, error) {
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, err
	}
	return &Store{
		dataDir:    dataDir,
		configPath: filepath.Join(dataDir, "config.json"),
	}, nil
}

func (s *Store) DataDir() string { return s.dataDir }

func (s *Store) SyncRepoDir() string {
	return filepath.Join(s.dataDir, "sync-repo")
}

func (s *Store) Load() (*AppConfig, error) {
	raw, err := os.ReadFile(s.configPath)
	if err != nil {
		if os.IsNotExist(err) {
			cfg := defaultConfig()
			if err := s.SaveRaw(cfg); err != nil {
				return nil, err
			}
			return cfg, nil
		}
		return nil, err
	}
	// 未明确选择时，网盘剪贴板记忆默认关闭。
	cfg := AppConfig{MinimizeToTrayOnClose: true}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return nil, fmt.Errorf("读取配置失败，原文件已保留: %w", err)
	}
	if cfg.MachineID == "" {
		cfg.MachineID = generateMachineID()
	}
	if cfg.MachineName == "" {
		cfg.MachineName, _ = os.Hostname()
	}
	return &cfg, nil
}

func (s *Store) SaveRaw(cfg *AppConfig) error {
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(s.dataDir, ".config-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err = tmp.Write(data); err == nil {
		err = tmp.Sync()
	}
	closeErr := tmp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(tmp.Name(), s.configPath)
}

func (s *Store) SetWatcherPaused(paused bool) error {
	s.updateMu.Lock()
	defer s.updateMu.Unlock()
	cfg, err := s.Load()
	if err != nil {
		return err
	}
	cfg.WatcherPaused = paused
	return s.SaveRaw(cfg)
}

func (s *Store) Update(req SaveConfigRequest) (*PublicConfig, error) {
	s.updateMu.Lock()
	defer s.updateMu.Unlock()
	cfg, err := s.Load()
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(req.MachineName) != "" {
		cfg.MachineName = strings.TrimSpace(req.MachineName)
	}
	cfg.SyncRepoURL = strings.TrimSpace(req.SyncRepoURL)
	cfg.PortableDirs = cleanDirs(req.PortableDirs)
	cfg.ExtraDownloadDirs = cleanDirs(req.ExtraDownloadDirs)
	cfg.EnableCloudLinkClip = req.EnableCloudLinkClip
	cfg.MinimizeToTrayOnClose = req.MinimizeToTrayOnClose
	if req.ActiveAIProvider != "" {
		cfg.ActiveAIProvider = req.ActiveAIProvider
	}
	cfg.APIPresetID = strings.TrimSpace(req.APIPresetID)
	cfg.OpenAIBaseURL = strings.TrimSpace(req.OpenAIBaseURL)
	cfg.OpenAIModel = strings.TrimSpace(req.OpenAIModel)
	cfg.CustomCLICmd = strings.TrimSpace(req.CustomCLICmd)
	cfg.CustomCLIArgs = strings.TrimSpace(req.CustomCLIArgs)

	if req.APIKey == "__CLEAR__" {
		cfg.EncryptedAPIKey = ""
	} else if strings.TrimSpace(req.APIKey) != "" {
		enc, err := dpapiEncrypt([]byte(strings.TrimSpace(req.APIKey)))
		if err != nil {
			return nil, err
		}
		cfg.EncryptedAPIKey = base64.StdEncoding.EncodeToString(enc)
	}

	if req.GitHubToken == "__CLEAR__" {
		cfg.EncryptedGitHubToken = ""
	} else if strings.TrimSpace(req.GitHubToken) != "" {
		enc, err := dpapiEncrypt([]byte(strings.TrimSpace(req.GitHubToken)))
		if err != nil {
			return nil, err
		}
		cfg.EncryptedGitHubToken = base64.StdEncoding.EncodeToString(enc)
	}

	if err := s.SaveRaw(cfg); err != nil {
		return nil, err
	}
	return s.ToPublic(cfg), nil
}

func (s *Store) DecryptAPIKey(cfg *AppConfig) string {
	if cfg == nil {
		return ""
	}
	return decryptBase64DPAPI(cfg.EncryptedAPIKey)
}

func (s *Store) DecryptGitHubToken(cfg *AppConfig) string {
	if cfg == nil {
		return ""
	}
	return decryptBase64DPAPI(cfg.EncryptedGitHubToken)
}

func decryptBase64DPAPI(encoded string) string {
	if encoded == "" {
		return ""
	}
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return ""
	}
	plain, err := dpapiDecrypt(raw)
	if err != nil {
		return ""
	}
	return string(plain)
}

func (s *Store) ToPublic(cfg *AppConfig) *PublicConfig {
	return &PublicConfig{
		MachineID:             cfg.MachineID,
		MachineName:           cfg.MachineName,
		SyncRepoURL:           cfg.SyncRepoURL,
		PortableDirs:          cfg.PortableDirs,
		ExtraDownloadDirs:     cfg.ExtraDownloadDirs,
		EnableCloudLinkClip:   cfg.EnableCloudLinkClip,
		MinimizeToTrayOnClose: cfg.MinimizeToTrayOnClose,
		ActiveAIProvider:      cfg.ActiveAIProvider,
		APIPresetID:           cfg.APIPresetID,
		OpenAIBaseURL:         cfg.OpenAIBaseURL,
		OpenAIModel:           cfg.OpenAIModel,
		CustomCLICmd:          cfg.CustomCLICmd,
		CustomCLIArgs:         cfg.CustomCLIArgs,
		HasAPIKey:             cfg.EncryptedAPIKey != "",
		HasGitHubToken:        cfg.EncryptedGitHubToken != "",
		DataDir:               s.dataDir,
	}
}

func defaultConfig() *AppConfig {
	host, _ := os.Hostname()
	if host == "" {
		if runtime.GOOS == "darwin" {
			host = "Mac"
		} else {
			host = "Windows-PC"
		}
	}
	dirs := []string{}
	if runtime.GOOS == "darwin" {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			userApps := filepath.Join(home, "Applications")
			if st, err := os.Stat(userApps); err == nil && st.IsDir() {
				dirs = append(dirs, userApps)
			}
		}
	} else {
		for _, cand := range []string{`E:\Software`, `D:\Software`, `D:\Tools`, `E:\Tools`} {
			if st, err := os.Stat(cand); err == nil && st.IsDir() {
				dirs = append(dirs, cand)
			}
		}
	}
	return &AppConfig{
		MachineID:             generateMachineID(),
		MachineName:           host,
		PortableDirs:          dirs,
		ExtraDownloadDirs:     []string{},
		EnableCloudLinkClip:   false,
		MinimizeToTrayOnClose: true,
		ActiveAIProvider:      ai.DetectBestLocalProvider(),
		APIPresetID:           "deepseek",
		OpenAIBaseURL:         "https://api.deepseek.com/v1",
		OpenAIModel:           "deepseek-chat",
	}
}

func generateMachineID() string {
	host, _ := os.Hostname()
	slug := strings.ToLower(strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' {
			return r
		}
		if r >= 'A' && r <= 'Z' {
			return r + 32
		}
		return '-'
	}, host))
	slug = strings.Trim(slug, "-")
	if slug == "" {
		slug = "win-pc"
	}
	sum := sha256.Sum256([]byte(host + "|" + os.Getenv("PROCESSOR_IDENTIFIER")))
	return slug + "-" + hex.EncodeToString(sum[:2])
}

func cleanDirs(dirs []string) []string {
	seen := make(map[string]bool)
	out := make([]string, 0, len(dirs))
	for _, d := range dirs {
		d = strings.TrimSpace(d)
		if d == "" {
			continue
		}
		low := strings.ToLower(d)
		if !seen[low] {
			seen[low] = true
			out = append(out, d)
		}
	}
	return out
}
