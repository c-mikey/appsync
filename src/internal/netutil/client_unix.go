//go:build !windows

package netutil

import (
	"context"
	"fmt"
	"net/url"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

// ReadSystemProxy 在 macOS 下通过 scutil --proxy 读取系统代理（支持 HTTP/HTTPS/SOCKS5）
func ReadSystemProxy() *url.URL {
	if runtime.GOOS != "darwin" {
		return nil
	}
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
