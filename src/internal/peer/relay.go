package peer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/netutil"
)

const DefaultPublicRelayURL = "https://ntfy.sh"

// PublishManifestToPublicRelay 兼容旧接口：仅发布纯清单到主频道
func PublishManifestToPublicRelay(ctx context.Context, relayBaseURL, pairCode string, manifest model.MachineManifest) error {
	return PublishBundleToPublicRelay(ctx, relayBaseURL, pairCode, PeerBundle{Manifest: manifest})
}

// FetchManifestFromPublicRelay 兼容旧接口：拉取并解密纯清单
func FetchManifestFromPublicRelay(ctx context.Context, relayBaseURL, pairCode string) (*model.MachineManifest, error) {
	bundle, err := FetchBundleFromPublicRelay(ctx, relayBaseURL, pairCode)
	if err != nil {
		return nil, err
	}
	return &bundle.Manifest, nil
}

// PublishBundleToPublicRelay 将「软件清单 + 真实图标」用配对码端到端 AES-256-GCM 加密后发布到主频道
func PublishBundleToPublicRelay(ctx context.Context, relayBaseURL, pairCode string, bundle PeerBundle) error {
	return publishBundleToTopic(ctx, relayBaseURL, DeriveRelayTopic(pairCode), pairCode, bundle)
}

// FetchBundleFromPublicRelay 从主频道拉取并解密对方电脑的「软件清单 + 真实图标」
func FetchBundleFromPublicRelay(ctx context.Context, relayBaseURL, pairCode string) (*PeerBundle, error) {
	return fetchBundleFromTopic(ctx, relayBaseURL, DeriveRelayTopic(pairCode), pairCode)
}

// PublishReplyBundleToPublicRelay 加入方输入配对码后，反向把本机的「软件清单 + 真实图标」加密回传给生成方
func PublishReplyBundleToPublicRelay(ctx context.Context, relayBaseURL, pairCode string, bundle PeerBundle) error {
	return publishBundleToTopic(ctx, relayBaseURL, DeriveRelayReplyTopic(pairCode), pairCode, bundle)
}

// FetchReplyBundleFromPublicRelay 生成方后台轮询回传频道，一旦另一台电脑输入配对码即可自动完成双向连接
func FetchReplyBundleFromPublicRelay(ctx context.Context, relayBaseURL, pairCode string) (*PeerBundle, error) {
	return fetchBundleFromTopic(ctx, relayBaseURL, DeriveRelayReplyTopic(pairCode), pairCode)
}

func publishBundleToTopic(ctx context.Context, relayBaseURL, topic, pairCode string, bundle PeerBundle) error {
	relayBaseURL = strings.TrimRight(strings.TrimSpace(relayBaseURL), "/")
	if relayBaseURL == "" {
		relayBaseURL = DefaultPublicRelayURL
	}
	rawJSON, err := MarshalPeerBundle(bundle.Manifest, bundle.Icons)
	if err != nil {
		return err
	}
	ciphertext, err := EncryptPayload(pairCode, rawJSON)
	if err != nil {
		return err
	}

	endpoint := relayBaseURL + "/" + topic

	cctx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	resp, err := netutil.DoWithFallback(cctx, 35*time.Second, func(rctx context.Context) (*http.Request, error) {
		req, rErr := http.NewRequestWithContext(rctx, http.MethodPost, endpoint, bytes.NewBufferString(ciphertext))
		if rErr != nil {
			return nil, rErr
		}
		req.Header.Set("Title", "appsync-e2ee")
		req.Header.Set("Cache", "yes")
		// ntfy.sh 对超过 4KB 的消息体会自动转为附件保存，显式声明安全文件名确保兼容性
		if len(ciphertext) > 3800 {
			req.Header.Set("Filename", "appsync-bundle.txt")
		}
		return req, nil
	})
	if err != nil {
		return fmt.Errorf("连接零服务器公共中继 (%s) 失败: %w", relayBaseURL, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("公共中继返回 HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return nil
}

// ErrRelayNotFound 表示频道内尚无任何密文消息（用于区分「尚未有对方回传」与网络故障）
var ErrRelayNotFound = errors.New("未找到该配对码对应的清单（请确认对方电脑已点击「生成公网配对码」且输入无误）")

func fetchBundleFromTopic(ctx context.Context, relayBaseURL, topic, pairCode string) (*PeerBundle, error) {
	relayBaseURL = strings.TrimRight(strings.TrimSpace(relayBaseURL), "/")
	if relayBaseURL == "" {
		relayBaseURL = DefaultPublicRelayURL
	}
	baseParsed, err := url.Parse(relayBaseURL)
	if err != nil {
		return nil, fmt.Errorf("无效的中继地址: %w", err)
	}

	// 读取最近缓存的消息（poll=1 立即返回不阻塞）
	endpoint := fmt.Sprintf("%s/%s/json?poll=1&since=24h", relayBaseURL, topic)

	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	resp, err := netutil.DoWithFallback(cctx, 30*time.Second, func(rctx context.Context) (*http.Request, error) {
		return http.NewRequestWithContext(rctx, http.MethodGet, endpoint, nil)
	})
	if err != nil {
		return nil, fmt.Errorf("连接公共中继失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("公共中继返回 HTTP %d", resp.StatusCode)
	}

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 25<<20))
	if err != nil {
		return nil, err
	}

	var latestCipher string
	var latestAttachmentURL string
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var ev struct {
			Event      string `json:"event"`
			Title      string `json:"title"`
			Message    string `json:"message"`
			Attachment *struct {
				Name string `json:"name"`
				Size int64  `json:"size"`
				URL  string `json:"url"`
			} `json:"attachment"`
		}
		if json.Unmarshal([]byte(line), &ev) != nil || ev.Event != "message" {
			continue
		}
		if strings.HasPrefix(ev.Message, "APPSYNC_E2EE_V1:") {
			latestCipher = ev.Message
			latestAttachmentURL = ""
		} else if ev.Attachment != nil && strings.TrimSpace(ev.Attachment.URL) != "" &&
			(ev.Title == "appsync-e2ee" || strings.Contains(ev.Message, "attachment")) {
			latestAttachmentURL = strings.TrimSpace(ev.Attachment.URL)
			latestCipher = ""
		}
	}

	if latestCipher == "" && latestAttachmentURL != "" {
		attParsed, err := url.Parse(latestAttachmentURL)
		if err != nil || !strings.EqualFold(attParsed.Host, baseParsed.Host) {
			return nil, errors.New("中继附件地址与当前中继域名不一致，已出于安全拦截")
		}
		attResp, err := netutil.DoWithFallback(cctx, 30*time.Second, func(rctx context.Context) (*http.Request, error) {
			return http.NewRequestWithContext(rctx, http.MethodGet, latestAttachmentURL, nil)
		})
		if err != nil {
			return nil, fmt.Errorf("下载加密清单附件失败: %w", err)
		}
		attBytes, readErr := io.ReadAll(io.LimitReader(attResp.Body, 25<<20))
		attResp.Body.Close()
		if readErr != nil {
			return nil, fmt.Errorf("读取加密清单附件失败: %w", readErr)
		}
		if attResp.StatusCode >= 400 {
			return nil, fmt.Errorf("加密清单附件已过期或不可用（HTTP %d），请让对方重新点击「刷新配对码」", attResp.StatusCode)
		}
		bodyStr := strings.TrimSpace(string(attBytes))
		if strings.HasPrefix(bodyStr, "APPSYNC_E2EE_V1:") {
			latestCipher = bodyStr
		}
	}

	if latestCipher == "" {
		return nil, ErrRelayNotFound
	}

	plain, err := DecryptPayload(pairCode, latestCipher)
	if err != nil {
		return nil, err
	}
	return UnmarshalPeerBundle(plain)
}
