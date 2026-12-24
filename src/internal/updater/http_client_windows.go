//go:build windows

package updater

import (
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"golang.org/x/sys/windows/registry"
)

func buildUpdaterClients(timeout time.Duration) []*http.Client {
	clients := make([]*http.Client, 0, 2)
	if pu := readWindowsSystemProxy(); pu != nil {
		tr := http.DefaultTransport.(*http.Transport).Clone()
		tr.Proxy = func(req *http.Request) (*url.URL, error) {
			if req != nil && req.URL != nil {
				h := req.URL.Host
				if parsed, _, err := net.SplitHostPort(h); err == nil {
					h = parsed
				}
				h = strings.Trim(strings.ToLower(h), "[]")
				if h == "localhost" || h == "127.0.0.1" || h == "::1" {
					return nil, nil
				}
			}
			if u, err := http.ProxyFromEnvironment(req); err == nil && u != nil {
				return u, nil
			}
			return pu, nil
		}
		clients = append(clients, &http.Client{Timeout: timeout, Transport: tr})
	}
	trDirect := http.DefaultTransport.(*http.Transport).Clone()
	trDirect.Proxy = nil
	clients = append(clients, &http.Client{Timeout: timeout, Transport: trDirect})
	return clients
}

func readWindowsSystemProxy() *url.URL {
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
	srv = strings.TrimSpace(srv)
	if strings.Contains(srv, "=") {
		var httpsVal, httpVal, socksVal string
		for _, part := range strings.Split(srv, ";") {
			kv := strings.SplitN(strings.TrimSpace(part), "=", 2)
			if len(kv) != 2 {
				continue
			}
			switch strings.ToLower(strings.TrimSpace(kv[0])) {
			case "https":
				httpsVal = strings.TrimSpace(kv[1])
			case "http":
				httpVal = strings.TrimSpace(kv[1])
			case "socks", "socks5":
				socksVal = strings.TrimSpace(kv[1])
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
