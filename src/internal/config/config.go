package config

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"github.com/appsync-project/appsync/internal/ai"
)

// AppConfig 本地运行配置（存在本机数据目录，绝不提交到 Git 同步仓库）
type AppConfig struct {
	MachineID           string          `json:"machineId"`
	MachineName         string          `json:"machineName"`
	SyncRepoURL         string          `json:"syncRepoUrl"`
	PortableDirs        []string        `json:"portableDirs"`
	ExtraDownloadDirs     []string        `json:"extraDownloadDirs"`     // 网盘下载/迅雷/IDM/微信接收等额外监控目录
	EnableCloudLinkClip   bool            `json:"enableCloudLinkClip"`   // 定向记忆剪贴板中的主流网盘链接+提取码（绝不存其他内容）
	MinimizeToTrayOnClose bool            `json:"minimizeToTrayOnClose"` // 点击窗口关闭按钮时隐藏至系统托盘继续后台监听
	ActiveAIProvider    ai.ProviderKind `json:"activeAiProvider"`
	APIPresetID         string          `json:"apiPresetId"`
	OpenAIBaseURL       string          `json:"openaiBaseUrl"`
	OpenAIModel         string          `json:"openaiModel"`
	CustomCLICmd        string          `json:"customCliCmd,omitempty"`
	CustomCLIArgs       string          `json:"customCliArgs,omitempty"`
	// EncryptedAPIKey / EncryptedGitHubToken 经 Windows DPAPI 加密后的 Base64，仅本机当前用户可解密
	EncryptedAPIKey      string `json:"encryptedApiKey,omitempty"`
	EncryptedGitHubToken string `json:"encryptedGitHubToken,omitempty"`
}

// PublicConfig 返回给前端展示的安全配置（不回传明文凭据）
type PublicConfig struct {
	MachineID           string          `json:"machineId"`
	MachineName         string          `json:"machineName"`
	SyncRepoURL         string          `json:"syncRepoUrl"`
	PortableDirs        []string        `json:"portableDirs"`
	ExtraDownloadDirs     []string        `json:"extraDownloadDirs"`
	EnableCloudLinkClip   bool            `json:"enableCloudLinkClip"`
	MinimizeToTrayOnClose bool            `json:"minimizeToTrayOnClose"`
	ActiveAIProvider    ai.ProviderKind `json:"activeAiProvider"`
	APIPresetID         string          `json:"apiPresetId"`
	OpenAIBaseURL       string          `json:"openaiBaseUrl"`
	OpenAIModel         string          `json:"openaiModel"`
	CustomCLICmd        string          `json:"customCliCmd"`
	CustomCLIArgs       string          `json:"customCliArgs"`
	HasAPIKey           bool            `json:"hasApiKey"`
	HasGitHubToken      bool            `json:"hasGitHubToken"`
	DataDir             string          `json:"dataDir"`
}

// SaveConfigRequest 前端提交的配置更新请求
type SaveConfigRequest struct {
	MachineName         string          `json:"machineName"`
	SyncRepoURL         string          `json:"syncRepoUrl"`
	PortableDirs        []string        `json:"portableDirs"`
	ExtraDownloadDirs     []string        `json:"extraDownloadDirs"`
	EnableCloudLinkClip   bool            `json:"enableCloudLinkClip"`
	MinimizeToTrayOnClose bool            `json:"minimizeToTrayOnClose"`
	ActiveAIProvider    ai.ProviderKind `json:"activeAiProvider"`
	APIPresetID         string          `json:"apiPresetId"`
	OpenAIBaseURL       string          `json:"openaiBaseUrl"`
	OpenAIModel         string          `json:"openaiModel"`
	CustomCLICmd        string          `json:"customCliCmd"`
	CustomCLIArgs       string          `json:"customCliArgs"`
	APIKey              string          `json:"apiKey,omitempty"`      // 留空则保持原值，填 "__CLEAR__" 则清除
	GitHubToken         string          `json:"githubToken,omitempty"` // 留空则保持原值，填 "__CLEAR__" 则清除
}

// Store 本地配置持久化
type Store struct {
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
			_ = s.SaveRaw(cfg)
			return cfg, nil
		}
		return nil, err
	}
	// 预填新版本默认开关：老版本 config.json 中缺失 minimizeToTrayOnClose / enableCloudLinkClip 字段时默认开启，
	// 若用户曾显式关闭并保存为 false，Unmarshal 会正确覆盖为 false。
	cfg := AppConfig{
		EnableCloudLinkClip:   true,
		MinimizeToTrayOnClose: true,
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return defaultConfig(), nil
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
	return os.WriteFile(s.configPath, data, 0o600)
}

func (s *Store) Update(req SaveConfigRequest) (*PublicConfig, error) {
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
		MachineID:           cfg.MachineID,
		MachineName:         cfg.MachineName,
		SyncRepoURL:         cfg.SyncRepoURL,
		PortableDirs:        cfg.PortableDirs,
		ExtraDownloadDirs:     cfg.ExtraDownloadDirs,
		EnableCloudLinkClip:   cfg.EnableCloudLinkClip,
		MinimizeToTrayOnClose: cfg.MinimizeToTrayOnClose,
		ActiveAIProvider:    cfg.ActiveAIProvider,
		APIPresetID:         cfg.APIPresetID,
		OpenAIBaseURL:       cfg.OpenAIBaseURL,
		OpenAIModel:         cfg.OpenAIModel,
		CustomCLICmd:        cfg.CustomCLICmd,
		CustomCLIArgs:       cfg.CustomCLIArgs,
		HasAPIKey:           cfg.EncryptedAPIKey != "",
		HasGitHubToken:      cfg.EncryptedGitHubToken != "",
		DataDir:             s.dataDir,
	}
}

func defaultConfig() *AppConfig {
	host, _ := os.Hostname()
	if host == "" {
		host = "Windows-PC"
	}
	dirs := []string{}
	for _, cand := range []string{`E:\Software`, `D:\Software`, `D:\Tools`, `E:\Tools`} {
		if st, err := os.Stat(cand); err == nil && st.IsDir() {
			dirs = append(dirs, cand)
		}
	}
	return &AppConfig{
		MachineID:           generateMachineID(),
		MachineName:         host,
		PortableDirs:        dirs,
		ExtraDownloadDirs:     []string{},
		EnableCloudLinkClip:   true,
		MinimizeToTrayOnClose: true,
		ActiveAIProvider:    ai.DetectBestLocalProvider(),
		APIPresetID:         "deepseek",
		OpenAIBaseURL:       "https://api.deepseek.com/v1",
		OpenAIModel:         "deepseek-chat",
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

// --- Windows DPAPI 加密/解密（零外部依赖） ---

var (
	dllCrypt32       = syscall.NewLazyDLL("crypt32.dll")
	dllKernel32      = syscall.NewLazyDLL("kernel32.dll")
	procCryptProtect = dllCrypt32.NewProc("CryptProtectData")
	procCryptUnprot  = dllCrypt32.NewProc("CryptUnprotectData")
	procLocalFree    = dllKernel32.NewProc("LocalFree")
)

type dataBlob struct {
	cbData uint32
	pbData *byte
}

func newBlob(d []byte) *dataBlob {
	if len(d) == 0 {
		return &dataBlob{}
	}
	return &dataBlob{
		pbData: &d[0],
		cbData: uint32(len(d)),
	}
}

func (b *dataBlob) toByteArray() []byte {
	d := make([]byte, b.cbData)
	copy(d, unsafe.Slice(b.pbData, b.cbData))
	return d
}

func dpapiEncrypt(data []byte) ([]byte, error) {
	var outBlob dataBlob
	r, _, err := procCryptProtect.Call(
		uintptr(unsafe.Pointer(newBlob(data))),
		0, 0, 0, 0, 0,
		uintptr(unsafe.Pointer(&outBlob)),
	)
	if r == 0 {
		return nil, err
	}
	defer procLocalFree.Call(uintptr(unsafe.Pointer(outBlob.pbData)))
	return outBlob.toByteArray(), nil
}

func dpapiDecrypt(data []byte) ([]byte, error) {
	var outBlob dataBlob
	r, _, err := procCryptUnprot.Call(
		uintptr(unsafe.Pointer(newBlob(data))),
		0, 0, 0, 0, 0,
		uintptr(unsafe.Pointer(&outBlob)),
	)
	if r == 0 {
		return nil, err
	}
	defer procLocalFree.Call(uintptr(unsafe.Pointer(outBlob.pbData)))
	return outBlob.toByteArray(), nil
}
