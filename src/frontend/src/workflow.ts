import type { InstallReviewItem, DiffItem, AppEntry, InstallBatchState, InstallTask } from "./types";

export function matchesMissing(item: DiffItem, search: string) {
  const app = item.remoteApp;
  if (!app || item.localApp || item.status !== "missing_on_local") return false;
  const q = search.trim().toLowerCase();
  return !q || [item.displayName, app.displayName, app.publisher, app.exeName,
    app.source?.githubRepo, app.source?.wingetId].some(s => s?.toLowerCase().includes(q));
}

export function canInstall(item: DiffItem) {
  return matchesMissing(item, "") && !!item.installChannel && !item.installBlockedReason &&
    !item.remoteApp?.customLocked && !item.remoteApp?.locationUnavailable;
}

export function installationOrigin(app: AppEntry) {
  const signals = app.exactSignals || [];
  if (signals.includes("install_channel:winget")) return "WinGet";
  if (signals.includes("install_channel:homebrew")) return "Homebrew";
  if (signals.includes("install_channel:app_store")) return "Mac App Store";
  if (signals.includes("package_signature:store")) return "商店签名，安装渠道未记录";
  return "未记录";
}

export function verifiedDeployment(app: AppEntry) {
  const channels: Record<string,string> = {
    github_release: "GitHub Releases", winget: "WinGet", winget_manifest: "厂商安装包", lan_peer: "配对电脑", private_vault: "私有备份"
  };
  const signal = app.exactSignals?.find(s => s.startsWith("verified_deployment:"));
  return signal && channels[signal.slice("verified_deployment:".length)];
}

export function downloadSource(app: AppEntry) {
  const s = app.source;
  if (s.resolvedBy === "product_catalog" && s.wingetId === "Tencent.TIM") {
    return { prefix: "厂商安装包候选", address: "https://tim.qq.com/download.html", label: "腾讯 TIM 官方下载页" };
  }
  const candidate = /^ai[:_]/.test(s.resolvedBy || "");
  const prefix = candidate ? "AI 建议，待确认" : s.resolvedBy?.startsWith("manual") ? "手动指定"
    : s.resolvedBy === "product_catalog" ? "厂商安装包候选"
    : s.githubRepo || s.wingetId ? "可核对的来源"
    : s.msixFamily ? "Windows 应用包"
    : s.downloadPageUrl ? "下载页"
    : s.resolvedBy === "registry_url" ? "登记网站"
    : s.homepageUrl ? "产品网站" : "获取方式";
  const address = s.githubRepo ? "https://github.com/" + s.githubRepo :
    s.wingetId || s.downloadPageUrl || s.homepageUrl || "";
  const label = s.githubRepo ? "GitHub · " + s.githubRepo :
    s.wingetId && !s.wingetId.startsWith("brew:") ? "WinGet · " + s.wingetId : address || s.msixFamily || "";
  return { prefix, address, label };
}

export function sourceHint(app: AppEntry) {
  if (app.sourceStatus !== "identified") return "下载来源待确认";
  const s = app.source;
  if (s.msixFamily) return "已识别应用包，原安装渠道见详情";
  if (s.githubRepo || s.wingetId) return "已有候选来源，需核对具体版本和安装包";
  return "仅有网站信息，需前往网站核对";
}

export function channelLabel(item: DiffItem, isMac: boolean) {
  const app = item.remoteApp;
  if (item.installBlockedReason) return item.installBlockedReason;
  if (!canInstall(item) || !app) return "请核对来源";
  const s = app.source;
  if (item.installChannel === "lan_peer") return "局域网直传 · 对方电脑";
  if (item.installChannel === "private_vault") return "私有备份 · " + (isMac ? "macOS" : "Windows");
  if (item.installChannel === "github_release") return "GitHub · " + s.githubRepo;
  if (item.installChannel === "github_latest") return "GitHub · 对方版本未知，可核对最新正式版";
  if (item.installChannel === "winget_manifest") return "厂商安装包 · " + s.wingetId;
  if (item.installChannel === "winget") return "WinGet · " + s.wingetId;
  const url = s.downloadPageUrl || s.homepageUrl;
  if (url) {
    try { return downloadSource(app).prefix + " · " + new URL(url).hostname; } catch { return "网站地址需核对"; }
  }
  return "请核对来源";
}

export function previewRelease(row: InstallReviewItem) {
  return !!row.prerelease || /(?:^|[-.])(preview|alpha|beta|rc)\d*(?:[.-]|$)/i.test(row.tag);
}

export function installAction(row: InstallReviewItem, isMac: boolean) {
  if (row.reason) return "暂时无法继续";
  if (row.kind === "website") return "打开来源网站，需自行查找和安装";
  if (row.channel === "winget_manifest") return "从厂商下载，核对文件摘要和 Windows 签名主体后运行安装程序。安装位置由向导决定";
  if (row.kind === "winget") return row.localVersion ? "通过 WinGet 更新，请按系统提示操作" : "通过 WinGet 安装，请按系统提示操作";
  if (isMac && ["disk_image", "portable"].includes(row.kind)) return "复制应用到应用程序目录，无安装向导";
  if (row.kind === "portable") return row.chooseRoot
    ? "直接解压到新文件夹，无安装向导，不自动启动"
    : "替换原便携目录，无安装向导。请先退出软件并备份个人文件";
  return "运行安装程序，安装位置和向导由发布者决定";
}

export function missingPriority(item: DiffItem) {
  return !canInstall(item) ? 2 : item.installChannel === "website" ? 1 : 0;
}

export function needsConsent(row: InstallReviewItem) {
  return previewRelease(row) || !!row.alternative;
}

export function selectedInstallItems(items: InstallReviewItem[], previous?: {
  items: InstallReviewItem[];
  selected: ReadonlySet<string>;
}) {
  const priorItems = new Map(previous?.items.map(item => [item.appId, item]));
  const conditions = (row: InstallReviewItem) => [
    row.displayName, row.version, row.localVersion, row.channel, row.source, row.kind,
    row.tag, row.file, row.digest, row.target, row.chooseRoot, row.downloadUrl, row.manualUrl,
  ];
  return new Set(items.filter(row => {
    if (row.reason || needsConsent(row)) return false;
    if (!previous) return true;
    const prior = priorItems.get(row.appId);
    if (!prior || prior.reason || needsConsent(prior) || !previous.selected.has(row.appId)) return false;
    const priorConditions = conditions(prior);
    return conditions(row).every((value, index) => value === priorConditions[index]);
  }).map(row => row.appId));
}

export function installReviewRequiresRefresh(message: string) {
  return /清单已(改变|刷新)|确认已(过期|失效)|已安装|安装计划已变[更化]|更新信息已变[更化]|已变更，请刷新|没有已确认的本机更新来源|请先扫描本机|可用目录已改变|请使用最近一次核对/.test(message);
}

export function verifiedInstalledApp(task: InstallTask, apps: AppEntry[]) {
  if (task.status !== "done" || !task.verifiedAppId) return;
  return apps.find(app => app.appId === task.verifiedAppId && !app.locationUnavailable);
}

export function peerIconKey(machine: string, appId: string) {
  return "peer:" + machine + ":" + appId;
}

export function working(task?: InstallTask) {
  return !!task && !["done", "failed", "cancelled", "unverified", "opened_browser"].includes(task.status);
}

export function batchSummary(batch: InstallBatchState) {
  const counts = new Map<string, number>();
  for (const t of batch.tasks) counts.set(t.status, (counts.get(t.status) || 0) + 1);
  const results = [["done","已验证"],["opened_browser","需手动安装"],["unverified","待复核"],["failed","失败"],["cancelled","已取消"]];
  return results.filter(([key]) => counts.has(key)).map(([key,label]) => label + " " + counts.get(key)).join(" · ") || "等待处理";
}
