package scanner

import "github.com/appsync-project/appsync/internal/model"

type knownSourceSpec struct {
	WingetID    string
	GitHubRepo  string
	HomepageURL string
}

// knownOfficialSources 内置高频官方软件安全来源映射（零 AI 消耗，仅在本地未识别出来源且未锁定自定义时兜底生效）
var knownOfficialSources = map[string]knownSourceSpec{
	"nodejs":            {WingetID: "OpenJS.NodeJS.LTS", HomepageURL: "https://nodejs.org/"},
	"node":              {WingetID: "OpenJS.NodeJS.LTS", HomepageURL: "https://nodejs.org/"},
	"winrar":            {WingetID: "RARLab.WinRAR", HomepageURL: "https://www.win-rar.com/"},
	"tailscale":         {WingetID: "Tailscale.Tailscale", GitHubRepo: "tailscale/tailscale", HomepageURL: "https://tailscale.com/download"},
	"git":               {WingetID: "Git.Git", GitHubRepo: "git-for-windows/git", HomepageURL: "https://git-scm.com/"},
	"visualstudiocode":  {WingetID: "Microsoft.VisualStudioCode", HomepageURL: "https://code.visualstudio.com/"},
	"vscode":            {WingetID: "Microsoft.VisualStudioCode", HomepageURL: "https://code.visualstudio.com/"},
	"7zip":              {WingetID: "7zip.7zip", HomepageURL: "https://www.7-zip.org/"},
	"obsidian":          {WingetID: "Obsidian.Obsidian", GitHubRepo: "obsidianmd/obsidian-releases", HomepageURL: "https://obsidian.md/"},
	"cursor":            {WingetID: "Anysphere.Cursor", HomepageURL: "https://www.cursor.com/"},
	"dockerdesktop":     {WingetID: "Docker.DockerDesktop", HomepageURL: "https://www.docker.com/products/docker-desktop/"},
	"chrome":            {WingetID: "Google.Chrome", HomepageURL: "https://www.google.com/chrome/"},
	"firefox":           {WingetID: "Mozilla.Firefox", HomepageURL: "https://www.mozilla.org/firefox/"},
	"everything":        {WingetID: "voidtools.Everything", HomepageURL: "https://www.voidtools.com/"},
	"snipaste":          {WingetID: "liule.Snipaste", HomepageURL: "https://www.snipaste.com/"},
	"wechat":            {WingetID: "Tencent.WeChat", HomepageURL: "https://weixin.qq.com/"},
	"微信":                {WingetID: "Tencent.WeChat", HomepageURL: "https://weixin.qq.com/"},
	"qq":                {WingetID: "Tencent.QQ", HomepageURL: "https://im.qq.com/"},
	"feishu":            {WingetID: "ByteDance.Feishu", HomepageURL: "https://www.feishu.cn/download"},
	"飞书":                {WingetID: "ByteDance.Feishu", HomepageURL: "https://www.feishu.cn/download"},
	"dingtalk":          {WingetID: "Alibaba.DingTalk", HomepageURL: "https://www.dingtalk.com/"},
	"钉钉":                {WingetID: "Alibaba.DingTalk", HomepageURL: "https://www.dingtalk.com/"},
	"notion":            {WingetID: "Notion.Notion", HomepageURL: "https://www.notion.so/desktop"},
	"postman":           {WingetID: "Postman.Postman", HomepageURL: "https://www.postman.com/downloads/"},
	"vlc":               {WingetID: "VideoLAN.VLC", HomepageURL: "https://www.videolan.org/vlc/"},
	"vlcmediaplayer":    {WingetID: "VideoLAN.VLC", HomepageURL: "https://www.videolan.org/vlc/"},
	"potplayer":         {WingetID: "Daum.PotPlayer", HomepageURL: "https://potplayer.daum.net/"},
	"clashverge":        {GitHubRepo: "clash-verge-rev/clash-verge-rev", HomepageURL: "https://github.com/clash-verge-rev/clash-verge-rev"},
	"clashvergerev":     {GitHubRepo: "clash-verge-rev/clash-verge-rev", HomepageURL: "https://github.com/clash-verge-rev/clash-verge-rev"},
	"v2rayn":            {GitHubRepo: "2dust/v2rayN", HomepageURL: "https://github.com/2dust/v2rayN"},
	"powertoys":         {WingetID: "Microsoft.PowerToys", GitHubRepo: "microsoft/PowerToys", HomepageURL: "https://github.com/microsoft/PowerToys"},
	"sharex":            {WingetID: "ShareX.ShareX", GitHubRepo: "ShareX/ShareX", HomepageURL: "https://getsharex.com/"},
	"listary":           {WingetID: "Bopsoft.Listary", HomepageURL: "https://www.listary.com/"},
	"telegram":          {WingetID: "Telegram.TelegramDesktop", GitHubRepo: "telegramdesktop/tdesktop", HomepageURL: "https://desktop.telegram.org/"},
	"telegramdesktop":   {WingetID: "Telegram.TelegramDesktop", GitHubRepo: "telegramdesktop/tdesktop", HomepageURL: "https://desktop.telegram.org/"},
	"discord":           {WingetID: "Discord.Discord", HomepageURL: "https://discord.com/download"},
	"spotify":           {WingetID: "Spotify.Spotify", HomepageURL: "https://www.spotify.com/download/"},
	"steam":             {WingetID: "Valve.Steam", HomepageURL: "https://store.steampowered.com/about/"},
	"obsstudio":         {WingetID: "OBSProject.OBSStudio", GitHubRepo: "obsproject/obs-studio", HomepageURL: "https://obsproject.com/"},
	"blender":           {WingetID: "BlenderFoundation.Blender", HomepageURL: "https://www.blender.org/download/"},
	"dbeaver":           {WingetID: "dbeaver.dbeaver", GitHubRepo: "dbeaver/dbeaver", HomepageURL: "https://dbeaver.io/download/"},
	"cloudflared":       {WingetID: "Cloudflare.cloudflared", GitHubRepo: "cloudflare/cloudflared", HomepageURL: "https://github.com/cloudflare/cloudflared"},
	"sip":               {GitHubRepo: "joeseesun/sip", HomepageURL: "https://github.com/joeseesun/sip"},
	"t3code":            {GitHubRepo: "pingdotgg/t3code", HomepageURL: "https://github.com/pingdotgg/t3code"},
	"photoshop":         {HomepageURL: "https://www.adobe.com/products/photoshop.html"},
	"illustrator":       {HomepageURL: "https://www.adobe.com/products/illustrator.html"},
	"lightroomclassic":  {HomepageURL: "https://www.adobe.com/products/photoshop-lightroom-classic.html"},
	"premierepro":       {HomepageURL: "https://www.adobe.com/products/premiere.html"},
	"aftereffects":      {HomepageURL: "https://www.adobe.com/products/aftereffects.html"},
	"autocad":           {HomepageURL: "https://www.autodesk.com/products/autocad/overview"},
	"wpsoffice":         {WingetID: "Kingsoft.WPSOffice.CN", HomepageURL: "https://www.wps.cn/"},
	"百度网盘":              {WingetID: "Baidu.BaiduNetdisk", HomepageURL: "https://pan.baidu.com/download"},
	"baidunetdisk":      {WingetID: "Baidu.BaiduNetdisk", HomepageURL: "https://pan.baidu.com/download"},
	"夸克网盘":              {HomepageURL: "https://pan.quark.cn/"},
	"迅雷":                {WingetID: "Xunlei.Thunder", HomepageURL: "https://www.xunlei.com/"},
	"thunder":           {WingetID: "Xunlei.Thunder", HomepageURL: "https://www.xunlei.com/"},
	"2345看图王":           {HomepageURL: "https://pic.2345.cc/"},
	"cad快速看图":           {HomepageURL: "https://cad.everdrawing.com/"},
	"d5render":          {HomepageURL: "https://www.d5render.com/download"},
	"workbuddy":         {HomepageURL: "https://copilot.tencent.com/work/"},
	"qoder":             {HomepageURL: "https://qoder.com/"},
	"antigravity":       {HomepageURL: "https://antigravity.google/"},
	"python":            {WingetID: "Python.Python.3.12", HomepageURL: "https://www.python.org/downloads/"},
	"notepad":           {WingetID: "Notepad++.Notepad++", GitHubRepo: "notepad-plus-plus/notepad-plus-plus", HomepageURL: "https://notepad-plus-plus.org/"},
	"notepadplusplus":   {WingetID: "Notepad++.Notepad++", GitHubRepo: "notepad-plus-plus/notepad-plus-plus", HomepageURL: "https://notepad-plus-plus.org/"},
	"typora":            {WingetID: "Typora.Typora", HomepageURL: "https://typora.io/"},
	"geekuninstaller":   {HomepageURL: "https://geekuninstaller.com/"},
	"bandizip":          {WingetID: "Bandisoft.Bandizip", HomepageURL: "https://www.bandisoft.com/bandizip/"},
	"picgo":             {WingetID: "Molunerfinn.PicGo", GitHubRepo: "Molunerfinn/PicGo", HomepageURL: "https://github.com/Molunerfinn/PicGo"},
	"cherry-studio":     {GitHubRepo: "CherryHQ/cherry-studio", HomepageURL: "https://github.com/CherryHQ/cherry-studio"},
	"cherrystudio":      {GitHubRepo: "CherryHQ/cherry-studio", HomepageURL: "https://github.com/CherryHQ/cherry-studio"},
}

// ApplyKnownOfficialSource 当离线探测未获得下载源时，尝试命中内置官方权威源目录
func ApplyKnownOfficialSource(displayName string, src *model.SourceInfo) bool {
	if src == nil || src.GitHubRepo != "" || src.WingetID != "" {
		return false
	}
	key := CanonicalAppKey(displayName)
	spec, ok := knownOfficialSources[key]
	if !ok {
		return false
	}
	if spec.WingetID != "" {
		src.WingetID = spec.WingetID
	}
	if spec.GitHubRepo != "" {
		src.GitHubRepo = spec.GitHubRepo
	}
	if src.HomepageURL == "" && spec.HomepageURL != "" {
		src.HomepageURL = spec.HomepageURL
	}
	switch {
	case src.GitHubRepo != "":
		src.Kind = "github_release"
		src.Confidence = 0.94
	case src.WingetID != "":
		src.Kind = "winget"
		src.Confidence = 0.94
	case src.HomepageURL != "":
		src.Kind = "official_web"
		src.Confidence = 0.90
	default:
		return false
	}
	if src.ResolvedBy == "" {
		src.ResolvedBy = "builtin_catalog"
	}
	return true
}
