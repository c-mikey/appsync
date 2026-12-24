//go:build windows

package watcher

import (
	"context"
	"os/exec"
	"regexp"
	"strings"
	"syscall"
	"time"
)

// CloudShareLink 从剪贴板或浏览器历史中精准提取出的网盘分享链接与提取码
type CloudShareLink struct {
	Provider   string    `json:"provider"`   // baidu | quark | 123pan | alipan | lanzou | xunlei
	URL        string    `json:"url"`
	ShareCode  string    `json:"shareCode"`  // 提取码/密码（若存在）
	CapturedAt time.Time `json:"capturedAt"`
}

var cloudURLPatterns = []struct {
	provider string
	re       *regexp.Regexp
}{
	{"baidu", regexp.MustCompile(`https?://pan\.baidu\.com/s/[A-Za-z0-9_\-]+(?:\?[^\s"'<>]*)?`)},
	{"quark", regexp.MustCompile(`https?://pan\.quark\.cn/s/[A-Za-z0-9_\-]+(?:\?[^\s"'<>]*)?`)},
	{"123pan", regexp.MustCompile(`https?://(?:www\.)?(?:123pan|123684|123865|123912)\.(?:com|cn)/s/[A-Za-z0-9_\-]+(?:\?[^\s"'<>]*)?`)},
	{"alipan", regexp.MustCompile(`https?://(?:www\.)?(?:alipan|aliyundrive)\.com/s/[A-Za-z0-9_\-]+(?:\?[^\s"'<>]*)?`)},
	{"lanzou", regexp.MustCompile(`https?://[a-z0-9\-]*lanzou[a-z0-9]*\.com/[A-Za-z0-9_\-]+(?:\?[^\s"'<>]*)?`)},
	{"xunlei", regexp.MustCompile(`https?://pan\.xunlei\.com/s/[A-Za-z0-9_\-]+(?:\?[^\s"'<>]*)?`)},
}

var (
	pwdInQueryRe = regexp.MustCompile(`(?i)[?&](?:pwd|code|pass|password)=([A-Za-z0-9]{4,8})`)
	pwdInTextRe  = regexp.MustCompile(`(?i)(?:提取码|密码|访问码|分享码|提取密码|pwd|code)\s*[:：=]?\s*([A-Za-z0-9]{4,8})`)
)

// ParseCloudShareFromText 严格白名单正则解析：只有包含主流网盘分享链接时才返回，其他任何剪贴板内容一律忽略丢弃
func ParseCloudShareFromText(text string) *CloudShareLink {
	text = strings.TrimSpace(text)
	if text == "" || len(text) > 2000 {
		return nil
	}
	for _, pat := range cloudURLPatterns {
		m := pat.re.FindString(text)
		if m == "" {
			continue
		}
		code := ""
		if qm := pwdInQueryRe.FindStringSubmatch(m); len(qm) >= 2 {
			code = qm[1]
		} else if tm := pwdInTextRe.FindStringSubmatch(text); len(tm) >= 2 {
			code = tm[1]
		}
		return &CloudShareLink{
			Provider:   pat.provider,
			URL:        strings.TrimRight(m, ".,;)]}'\""),
			ShareCode:  code,
			CapturedAt: time.Now(),
		}
	}
	return nil
}

// ReadClipboardTextSafely 低开销读取当前 Windows 剪贴板文本（供白名单网盘正则检测，不匹配立即丢弃）
func ReadClipboardTextSafely(ctx context.Context) string {
	cctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(
		cctx,
		"powershell", "-NoProfile", "-NonInteractive", "-Command",
		"[Console]::OutputEncoding=[System.Text.Encoding]::UTF8; Get-Clipboard -Raw -ErrorAction SilentlyContinue",
	)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// LookupBrowserDownloadOrigin 只读拷贝 Edge/Chrome History，按文件名反查精确的 tab_url（当初浏览的网页）
// 若本机未装 Python 或数据库不可读则安静降级返回空，绝不阻塞主流程。
func LookupBrowserDownloadOrigin(ctx context.Context, fileName string) string {
	pyPath, err := exec.LookPath("python")
	if err != nil || strings.TrimSpace(fileName) == "" {
		return ""
	}
	const pyCode = `
import os, sys, shutil, sqlite3, tempfile
from pathlib import Path
target = sys.argv[1].lower()
local = Path(os.environ.get("LOCALAPPDATA", ""))
dbs = [
  local / "Microsoft/Edge/User Data/Default/History",
  local / "Google/Chrome/User Data/Default/History",
]
with tempfile.TemporaryDirectory() as td:
  for i, db in enumerate(dbs):
    if not db.exists(): continue
    tmp = Path(td) / f"h{i}.db"
    try:
      shutil.copy2(db, tmp)
      conn = sqlite3.connect(f"file:{tmp}?mode=ro", uri=True)
      cur = conn.cursor()
      cur.execute("""
        SELECT tab_url, referrer FROM downloads
        WHERE lower(target_path) LIKE ? ORDER BY start_time DESC LIMIT 1
      """, (f"%\\{target}",))
      row = cur.fetchone()
      conn.close()
      if row:
        url = (row[0] or row[1] or "").strip()
        if url:
          print(url)
          sys.exit(0)
    except Exception:
      pass
`
	cctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, pyPath, "-c", pyCode, fileName)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}
