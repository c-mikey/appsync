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
)

const DefaultPublicRelayURL = "https://ntfy.sh"

// PublishManifestToPublicRelay 将本机清单用配对码端到端 AES-256-GCM 加密后发布到免费零服务器公共中继
// 中继节点只能看到随机密文，完全无法读取软件名称或设备信息。
func PublishManifestToPublicRelay(ctx context.Context, relayBaseURL, pairCode string, manifest model.MachineManifest) error {
	relayBaseURL = strings.TrimRight(strings.TrimSpace(relayBaseURL), "/")
	if relayBaseURL == "" {
		relayBaseURL = DefaultPublicRelayURL
	}
	rawJSON, err := json.Marshal(manifest)
	if err != nil {
		return err
	}
	ciphertext, err := EncryptPayload(pairCode, rawJSON)
	if err != nil {
		return err
	}

	topic := DeriveRelayTopic(pairCode)
	endpoint := relayBaseURL + "/" + topic

	cctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(cctx, http.MethodPost, endpoint, bytes.NewBufferString(ciphertext))
	if err != nil {
		return err
	}
	req.Header.Set("Title", "appsync-e2ee")
	req.Header.Set("Cache", "yes")
	// ntfy.sh 对超过 4KB 的消息体会自动转为附件保存，显式声明安全文件名确保兼容性
	if len(ciphertext) > 3800 {
		req.Header.Set("Filename", "appsync-manifest.txt")
	}

	client := &http.Client{Timeout: 25 * time.Second}
	resp, err := client.Do(req)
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

// FetchManifestFromPublicRelay 根据配对码从公共中继拉取并端到端解密对方电脑的最新清单
// 同时兼容小清单（内联 message）与大清单（>4KB 时 ntfy.sh 自动转为同源 attachment 附件）。
func FetchManifestFromPublicRelay(ctx context.Context, relayBaseURL, pairCode string) (*model.MachineManifest, error) {
	relayBaseURL = strings.TrimRight(strings.TrimSpace(relayBaseURL), "/")
	if relayBaseURL == "" {
		relayBaseURL = DefaultPublicRelayURL
	}
	baseParsed, err := url.Parse(relayBaseURL)
	if err != nil {
		return nil, fmt.Errorf("无效的中继地址: %w", err)
	}

	topic := DeriveRelayTopic(pairCode)
	// 读取最近缓存的消息（poll=1 立即返回不阻塞）
	endpoint := fmt.Sprintf("%s/%s/json?poll=1&since=24h", relayBaseURL, topic)

	cctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(cctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}

	client := &http.Client{Timeout: 25 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("连接公共中继失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("公共中继返回 HTTP %d", resp.StatusCode)
	}

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 20<<20))
	if err != nil {
		return nil, err
	}

	// ntfy json poll 返回按行分隔的 JSON 事件：
	// 1) <=4KB：密文直接在 ev.Message 中；
	// 2) >4KB：ntfy 会将密文存入同源附件 ev.Attachment.URL。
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
		attReq, err := http.NewRequestWithContext(cctx, http.MethodGet, latestAttachmentURL, nil)
		if err != nil {
			return nil, err
		}
		attResp, err := client.Do(attReq)
		if err != nil {
			return nil, fmt.Errorf("下载加密清单附件失败: %w", err)
		}
		attBytes, readErr := io.ReadAll(io.LimitReader(attResp.Body, 20<<20))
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
		return nil, errors.New("未找到该配对码对应的清单（请确认对方电脑已点击「生成公网配对码」且输入无误）")
	}

	plain, err := DecryptPayload(pairCode, latestCipher)
	if err != nil {
		return nil, err
	}
	var manifest model.MachineManifest
	if err := json.Unmarshal(plain, &manifest); err != nil {
		return nil, fmt.Errorf("解析对方清单 JSON 失败: %w", err)
	}
	return &manifest, nil
}
