//go:build windows || darwin

package selfupdate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"strings"
	"time"
)

// CancelUpdate accepts cancellation while the installed application is still untouched.
func (m *Manager) CancelUpdate() (SelfUpdateState, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.updateCancel == nil || (m.state.Stage != "downloading" && m.state.Stage != "verifying") {
		return m.state, errors.New("当前阶段无法取消更新")
	}
	m.updateCancel()
	m.state.Message = "正在取消更新…"
	return m.state, nil
}

func (m *Manager) finishUpdate(ctx context.Context) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.updateCtx != ctx {
		return
	}
	if ctx.Err() == context.Canceled {
		m.state = SelfUpdateState{Stage: "idle", Message: "已取消更新", Info: m.last}
	}
	m.updateCancel()
	m.updateCtx, m.updateCancel = nil, nil
}

func (m *Manager) startReplacement(ctx context.Context, message string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	m.state.Stage, m.state.Progress, m.state.Message = "applying", 96, message
	return nil
}

func (m *Manager) downloadUpdateFile(ctx context.Context, client *http.Client, info SelfUpdateInfo, ghToken, path string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, info.DownloadURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "AppSync-SelfUpdater/"+info.CurrentVersion)
	req.Header.Set("Accept", "application/octet-stream")
	if token := strings.TrimSpace(ghToken); token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	total := info.AssetSize
	if total <= 0 {
		total = resp.ContentLength
	} else if resp.ContentLength > 0 && total != resp.ContentLength {
		return errors.New("安装包长度与发布信息不一致")
	}
	if total == math.MaxInt64 {
		return errors.New("无法确认安装包长度")
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o755)
	if err != nil {
		return err
	}
	defer file.Close()
	r := io.Reader(resp.Body)
	if total > 0 {
		r = io.LimitReader(r, total+1)
	}
	p := &transferProgress{file: file, last: time.Now()}
	p.report = func(written int64) {
		m.mu.Lock()
		defer m.mu.Unlock()
		if ctx.Err() != nil {
			return
		}
		if total > 0 {
			m.state.Progress = min(88, max(2, int(float64(written)*85/float64(total))))
		}
		m.state.Downloaded, m.state.TotalBytes = written, total
		m.state.Message = fmt.Sprintf("正在下载 AppSync v%s（%.1f MB）", info.LatestVersion, float64(written)/(1024*1024))
	}
	written, err := io.Copy(p, r)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if total > 0 && written != total {
		return errors.New("安装包下载不完整或实际长度与发布信息不一致")
	}
	if err := file.Sync(); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	p.report(written)
	return nil
}

type transferProgress struct {
	file    io.Writer
	written int64
	last    time.Time
	report  func(int64)
}

func (p *transferProgress) Write(data []byte) (int, error) {
	n, err := p.file.Write(data)
	p.written += int64(n)
	if time.Since(p.last) >= 120*time.Millisecond {
		p.last = time.Now()
		p.report(p.written)
	}
	return n, err
}

func updateFileSHA256(ctx context.Context, path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, contextReader{ctx: ctx, reader: f}); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

type contextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(p)
}
