//go:build windows

package netutil

import (
	"net/url"
	"strings"

	"golang.org/x/sys/windows/registry"
)

// ReadSystemProxy 读取 Windows 注册表 Internet Settings 系统代理（完整支持单地址、多协议与 socks=）
func ReadSystemProxy() *url.URL {
	k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Internet Settings`, registry.QUERY_VALUE)
	if err != nil {
		return nil
	}
	defer k.Close()
	enabled, _, err := k.GetIntegerValue("ProxyEnable")
	if err != nil || enabled == 0 {
		return nil
	}
	srv, _, err := k.GetStringValue("ProxyServer")
	if err != nil || strings.TrimSpace(srv) == "" {
		return nil
	}
	return ParseWindowsProxyServer(srv)
}

// ParseWindowsProxyServer 解析 Windows 注册表 ProxyServer 字符串
func ParseWindowsProxyServer(raw string) *url.URL {
	srv := strings.TrimSpace(raw)
	if srv == "" {
		return nil
	}
	if strings.Contains(srv, "=") {
		var httpsVal, httpVal, socksVal string
		for _, part := range strings.Split(srv, ";") {
			kv := strings.SplitN(strings.TrimSpace(part), "=", 2)
			if len(kv) != 2 {
				continue
			}
			v := strings.TrimSpace(kv[1])
			if v == "" {
				continue
			}
			switch strings.ToLower(strings.TrimSpace(kv[0])) {
			case "https":
				httpsVal = v
			case "http":
				httpVal = v
			case "socks", "socks5":
				socksVal = v
			}
		}
		switch {
		case httpsVal != "":
			srv = httpsVal
		case httpVal != "":
			srv = httpVal
		case socksVal != "":
			if !strings.Contains(socksVal, "://") {
				srv = "socks5://" + socksVal
			} else {
				srv = socksVal
			}
		default:
			return nil
		}
	}
	if !strings.Contains(srv, "://") {
		srv = "http://" + srv
	}
	u, err := url.Parse(srv)
	if err != nil || u.Host == "" {
		return nil
	}
	return u
}
