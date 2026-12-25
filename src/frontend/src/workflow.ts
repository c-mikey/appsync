import type { InstallReviewItem, DiffItem, DiffStatus, InstallBatchState, InstallTask } from "./types";

export const statusNames: Record<DiffStatus, string> = {
  missing_on_local: "本机缺失", outdated_local: "本机较旧", local_newer: "本机较新",
  version_unknown: "版本未知", ambiguous: "需核对身份", synced: "版本一致", local_only: "本机独有",
};

export type Filter = DiffStatus | "actionable" | "review" | "all";

export function matchesFilter(item: DiffItem, filter: Filter, search: string) {
  const status = item.status;
  const matches = filter === "all" || status === filter ||
    (filter === "actionable" && (status === "missing_on_local" || status === "outdated_local")) ||
    (filter === "review" && (status === "version_unknown" || status === "ambiguous"));
  const q = search.trim().toLowerCase();
  if (!matches || !q) return matches;
  return [item.displayName, ...[item.remoteApp, item.localApp].flatMap(a =>
    [a?.displayName, a?.publisher, a?.exeName, a?.source?.githubRepo, a?.source?.wingetId]
  )].some(s => s?.toLowerCase().includes(q));
}

export function canInstall(item: DiffItem) {
  return (item.status === "missing_on_local" || item.status === "outdated_local") &&
    !!item.installChannel && !item.installBlockedReason && !item.localApp?.customLocked &&
    !item.localApp?.locationUnavailable && !item.remoteApp?.locationUnavailable && Boolean(item.remoteApp);
}

export function channelLabel(item: DiffItem, isMac: boolean) {
  const app = item.remoteApp;
  if (item.installBlockedReason) return item.installBlockedReason;
  if (item.localApp?.customLocked) return "本机已锁定自定义版";
  if (!canInstall(item) || !app) return statusNames[item.status];
  const s = app.source;
  if (item.installChannel === "lan_peer") return "局域网直传 · 对方电脑";
  if (item.installChannel === "private_vault") return "私有备份 · " + (isMac ? "macOS" : "Windows");
  if (item.installChannel === "github_release") return "GitHub · " + s.githubRepo;
  if (item.installChannel === "winget") return "WinGet · " + s.wingetId;
  const url = s.downloadPageUrl || s.homepageUrl;
  if (url) {
    try { return "手动下载 · " + new URL(url).hostname; } catch { return "下载地址需核对"; }
  }
  return "请核对来源";
}

export function previewRelease(row: InstallReviewItem) {
  return /(?:^|[-.])(preview|alpha|beta|rc)\d*(?:[.-]|$)/i.test(row.tag);
}

export function installAction(row: InstallReviewItem, isMac: boolean) {
  if (row.reason) return "暂时无法继续";
  if (row.kind === "website") return "打开下载页，由你选择版本并安装";
  if (row.kind === "winget") return "通过 WinGet 安装，请按系统或控制台提示操作";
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
