//go:build !windows

package updater

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

func buildUpdaterClients(timeout time.Duration) []*http.Client {
	clients := make([]*http.Client, 0, 2)
	if runtime.GOOS == "darwin" {
		if pu := readMacProxy(); pu != nil {
			tr := http.DefaultTransport.(*http.Transport).Clone()
			tr.Proxy = func(req *http.Request) (*url.URL, error) {
				if u, err := http.ProxyFromEnvironment(req); err == nil && u != nil {
					return u, nil
				}
				return pu, nil
			}
			clients = append(clients, &http.Client{Timeout: timeout, Transport: tr})
		}
	}
	trDirect := http.DefaultTransport.(*http.Transport).Clone()
	trDirect.Proxy = http.ProxyFromEnvironment
	clients = append(clients, &http.Client{Timeout: timeout, Transport: trDirect})
	return clients
}

func readMacProxy() *url.URL {
	ctx, cancel := context.WithTimeout(context.Background(), 1200*time.Millisecond)
	defer cancel()
	out, err := exec.CommandContext(ctx, "scutil", "--proxy").Output()
	if err != nil {
		return nil
	}
	kv := make(map[string]string)
	for _, line := range strings.Split(string(out), "\n") {
		parts := strings.SplitN(strings.TrimSpace(line), ":", 2)
		if len(parts) == 2 {
			kv[strings.TrimSpace(parts[0])] = strings.TrimSpace(parts[1])
		}
	}
	if kv["HTTPSEnable"] == "1" && kv["HTTPSProxy"] != "" && kv["HTTPSPort"] != "" {
		u, _ := url.Parse(fmt.Sprintf("http://%s:%s", kv["HTTPSProxy"], kv["HTTPSPort"]))
		return u
	}
	if kv["HTTPEnable"] == "1" && kv["HTTPProxy"] != "" && kv["HTTPPort"] != "" {
		u, _ := url.Parse(fmt.Sprintf("http://%s:%s", kv["HTTPProxy"], kv["HTTPPort"]))
		return u
	}
	if kv["SOCKSEnable"] == "1" && kv["SOCKSProxy"] != "" && kv["SOCKSPort"] != "" {
		u, _ := url.Parse(fmt.Sprintf("socks5://%s:%s", kv["SOCKSProxy"], kv["SOCKSPort"]))
		return u
	}
	return nil
}
