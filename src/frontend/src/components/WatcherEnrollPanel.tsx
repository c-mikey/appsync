import { useEffect, useRef, useState, type FormEvent } from "react";
import { ChevronDown, FilePlus2, Loader2, RefreshCw, Trash2, X } from "lucide-react";
import { api } from "../api";
import type { AppEntry, CapturedEvent, InspectExeResult, WatcherStatus } from "../types";
import { readableVersion } from "../workflow";
import { Sheet } from "./Sheet";

interface Props {
  isMac: boolean;
  pendingEnrollPath?: string;
  onClearPendingEnroll: () => void;
  onEnrolled: (app: AppEntry, known: boolean) => void;
  onNotify: (type: "ok" | "err", text: string) => void;
  onReviewChange: (open: boolean) => void;
}

const quiet = "text-xs leading-relaxed text-[var(--ink-secondary)]";
const secondary = "apple-press rounded-lg bg-[var(--bg-surface-alt)] px-3.5 py-2 text-xs font-medium disabled:opacity-50";
const primary = "apple-press inline-flex shrink-0 items-center gap-1.5 rounded-lg bg-[var(--accent-fill)] px-3.5 py-2 text-xs font-semibold text-white disabled:opacity-50";
const labels: Record<CapturedEvent["kind"], string> = {
  download_detected: "下载文件", portable_extracted: "新增文件夹",
  registry_installed: "新增安装记录", manual_enrolled: "手动添加", cloud_link_captured: "网盘链接",
};
const errorText = (error: unknown) => error instanceof Error ? error.message : String(error);

export function WatcherEnrollPanel({
  isMac, pendingEnrollPath, onClearPendingEnroll, onEnrolled, onNotify, onReviewChange,
}: Props) {
  const [status, setStatus] = useState<WatcherStatus | null>(null);
  const [statusError, setStatusError] = useState("");
  const [menu, setMenu] = useState<boolean | null>(null);
  const [operation, setOperation] = useState<"toggle" | "menu" | "dismiss" | null>(null);
  const [picking, setPicking] = useState(false);
  const [inspecting, setInspecting] = useState<InspectExeResult | null>(null);
  const [name, setName] = useState("");
  const [enrolling, setEnrolling] = useState(false);
  const [failed, setFailed] = useState("");
  const [removing, setRemoving] = useState<CapturedEvent | null>(null);
  const revision = useRef(0);
  const selecting = useRef(false);
  const busy = !!operation;
  const reviewing = !!(inspecting || picking || removing);
  const events = status?.recentEvents || [];

  async function refresh() {
    const id = ++revision.current;
    const [st, cm] = await Promise.allSettled([api.getWatcherStatus(), isMac ? Promise.resolve(false) : api.isContextMenuInstalled()]);
    if (id !== revision.current) return;
    if (st.status === "fulfilled") {
      setStatus(st.value);
      setStatusError("");
    } else {
      setStatusError("暂时无法读取记录，请刷新重试。" + errorText(st.reason));
    }
    setMenu(cm.status === "fulfilled" ? cm.value : null);
  }

  useEffect(() => {
    onReviewChange(reviewing);
    return () => onReviewChange(false);
  }, [reviewing, onReviewChange]);

  useEffect(() => {
    if (busy || reviewing) return;
    let live = true;
    let timer: ReturnType<typeof setTimeout>;
    async function poll(first = false) {
      if (first || !document.hidden) await refresh();
      if (live) timer = setTimeout(() => void poll(), 8000);
    }
    void poll(true);
    return () => { live = false; ++revision.current; clearTimeout(timer); };
  }, [busy, reviewing, isMac]);

  async function choose(path?: string) {
    if (selecting.current) return;
    selecting.current = true;
    setPicking(true);
    try {
      const result = path ? await api.inspectExePath(path) : await api.pickExeForEnroll();
      if (result) {
        setInspecting(result);
        setFailed("");
        setName(result.suggestedName);
      }
    } catch (e) {
      onNotify("err", errorText(e));
    } finally {
      if (path) onClearPendingEnroll();
      selecting.current = false;
      setPicking(false);
    }
  }

  useEffect(() => {
    if (pendingEnrollPath && !reviewing) void choose(pendingEnrollPath);
  }, [pendingEnrollPath, reviewing]);

  async function change(task: NonNullable<typeof operation>) {
    if (operation) return;
    ++revision.current;
    setOperation(task);
    try {
      if (task === "menu" && menu !== null) {
        setMenu(await api.toggleContextMenu(!menu));
      } else if (task === "toggle" && status) {
        setStatus(await api.toggleWatcher(!status.running));
      } else if (task === "dismiss" && removing) {
        setStatus(await api.dismissWatcherEvent(removing.id));
        setRemoving(null);
        onNotify("ok", "已删除这条本机记录");
      }
    } catch (err) {
      onNotify("err", errorText(err));
    } finally {
      setOperation(null);
    }
  }

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (!inspecting || enrolling || failed || picking) return;
    setEnrolling(true);
    try {
      const added = await api.confirmManualEnroll(inspecting.confirmationId, inspecting.alreadyKnown ? "" : name.trim());
      setInspecting(null);
      onEnrolled(added, inspecting.alreadyKnown);
    } catch (e) {
      // A confirmation is single-use, even when the file or its metadata changed.
      setFailed(errorText(e));
    } finally {
      setEnrolling(false);
    }
  }

  return (
    <div className="space-y-5 pb-6">
      <div className="flex items-center justify-between gap-4">
        <div>
          <h2 className="text-lg font-semibold">手动添加与本机记录</h2>
          <p className={quiet}>扫描遗漏了软件？选择已安装的{isMac ? "应用（.app）" : "主程序（.exe）"}，请勿选择安装包。</p>
        </div>
        <button className={primary} disabled={picking} onClick={() => void choose()}>
          {picking ? <Loader2 className="animate-spin" size={15}/> : <FilePlus2 size={15}/>}
          {picking ? "正在读取…" : isMac ? "选择应用…" : "选择主程序…"}
        </button>
      </div>
      <div className="apple-surface divide-y divide-[var(--border-hairline)] rounded-[15px] px-4">
        <label className="flex items-center justify-between gap-6 py-3">
          <span>
            <span className="block text-[13px] font-medium">自动记录{isMac ? "下载" : "下载和安装活动"}</span>
            <span className={quiet}>
              {statusError ? "状态未知。" : !status ? "正在读取状态…" : status.running ?
                (status.enableCloudLinkClip ? "已开启，也会记录复制的网盘链接和提取码。" : "已开启，不读取剪贴板。") :
                "已暂停，仍可手动添加软件。"}
              只保留最近 200 条记录，仅在本机可见。
            </span>
          </span>
          <input type="checkbox" className="settings-switch shrink-0" role="switch" aria-label="自动记录本机活动"
            checked={!!status?.running} disabled={!status || !!statusError || busy} onChange={() => void change("toggle")}/>
        </label>
        {!isMac && <label className="flex items-center justify-between gap-6 py-3">
          <span>
            <span className="block text-[13px] font-medium">在资源管理器右键菜单中显示</span>
            <span className={quiet}>{menu === null && status ? "暂时无法读取右键菜单状态，请刷新重试。" : "右键单击 .exe 文件，即可在 AppSync 核对并添加。"}</span>
          </span>
          <input type="checkbox" className="settings-switch shrink-0" role="switch" aria-label="在资源管理器右键菜单中显示"
            checked={!!menu} disabled={menu === null || busy} onChange={() => void change("menu")}/>
        </label>}
      </div>
      <section aria-label="最近记录">
        <div className="mb-1.5 flex items-center justify-between">
          <h3 className="text-[13px] font-semibold">最近记录{events.length > 0 && " · " + events.length}</h3>
          <button onClick={() => void refresh()} disabled={busy} className="inline-flex min-h-8 items-center gap-1.5 rounded-md px-2 text-xs font-medium text-[var(--accent)]">
            <RefreshCw size={13}/>刷新记录
          </button>
        </div>
        {(statusError || status?.storageError) && <p role="alert" className="mb-3 break-words text-xs text-[var(--danger)]">{statusError || status?.storageError}</p>}
        <div className="apple-surface divide-y divide-[var(--border-hairline)] rounded-[15px] px-4">
          {events.map(ev => <RecordRow key={ev.id} record={ev} remove={() => setRemoving(ev)}/>)}
          {!events.length && !statusError && <div className="py-9 text-center">
            <p className="text-[13px] font-medium">{!status ? "正在读取…" : status.running ? "暂无记录" : "自动记录已暂停"}</p>
            <p className={quiet}>{status?.running ? "新记录会出现在这里。下载文件本身不能证明软件已安装。" :
              "本机软件清单和两台电脑的差异对比仍可正常使用。"}</p>
          </div>}
        </div>
      </section>
      {inspecting && <Sheet label="添加本机软件" width={468} onClose={() => setInspecting(null)} busy={enrolling || picking}>
        <form onSubmit={submit} className="apple-glass animate-quicklook max-h-[88vh] overflow-auto rounded-[20px] p-5">
          <div className="mb-4 flex items-center justify-between gap-3">
            <h2 className="text-base font-semibold">{inspecting.alreadyKnown ? "已在本机软件中" : "添加到本机软件"}</h2>
            <button type="button" aria-label="取消添加" disabled={enrolling || picking} onClick={() => setInspecting(null)}
              className="rounded-full bg-[var(--bg-surface-alt)] p-1.5 text-[var(--ink-secondary)]"><X size={16}/></button>
          </div>
          {inspecting.alreadyKnown ? <p className={quiet}>已找到相同位置的程序，将打开现有详情，不会重复添加。</p> :
            <label className="mb-3 block text-xs text-[var(--ink-secondary)]">软件名称
              <input value={name} maxLength={100} placeholder={inspecting.suggestedName}
                disabled={enrolling || !!failed} onChange={e => setName(e.target.value)}
                className="mt-1.5 w-full rounded-[10px] border border-[var(--border-hairline)] bg-[var(--bg-surface)] px-3 py-2 text-sm text-[var(--ink-primary)]"/>
            </label>}
          <div className="mt-3 space-y-1.5 rounded-[12px] bg-[var(--bg-surface-alt)] p-3 text-xs leading-relaxed">
            <p className="break-words font-medium">{inspecting.suggestedName} · {readableVersion(inspecting.version)}</p>
            {inspecting.publisher && <p className="break-words">发布者信息　{inspecting.publisher}</p>}
            <p className="select-text break-all text-[var(--ink-secondary)]">{inspecting.displayPath}</p>
          </div>
          {!inspecting.alreadyKnown && <p className={"mt-2 " + quiet}>只添加到清单，不运行或移动文件。下载来源可在详情中核对。</p>}
          {failed && <p role="alert" className="mt-3 break-words text-xs leading-relaxed text-[var(--danger)]">{failed}</p>}
          <div className="mt-5 flex justify-end gap-2">
            <button type="button" disabled={enrolling || picking} className={secondary} onClick={() => setInspecting(null)}>取消</button>
            {failed ? <button type="button" disabled={picking} className={primary} onClick={() => void choose()}>重新选择…</button> :
              <button type="submit" disabled={enrolling} className={primary}>
                {enrolling && <Loader2 size={14} className="animate-spin"/>}
                {enrolling ? "正在核对清单…" : inspecting.alreadyKnown ? "查看详情" : "确认添加"}
              </button>}
          </div>
        </form>
      </Sheet>}

      {removing && <Sheet label="删除本机记录" width={410} onClose={() => setRemoving(null)} busy={busy}>
        <section className="apple-glass max-h-[85vh] overflow-auto rounded-[20px] p-5">
          <h3 className="break-all text-base font-semibold">删除「{removing.appName || removing.fileName || "此项目"}」的记录？</h3>
          <p className={"mt-2 " + quiet}>这条记录将从本机历史中永久移除。已下载的文件和软件清单不受影响。</p>
          <div className="mt-5 flex justify-end gap-2">
            <button disabled={busy} className={secondary} onClick={() => setRemoving(null)}>取消</button>
            <button disabled={busy} className="apple-press rounded-lg bg-[var(--danger)] px-3.5 py-2 text-xs font-semibold text-white" onClick={() => void change("dismiss")}>删除记录</button>
          </div>
        </section>
      </Sheet>}
    </div>
  );
}

function RecordRow({ record, remove }: {record: CapturedEvent; remove: () => void}) {
  const stamp = new Date(record.timestamp);
  const title = record.appName || record.fileName || labels[record.kind] || "本机活动";
  const date = Number.isFinite(stamp.valueOf()) ? stamp.toLocaleString("zh-CN", { dateStyle: "short", timeStyle: "short" }) : "";
  return <div className="flex items-start justify-between gap-3 py-3">
    <div className="min-w-0 flex-1 text-xs">
      <div className="flex items-baseline gap-3">
        <span className="truncate text-[13px] font-medium" title={title}>{title}</span>
        <span className="shrink-0 text-[var(--ink-secondary)]">{labels[record.kind] || "本机活动"}　{date}</span>
      </div>
      {record.displayPath && <p className="mt-1 select-text truncate text-[var(--ink-secondary)]" title={record.displayPath}>{record.displayPath}</p>}
      {(record.sourceUrl || record.shareCode) && <details className="mt-0.5">
        <summary className="inline-flex min-h-7 cursor-pointer list-none items-center gap-1 text-[var(--accent)]">
          {record.sourceDomain || "下载地址"} · 查看链接{record.shareCode && "和提取码"}<ChevronDown size={12}/>
        </summary>
        <p className="select-text break-all leading-relaxed">{record.sourceUrl}</p>
        {record.shareCode && <p className="select-text leading-relaxed">提取码　{record.shareCode}</p>}
      </details>}
    </div>
    <button title="删除本机记录" aria-label={"删除记录 " + title} onClick={remove}
      className="apple-press shrink-0 rounded-lg p-2 text-[var(--ink-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--danger)]"><Trash2 size={15}/></button>
  </div>;
}
