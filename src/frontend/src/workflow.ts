import type { MachineSummary, PeerConnectResult, InstallReviewItem, DiffItem, DiffResult, AppEntry, CheckAllUpdatesResult, InstallBatchState, InstallTask, ShareStatus, StandardUninstallResult } from "./types";

// WebView storage can be unavailable or full. These preferences are optional.
type Preference = "appsync_theme" | "appsync_remote" | "appsync_guide_seen";

export function readPreference(key: Preference) {
  try { return localStorage.getItem(key); } catch { return null; }
}

export function savePreference(key: Preference, value: string) {
  try { localStorage.setItem(key, value); } catch { /* Keep the current session usable. */ }
}

function matchesSoftware(app: AppEntry, q: string) {
  const src = app.source;
  return [app.displayName, app.version, app.publisher, app.exeName, app.peProductName, app.signerSubject,
    src?.githubRepo, src?.wingetId, src?.msixFamily, src?.shareCode ? "" : src?.homepageUrl,
    src?.shareCode ? "" : src?.downloadPageUrl].some(s => s?.toLowerCase().includes(q));
}

export function matchesLocal(app: AppEntry, search: string) {
  const q = search.trim().toLowerCase();
  return !q || matchesSoftware(app, q);
}

export function matchesMissing(item: DiffItem, search: string) {
  const app = item.remoteApp;
  if (!app || item.localApp || item.status !== "missing_on_local") return false;
  const q = search.trim().toLowerCase();
  return !q || item.displayName.toLowerCase().includes(q) || matchesSoftware(app, q);
}

export function canInstall(item: DiffItem) {
  return matchesMissing(item, "") && !!item.installChannel && !item.installBlockedReason &&
    !item.remoteApp?.customLocked && !item.remoteApp?.locationUnavailable;
}

export function canBatchInstall(item: DiffItem) {
  return canInstall(item) && item.installChannel !== "website" && item.installChannel !== "microsoft_store";
}

// Keep selections through searches and refreshes, never across a change in
// product, source, version, installation method or target. The service still
// revalidates every row before writing anything.
function selectionIdentity(item: DiffItem) {
  const a = item.remoteApp;
  return JSON.stringify([
    item.appId, item.displayName, item.remoteVersion, item.installChannel, item.installTargetPath,
    a?.appId, a?.displayName, a?.version, a?.exeName, a?.publisher, a?.peProductName, a?.signerSubject,
    a?.installKind, a?.installPath, a?.source, a?.backupAsset,
  ]);
}

export function retainSelections(previous: DiffItem[], refreshed: DiffItem[]) {
  if (!previous.length) return previous;
  const previouslyChosen = new Set(previous.filter(canBatchInstall).map(selectionIdentity));
  return refreshed.filter(row => canBatchInstall(row) && previouslyChosen.has(selectionIdentity(row)));
}

// Offer a new review, never resubmit a consumed confirmation. Do not let
// changed or ambiguous rows silently shrink or expand a retry selection.
export function retrySelection(batch: InstallBatchState | null, original: { machine: string; items?: DiffItem[] } | null,
  current: DiffResult | null) {
  if (!batch || batch.running || batch.refreshError || !original?.machine || !original.items ||
      original.machine !== current?.remoteMachineId || batch.tasks.some(t => t.status === "unverified")) return [];
  const retry = batch.tasks.filter(t => t.status === "failed" || t.status === "cancelled");
  if (!retry.length) return [];
  const ids = new Set(retry.map(t => t.appId));
  const before = original.items.filter(i => ids.has(i.appId));
  const rows = retainSelections(before, current.items);
  return rows.length === retry.length && new Set(rows.map(row => row.appId)).size === retry.length ? rows : [];
}

export function pairingCode(value: string) {
  const code = value.trim();
  if (/^APPSYNC-LAN:[\w-]+$/.test(code)) return code;
  return /^\d{4}-[a-z]+-[a-z]+$/i.test(code) ? code.toLowerCase() : "";
}

export function pairingPIN(value: string) {
  const digits = value.normalize("NFKC").replace(/[\s-]/g, "");
  return /^\d{6}$/.test(digits) ? digits : "";
}

export function readableVersion(version?: string) {
  const text = version?.trim();
  return text && !/^v?0(?:\.0){1,3}$/i.test(text) ? text : "版本未知";
}

// Only for labels with a separate version. Keep full names for search,
// identity checks and saved records. Never remove a year or an edition.
export function productTitle(name: string, version?: string) {
  const recorded = version?.trim().replace(/^v/i, "");
  if (!recorded || !/^\d+(?:\.\d+){1,4}$/.test(recorded) || /^0(?:\.0)+$/.test(recorded)) return name;
  const match = /^(.+?)(\s+v?|v)(\d+(?:\.\d+){1,4})(\s*[(（](?:x64|x86|arm64|(?:32|64)[ -]?(?:bit|位))[)）])?$/i.exec(name.trim());
  if (!match || (match[2].trim() === match[2] && /[a-z0-9]$/i.test(match[1]))) return name;
  if (match[3].replace(/(?:\.0)+$/, "") !== recorded.replace(/(?:\.0)+$/, "")) return name;
  return match[1] + (match[4] ? " " + match[4].trim() : "");
}

// Ignore scanner timestamps, usage counters and sort order. A change of
// package identity, locally confirmed source, or lock invalidates update plans.
export function updateInventoryKey(apps: AppEntry[]) {
  return JSON.stringify(apps.map(a => JSON.stringify([
    a.appId, a.displayName, a.version, a.publisher, a.peProductName, a.signerSubject,
    a.installKind, a.discoverySource, a.installPath, a.exeName, !!a.locationUnavailable,
    a.userState, !!a.customLocked, a.sourceStatus, a.source, a.backupAsset,
    [...(a.exactSignals || [])].sort(),
  ])).sort());
}

export function softwareUpdateSummary(result: CheckAllUpdatesResult) {
  const failures = Object.values(result.results || {}).filter(entry => entry.failed).length;
  const completed = Math.max(0, result.checkedCount - failures);
  const parts = [
    completed ? "已检查 " + completed + " 款" : "",
    result.updatesFound ? "有新版 " + result.updatesFound + " 款" : "",
    failures ? failures + " 款检查失败" : "",
    result.skippedLocked ? "跳过 " + result.skippedLocked + " 款已锁定软件" : "",
  ].filter(Boolean);
  if (result.checkedCount === 0) parts.unshift("没有可自动检查的软件");
  else if (!failures && !result.updatesFound) parts.splice(1, 0, "未发现新版");
  return {failures, completed, message: parts.join("，")};
}

export function installationKind(app: AppEntry) {
  if (app.installKind === "msix" || app.source.msixFamily)
    return app.source.kind === "app_store" || app.source.resolvedBy === "mas_receipt" ? "Mac App Store 应用" : "Windows 应用包";
  if (app.installKind === "portable") return "便携版";
  if (app.installKind === "installer") return "安装版";
  return app.installKind === "pkg_manager" ? "包管理器" : "安装方式待确认";
}

export function installationOrigin(app: AppEntry) {
  const signals = app.exactSignals || [];
  if (signals.includes("install_channel:winget")) return "WinGet";
  if (signals.includes("manager_registration:homebrew_cask") || signals.includes("install_channel:homebrew"))
    return "由 Homebrew 管理，安装渠道未记录";
  if (signals.includes("package_receipt:app_store") || signals.includes("install_channel:app_store"))
    return "发现 App Store 收据，安装渠道未记录";
  if (signals.includes("package_signature:store")) return "商店签名，安装渠道未记录";
  return "未记录";
}

export function verifiedDeployment(app: AppEntry) {
  const channels: Record<string,string> = {
    github_release: "GitHub Releases", winget: "WinGet", winget_manifest: "厂商安装包", lan_peer: "配对电脑", private_vault: "私有备份"
  };
  const signal = (prefix: string) => app.exactSignals?.find(s => s.startsWith(prefix))?.slice(prefix.length);
  const key = signal("verified_deployment:");
  if (!key || !Object.hasOwn(channels, key)) return;
  const operation = signal("deployment_operation:");
  const action = operation === "update" ? "经 AppSync 更新" : operation === "install" ? "经 AppSync 安装" : "AppSync 已核验";
  return { action, channel: channels[key], packageId: signal("deployment_package:") };
}

export function sourceRemoved(app: AppEntry) {
  return app.source?.resolvedBy === "manual_user" && app.source.kind === "unknown";
}

export function canBatchIdentify(app: AppEntry) {
  return !app.customLocked && !app.locationUnavailable && app.sourceStatus !== "identified" &&
    app.source?.resolvedBy !== "manual_user";
}

export function downloadSource(app: AppEntry) {
  const s = app.source;
  if (s.resolvedBy === "product_catalog" && s.wingetId === "Tencent.TIM") {
    return { prefix: "厂商安装包候选", address: "https://tim.qq.com/download.html", label: "腾讯 TIM 官方下载页" };
  }
  const candidate = /^ai/i.test(s.resolvedBy?.trim() || "");
  const prefix = s.kind === "metadata_web" ? "登记网站，待核验"
    : candidate ? "AI 建议，待确认" : s.resolvedBy?.startsWith("manual") ? "手动指定"
    : s.resolvedBy === "product_catalog" ? "厂商安装包候选"
    : s.githubRepo || s.wingetId ? "下载候选"
    : s.kind === "app_store" || s.resolvedBy === "mas_receipt" ? "Mac App Store 应用"
    : s.msixFamily ? "Windows 应用包"
    : s.downloadPageUrl ? "下载页"
    : s.resolvedBy === "registry_url" ? "登记网站"
    : s.homepageUrl ? "产品网站" : "获取方式";
  const address = s.githubRepo ? "https://github.com/" + s.githubRepo :
    s.wingetId || s.downloadPageUrl || s.homepageUrl || "";
  const label = s.githubRepo ? "GitHub · " + s.githubRepo :
    s.wingetId?.startsWith("brew:") ? "Homebrew · " + s.wingetId.slice(5) :
    s.wingetId ? (s.resolvedBy === "product_catalog" ? "WinGet 目录 · " : "WinGet · ") + s.wingetId : address || s.msixFamily || "";
  return { prefix, address, label };
}

// A list only needs enough context to recognize the product. Keep full
// links and installation evidence in the detail view.
export function inventoryCaption(app: AppEntry) {
  if (app.locationUnavailable) return "原位置失效 · 请核对程序路径";
  const s = app.source;
  const kind = installationKind(app);
  const deployment = verifiedDeployment(app);
  if (deployment) return [kind, deployment.action, deployment.channel].join(" · ");
  if (s.msixFamily || app.installKind === "msix") return [kind, app.publisher].filter(Boolean).join(" · ");
  if (sourceRemoved(app)) return kind + " · 已移除下载来源";
  if (s.shareCode || s.kind === "cloud_share") return kind + " · 网盘来源，详见软件详情";
  const download = downloadSource(app);
  if (s.kind === "metadata_web" || s.resolvedBy === "review_required" || /^ai/i.test(s.resolvedBy?.trim() || "")) {
    return [kind, s.resolvedBy === "review_required" ? "下载来源待确认" : download.prefix, app.publisher].filter(Boolean).join(" · ");
  }
  if (s.githubRepo || s.wingetId) {
    if (s.resolvedBy?.startsWith("manual")) return kind + " · 手动指定 · " + download.label;
    if (s.githubRepo) return kind + " · GitHub 候选仓库 · " + s.githubRepo;
    if (s.wingetId?.startsWith("brew:")) return kind + " · Homebrew 候选包 · " + s.wingetId.slice(5);
    if (s.resolvedBy === "product_catalog") return kind + " · 厂商安装包候选 · " + s.wingetId;
    return kind + " · WinGet 候选包 · " + s.wingetId;
  }
  const address = s.downloadPageUrl || s.homepageUrl;
  if (address) {
    try {
      const url = new URL(address);
      if (url.protocol === "https:" && !url.username && !url.password)
        return [kind, download.prefix, url.hostname.replace(/^www\./i, "")].join(" · ");
    } catch { /* Keep unverified text out of the list. */ }
  }
  const publisher = app.publisher || (app.signerSubject && "证书署名 " + app.signerSubject);
  return [kind, "下载来源未知", publisher].filter(Boolean).join(" · ");
}

export function sourceHint(app: AppEntry) {
  const s = app.source;
  if (sourceRemoved(app)) return "批量查源会跳过此软件，可在详情中重新指定来源";
  if (s?.kind === "metadata_web") return "登记网站待核验";
  if (s?.resolvedBy?.startsWith("manual")) return "手动指定只改变下载来源";
  if (app.sourceStatus !== "identified") return "可在软件详情中核对或指定下载来源";
  if (s.msixFamily) return "已识别应用包，原安装渠道见详情";
  if (s.githubRepo || s.wingetId) return "候选来源用于下载或更新，原安装渠道见详情";
  return "仅有网站信息，需前往网站核对";
}

export function channelLabel(item: DiffItem, isMac: boolean) {
  const app = item.remoteApp;
  if (item.installBlockedReason) return item.installBlockedReason;
  if (!canInstall(item) || !app) return "请核对来源";
  const s = app.source;
  if (item.installChannel === "lan_peer") return "便携版 · 局域网直传";
  if (item.installChannel === "microsoft_store") return "Microsoft Store · 在商店中获取";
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
  if (row.kind === "microsoft_store") return "只打开商店产品页。请在 Microsoft Store 核对发布者、价格和可用版本，再决定是否获取";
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
  return !canInstall(item) ? 2 : canBatchInstall(item) ? 0 : 1;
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

export function afterUninstaller(result: StandardUninstallResult, storeOnly: boolean) {
  if (result.exitCode === 3010 || result.exitCode === 1641) return "restart";
  if (result.skipped) return "plan";
  if (!storeOnly && result.reviewPending) return "review_error";
  if (!result.success) return "plan";
  return storeOnly ? "finished" : "scan";
}

export function peerIconKey(machine: string, appId: string) {
  return "peer:" + machine + ":" + appId;
}

export type ComparisonMode = "select" | "live" | "inventory";

export function comparisonRequestAction(pending: { machineId: string; mode: ComparisonMode } | null,
  machineId: string, mode: ComparisonMode) {
  if (pending?.machineId !== machineId) return "start";
  if (mode === "inventory") return "queue";
  return mode === "live" && pending.mode !== "live" ? "start" : "keep";
}

// The pairing response is available before a disk read of every saved
// device. Keep the selector mounted as soon as the comparison can appear.
export function includePairedDevice(devices: MachineSummary[], peer: PeerConnectResult): MachineSummary[] {
  if (!peer.success || !peer.machineId || devices.some(d => d.machineId === peer.machineId)) return devices;
  return [...devices, {
    machineId: peer.machineId, machineName: peer.machineName, appCount: peer.appCount,
    isCurrent: false, updatedAt: "", refreshMode: peer.mode === "public_relay" ? "relay" : undefined,
  }];
}

export function comparisonRefresh(mode: MachineSummary["refreshMode"]) {
  if (mode === "direct") return {
    live: true, label: "刷新清单", title: "重新扫描本机，并向对方电脑获取最新清单",
    hint: "快照不会实时更新。点击「刷新清单」可重新扫描两台电脑。",
  };
  const renew = mode === "relay" ? "请在「配对与共享」使用新的公网配对码。"
    : mode === "cloud" ? "请对方先同步到云仓，再点击「同步云仓」。"
    : mode === "incoming" ? "请对方开启共享并刷新清单。"
    : mode === "saved" ? "请重新配对。" : "请在「配对与共享」核对连接。";
  return {
    live: false, label: "刷新本机", title: "只扫描本机，与已保存的对方清单比较",
    hint: "对方快照已保存在本机，不会实时更新。「刷新本机」只扫描这台电脑。要获取对方的新清单，" + renew,
  };
}

export function snapshotTime(value?: string) {
  const date = value ? new Date(value) : null;
  if (!date || !Number.isFinite(date.getTime())) return "时间未知";
  return date.toLocaleString("zh-CN", {
    year: "numeric", month: "numeric", day: "numeric", hour: "2-digit", minute: "2-digit", hourCycle: "h23",
  });
}

export function packageScanNotice(local: boolean, remote: boolean) {
  if (!local && !remote) return "";
  const who = local && remote ? "两台电脑均" : local ? "本机" : "对方电脑";
  return who + "未能读取 Windows 打包应用，差异清单可能不完整。请在对应电脑重新扫描。";
}

// Keep only the failure for each device's current snapshot, never its app list.
// Reopening the device and rescanning locally both reuse the saved snapshot.
export type SnapshotFailure = { updatedAt: string; message: string };

export function trackSnapshotRefresh(next: DiffResult, failures: Map<string, SnapshotFailure>): DiffResult {
  const { remoteMachineId: id, remoteUpdatedAt: updatedAt, refreshError } = next;
  const previous = failures.get(id);
  if (next.freshness === "live" || !updatedAt) {
    failures.delete(id);
  } else if (refreshError) {
    failures.set(id, { updatedAt, message: refreshError });
  } else if (previous?.updatedAt === updatedAt) {
    return { ...next, refreshError: previous.message };
  } else {
    failures.delete(id);
  }
  return next;
}

export function createShareStatusLoader(read: () => Promise<ShareStatus>, publish: (status: ShareStatus) => void) {
  let version = 0;
  let writing = false;
  return {
    async poll(isActive: () => boolean) {
      if (writing) return;
      const request = version;
      const status = await read();
      if (request === version && isActive()) publish(status);
    },
    async update(write: () => Promise<ShareStatus>) {
      if (writing) return;
      writing = true;
      ++version;
      try {
        const status = await write();
        publish(status);
        return status;
      } finally {
        writing = false;
      }
    },
  };
}

export function settlingInstallBatch(batch: InstallBatchState) {
  return batch.running && batch.completed === batch.total;
}

// A row can be verified while the native batch still owns the installation
// lock. Wait for the final inventory before offering actions on its results.
export function installActionNotice(batch: InstallBatchState | null) {
  if (!batch?.running) return "";
  return settlingInstallBatch(batch) ? "正在刷新本机清单，请稍候。" : "请等待当前安装或更新任务结束。";
}

export function sameInstallBatch(previous: InstallBatchState | null, next: InstallBatchState) {
  return !!previous && previous.startedAt === next.startedAt && previous.finishedAt === next.finishedAt &&
    previous.running === next.running && previous.total === next.total && previous.completed === next.completed &&
    previous.refreshError === next.refreshError && previous.succeeded === next.succeeded && previous.failed === next.failed && previous.tasks.length === next.tasks.length &&
    previous.tasks.every((task, index) => {
      const updated = next.tasks[index];
      return task.appId === updated.appId && task.displayName === updated.displayName && task.status === updated.status &&
        task.progress === updated.progress && task.message === updated.message && task.channel === updated.channel &&
        task.verifiedAppId === updated.verifiedAppId && task.unpacked === updated.unpacked && task.targetPath === updated.targetPath &&
        task.detectedAppId === updated.detectedAppId && task.detectedVersion === updated.detectedVersion &&
        task.expectedVersion === updated.expectedVersion && task.sha256 === updated.sha256 && task.signer === updated.signer;
    });
}

export function working(task?: InstallTask) {
  return !!task && !["done", "failed", "cancelled", "unverified", "opened_browser", "opened_store"].includes(task.status);
}

export function taskOutcome(batch: InstallBatchState) {
  if (batch.running) return "running";
  if (batch.refreshError || batch.tasks.some(t => t.status === "unverified")) return "review";
  if (batch.failed || batch.tasks.some(t => t.status === "failed")) return "failed";
  if (batch.tasks.some(t => t.status === "opened_browser" || t.status === "opened_store")) {
    return batch.tasks.every(t => !!t.detectedAppId) ? "detected" : "manual";
  }
  if (batch.tasks.some(t => t.status === "cancelled")) return "cancelled";
  return batch.total > 0 && batch.succeeded === batch.total ? "verified" : "review";
}

export function batchSummary(batch: InstallBatchState) {
  const counts = new Map<string, number>();
  for (const t of batch.tasks) {
    const external = t.status === "opened_store" || t.status === "opened_browser";
    const key = external ? t.detectedAppId ? "detected" : "opened_browser" : t.status;
    counts.set(key, (counts.get(key) || 0) + 1);
  }
  const results = [["done","已验证"],["detected","本机已识别"],["opened_browser","需手动安装"],["unverified","待复核"],["failed","失败"],["cancelled","已取消"]];
  return results.filter(([key]) => counts.has(key)).map(([key,label]) => label + " " + counts.get(key)).join(" · ") || "等待处理";
}
