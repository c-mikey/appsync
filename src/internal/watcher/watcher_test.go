//go:build windows

package watcher

import (
	"testing"
	"time"
)

func TestArchiveToPortableCorrelation(t *testing.T) {
	memos := []recentDownloadMemo{
		{
			FileName:  "Snipaste-2.8.9-x64.zip",
			StemNorm:  normSimple("Snipaste-2.8.9-x64"),
			SourceURL: "https://pan.baidu.com/s/1abcDEF234",
			ShareCode: "ab12",
			Domain:    "pan.baidu.com",
			SeenAt:    time.Now(),
		},
	}

	u, code, d, linked := matchRecentDownload(memos, normSimple("Snipaste"))
	if u != "https://pan.baidu.com/s/1abcDEF234" || code != "ab12" || d != "pan.baidu.com" || linked != "Snipaste-2.8.9-x64.zip" {
		t.Fatalf("expected correlation match, got url=%q code=%q domain=%q linked=%q", u, code, d, linked)
	}
}

func TestCloudShareParser(t *testing.T) {
	cases := []struct {
		text     string
		provider string
		code     string
	}{
		{"通过网盘分享的文件：链接: https://pan.baidu.com/s/1XyZ12345 提取码: k9m2 复制这段内容", "baidu", "k9m2"},
		{"https://pan.quark.cn/s/abcdef123456?pwd=8899", "quark", "8899"},
		{"123云盘：https://www.123pan.com/s/test-code 提取码：7a8b", "123pan", "7a8b"},
	}
	for _, tc := range cases {
		got := ParseCloudShareFromText(tc.text)
		if got == nil || got.Provider != tc.provider || got.ShareCode != tc.code {
			t.Fatalf("ParseCloudShareFromText(%q) got %+v, want provider=%s code=%s", tc.text, got, tc.provider, tc.code)
		}
	}

	// 普通非网盘文本必须被完全忽略（保护隐私）
	if got := ParseCloudShareFromText("普通聊天内容 mySecretPassword123 https://github.com/foo/bar"); got != nil {
		t.Fatalf("expected non-cloud text to be ignored, got %+v", got)
	}
}
