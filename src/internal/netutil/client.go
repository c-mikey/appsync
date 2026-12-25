package netutil

import (
	"context"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// NamedClient 标识单条网络传输通道（系统代理或直连）
type NamedClient struct {
	Label     string
	ProxyAddr string
	Client    *http.Client
}

// IsLoopbackHost 判断目标地址是否为本机回环（本地测试/局域网回环绝不走代理）
func IsLoopbackHost(host string) bool {
	h := host
	if parsed, _, err := net.SplitHostPort(host); err == nil {
		h = parsed
	}
	h = strings.Trim(strings.ToLower(h), "[]")
	return h == "localhost" || h == "127.0.0.1" || h == "::1"
}

// NewHTTPClientWithProxy 构造支持环境变量 + 指定系统代理（且自动绕过回环地址）的 HTTP 客户端
func NewHTTPClientWithProxy(timeout time.Duration, proxyURL *url.URL) *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = func(req *http.Request) (*url.URL, error) {
		if req != nil && req.URL != nil && IsLoopbackHost(req.URL.Host) {
			return nil, nil
		}
		if u, err := http.ProxyFromEnvironment(req); err == nil && u != nil {
			return u, nil
		}
		return proxyURL, nil
	}
	return &http.Client{Timeout: timeout, Transport: tr}
}

// NewDirectHTTPClient 构造纯直连（不走任何代理）的 HTTP 客户端
func NewDirectHTTPClient(timeout time.Duration) *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = nil
	return &http.Client{Timeout: timeout, Transport: tr}
}

// AttemptClients 返回按优先级排序的网络通道：若检测到系统/环境代理，则先代理后直连兜底；否则直连
func AttemptClients(timeout time.Duration) []NamedClient {
	out := make([]NamedClient, 0, 2)
	if pu := ReadSystemProxy(); pu != nil {
		out = append(out, NamedClient{
			Label:     "proxy",
			ProxyAddr: pu.Host,
			Client:    NewHTTPClientWithProxy(timeout, pu),
		})
	} else {
		// 检查环境变量代理（HTTP_PROXY / HTTPS_PROXY）
		probeReq, _ := http.NewRequest(http.MethodGet, "https://github.com", nil)
		if u, err := http.ProxyFromEnvironment(probeReq); err == nil && u != nil {
			out = append(out, NamedClient{
				Label:     "env_proxy",
				ProxyAddr: u.Host,
				Client:    NewHTTPClientWithProxy(timeout, u),
			})
		}
	}
	out = append(out, NamedClient{
		Label:  "direct",
		Client: NewDirectHTTPClient(timeout),
	})
	return out
}

// DoWithFallback 在代理与直连双通道之间自动容错执行 HTTP 请求（调用方负责关闭 resp.Body）
func DoWithFallback(ctx context.Context, timeout time.Duration, buildReq func(ctx context.Context) (*http.Request, error)) (*http.Response, error) {
	clients := AttemptClients(timeout)
	var lastErr error
	for _, nc := range clients {
		req, err := buildReq(ctx)
		if err != nil {
			return nil, err
		}
		resp, err := nc.Client.Do(req)
		if err == nil {
			return resp, nil
		}
		lastErr = err
		if ctx.Err() != nil {
			break
		}
	}
	return nil, lastErr
}
