package config

import (
	"crypto/rand"
	"encoding/base64"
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
	s.updateMu.Lock()
	defer s.updateMu.Unlock()
	return s.loadLocked()
}

func (s *Store) loadLocked() (*AppConfig, error) {
	raw, err := os.ReadFile(s.configPath)
	if err != nil {
		if os.IsNotExist(err) {
			cfg := defaultConfig()
			if err := s.saveLocked(cfg); err != nil {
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
	if strings.TrimSpace(cfg.MachineID) == "" {
		// Retain unknown fields when repairing a legacy file. A new ID must
		// survive a restart before it is advertised or paired with another PC.
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
			return nil, fmt.Errorf("配置文件内容无效，已保留原文件")
		}
		cfg.MachineID = generateMachineID()
		fields["machineId"], _ = json.Marshal(cfg.MachineID)
		if err := s.saveLocked(fields); err != nil {
			return nil, fmt.Errorf("无法保存本机标识: %w", err)
		}
	}
	if cfg.MachineName == "" {
		cfg.MachineName, _ = os.Hostname()
	}
	return &cfg, nil
}

func (s *Store) SaveRaw(cfg *AppConfig) error {
	s.updateMu.Lock()
	defer s.updateMu.Unlock()
	return s.saveLocked(cfg)
}

func (s *Store) saveLocked(value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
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
	cfg, err := s.loadLocked()
	if err != nil {
		return err
	}
	cfg.WatcherPaused = paused
	return s.saveLocked(cfg)
}

// AppendPortableDirectory modifies only this collection. An installation
// dialog must not overwrite changes made since it was opened, including keys.
func (s *Store) AppendPortableDirectory(dir, previousDefault string) (*PublicConfig, error) {
	s.updateMu.Lock()
	defer s.updateMu.Unlock()
	cfg, err := s.loadLocked()
	if err != nil {
		return nil, err
	}
	added, err := cleanDirs([]string{dir})
	if err != nil {
		return nil, err
	}
	if len(added) != 1 {
		return nil, fmt.Errorf("请选择本地文件夹")
	}
	chosen := added[0]
	if info, err := os.Stat(chosen); err != nil || !info.IsDir() {
		return nil, fmt.Errorf("所选文件夹不存在或无法访问")
	}
	roots := cfg.PortableDirs
	if len(roots) == 0 && previousDefault != "" {
		roots = []string{previousDefault}
	}
	for _, root := range roots {
		if filepath.Clean(root) == chosen || runtime.GOOS == "windows" && strings.EqualFold(filepath.Clean(root), chosen) {
			return s.ToPublic(cfg), nil
		}
	}
	cfg.PortableDirs = append(roots, chosen)
	if err := s.saveLocked(cfg); err != nil {
		return nil, err
	}
	return s.ToPublic(cfg), nil
}

func (s *Store) Update(req SaveConfigRequest) (*PublicConfig, error) {
	s.updateMu.Lock()
	defer s.updateMu.Unlock()
	cfg, err := s.loadLocked()
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(req.MachineName) != "" {
		cfg.MachineName = strings.TrimSpace(req.MachineName)
	}
	cfg.SyncRepoURL = strings.TrimSpace(req.SyncRepoURL)
	if cfg.PortableDirs, err = cleanDirs(req.PortableDirs); err != nil {
		return nil, fmt.Errorf("便携软件目录: %w", err)
	}
	if cfg.ExtraDownloadDirs, err = cleanDirs(req.ExtraDownloadDirs); err != nil {
		return nil, fmt.Errorf("下载监听目录: %w", err)
	}
	cfg.EnableCloudLinkClip = req.EnableCloudLinkClip
	cfg.MinimizeToTrayOnClose = req.MinimizeToTrayOnClose
	if req.ActiveAIProvider != "" {
		cfg.ActiveAIProvider = req.ActiveAIProvider
	}
	cfg.APIPresetID = strings.TrimSpace(req.APIPresetID)
	base := strings.TrimRight(strings.TrimSpace(req.OpenAIBaseURL), "/")
	if base != "" {
		if err := ai.ValidateAPIEndpoint(base); err != nil {
			return nil, err
		}
	}
	if cfg.EncryptedAPIKey != "" && strings.TrimSpace(req.APIKey) == "" &&
		base != strings.TrimRight(strings.TrimSpace(cfg.OpenAIBaseURL), "/") {
		return nil, fmt.Errorf("更换服务地址后，请重新填写 API 密钥或清除原密钥")
	}
	if base == "" && (cfg.EncryptedAPIKey != "" || strings.TrimSpace(req.APIKey) != "") && req.APIKey != "__CLEAR__" {
		return nil, fmt.Errorf("保存 API 密钥前，请先填写服务地址")
	}
	cfg.OpenAIBaseURL = base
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

	if err := s.saveLocked(cfg); err != nil {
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
		WatcherPaused:         true,
		EnableCloudLinkClip:   false,
		MinimizeToTrayOnClose: true,
		ActiveAIProvider:      ai.ProviderDisabled,
		APIPresetID:           "deepseek",
		OpenAIBaseURL:         "https://api.deepseek.com/v1",
		OpenAIModel:           "deepseek-chat",
	}
}

func generateMachineID() string {
	// Names and processor models commonly repeat on office PCs. Identity
	// belongs to this installation and survives renames and upgrades.
	return "pc-" + strings.ToLower(rand.Text())
}

func cleanDirs(dirs []string) ([]string, error) {
	seen := make(map[string]bool)
	out := make([]string, 0, len(dirs))
	for _, d := range dirs {
		d = strings.TrimSpace(d)
		if d == "" {
			continue
		}
		if !filepath.IsAbs(d) || strings.ContainsRune(d, '\x00') {
			return nil, fmt.Errorf("请选择完整路径，不能用相对路径")
		}
		d = filepath.Clean(d)
		if d == filepath.Dir(d) || (runtime.GOOS == "windows" && strings.HasPrefix(d, `\\`)) {
			return nil, fmt.Errorf("请选择本地磁盘中的具体文件夹")
		}
		if st, err := os.Stat(d); err == nil && !st.IsDir() {
			return nil, fmt.Errorf("请选择文件夹，不能选择文件")
		} else if err != nil && !os.IsNotExist(err) {
			return nil, fmt.Errorf("无法访问所选文件夹: %w", err)
		}
		low := d
		if runtime.GOOS == "windows" {
			low = strings.ToLower(d)
		}
		if !seen[low] {
			seen[low] = true
			out = append(out, d)
		}
	}
	return out, nil
}
