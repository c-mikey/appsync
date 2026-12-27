package watcher

import (
	"regexp"
	"strings"
	"time"
)

// CloudShareLink 从用户启用的剪贴板记录中识别的网盘分享链接与提取码
type CloudShareLink struct {
	Provider   string    `json:"provider"` // baidu | quark | 123pan | alipan | lanzou | xunlei
	URL        string    `json:"url"`
	ShareCode  string    `json:"shareCode"` // 提取码/密码（若存在）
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
	{"lanzou", regexp.MustCompile(`https?://(?:[a-z0-9\-]+\.)?lanzou[a-z]?\.com/[A-Za-z0-9_\-]+(?:\?[^\s"'<>]*)?`)},
	{"xunlei", regexp.MustCompile(`https?://pan\.xunlei\.com/s/[A-Za-z0-9_\-]+(?:\?[^\s"'<>]*)?`)},
}

var (
	pwdInQueryRe = regexp.MustCompile(`(?i)[?&](?:pwd|code|pass|password)=([A-Za-z0-9]{4,8})(?:[^A-Za-z0-9_\-]|$)`)
	pwdInTextRe  = regexp.MustCompile(`(?i)(?:提取码|访问码|分享码|提取密码|(?:^|\s)密码|(?:^|\s)pwd)\s*[:：=]?\s*([A-Za-z0-9]{4,8})(?:[^A-Za-z0-9_\-]|$)`)
)

// ParseCloudShareFromText 严格白名单正则解析：只有包含主流网盘分享链接时才返回，其他任何剪贴板内容一律忽略丢弃
func ParseCloudShareFromText(text string) *CloudShareLink {
	text = strings.TrimSpace(text)
	if text == "" || len(text) > 2000 {
		return nil
	}
	if strings.Count(strings.ToLower(text), "://") != 1 {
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
		} else if tm := pwdInTextRe.FindStringSubmatch(strings.TrimPrefix(text[strings.Index(text, m):], m)); len(tm) >= 2 {
			code = tm[1]
		}
		m, _, _ = strings.Cut(m, "?")
		return &CloudShareLink{
			Provider:   pat.provider,
			URL:        strings.TrimRight(m, ".,;)]}'\""),
			ShareCode:  code,
			CapturedAt: time.Now(),
		}
	}
	return nil
}
