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
    github_release: "GitHub Releases", winget: "WinGet", lan_peer: "配对电脑", private_vault: "私有备份"
  };
  const signal = app.exactSignals?.find(s => s.startsWith("verified_deployment:"));
  return signal && channels[signal.slice("verified_deployment:".length)];
}

export function downloadSource(app: AppEntry) {
  const s = app.source;
  const candidate = /^ai[:_]/.test(s.resolvedBy || "");
  const prefix = candidate ? "AI 建议，待确认" : s.resolvedBy?.startsWith("manual") ? "手动指定" : "下载来源";
  const address = s.githubRepo ? "https://github.com/" + s.githubRepo :
    s.wingetId || s.downloadPageUrl || s.homepageUrl || "";
  const label = s.githubRepo ? "GitHub · " + s.githubRepo :
    s.wingetId && !s.wingetId.startsWith("brew:") ? "WinGet · " + s.wingetId : address;
  return { prefix, address, label };
}

export function channelLabel(item: DiffItem, isMac: boolean) {
  const app = item.remoteApp;
  if (item.installBlockedReason) return item.installBlockedReason;
  if (!canInstall(item) || !app) return "请核对来源";
  const s = app.source;
  if (item.installChannel === "lan_peer") return "局域网直传 · 对方电脑";
  if (item.installChannel === "private_vault") return "私有备份 · " + (isMac ? "macOS" : "Windows");
  if (item.installChannel === "github_release") return "GitHub · " + s.githubRepo;
  if (item.installChannel === "winget") return "WinGet · " + s.wingetId;
  const url = s.downloadPageUrl || s.homepageUrl;
  if (url) {
    try { return (downloadSource(app).prefix.startsWith("AI") ? "AI 建议，待确认 · " : "手动下载 · ") + new URL(url).hostname; } catch { return "下载地址需核对"; }
  }
  return "请核对来源";
}

export function previewRelease(row: InstallReviewItem) {
  return !!row.prerelease || /(?:^|[-.])(preview|alpha|beta|rc)\d*(?:[.-]|$)/i.test(row.tag);
}

export function installAction(row: InstallReviewItem, isMac: boolean) {
  if (row.reason) return "暂时无法继续";
  if (row.kind === "website") return "打开下载页，由你选择版本并安装";
  if (row.kind === "winget") return row.localVersion ? "通过 WinGet 更新，请按系统提示操作" : "通过 WinGet 安装，请按系统提示操作";
  if (isMac && ["disk_image", "portable"].includes(row.kind)) return "复制应用到应用程序目录，无安装向导";
  if (row.kind === "portable") return row.chooseRoot
    ? "直接解压到新文件夹，无安装向导，不自动启动"
    : "替换原便携目录，无安装向导。请先退出软件并备份个人文件";
  return "运行安装程序，安装位置和向导由发布者决定";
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
