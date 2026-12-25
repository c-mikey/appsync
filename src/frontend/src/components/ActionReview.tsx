import { useEffect, useState } from "react";
import { Loader2, X } from "lucide-react";
import type { DiffItem } from "../types";
import { channelLabel, statusNames } from "../workflow";

export interface Review {
  title: string;
  details: string;
  confirm: string;
  items?: DiffItem[];
  execute: (selected: DiffItem[]) => Promise<void>;
}

export function ActionReview({ review, isMac, close }: { review: Review; isMac: boolean; close: () => void }) {
  const [selected, setSelected] = useState(() => new Set(review.items?.map(i => i.appId)));
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  useEffect(() => {
    function escape(e: KeyboardEvent) {
      if (e.key === "Escape") {
        e.stopImmediatePropagation();
        if (!busy) close();
      }
    }
    window.addEventListener("keydown", escape, true);
    return () => window.removeEventListener("keydown", escape, true);
  }, [close, busy]);
  async function submit() {
    if (busy) return;
    setBusy(true);
    setError("");
    try {
      await review.execute(review.items?.filter(i => selected.has(i.appId)) || []);
      close();
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
      setBusy(false);
    }
  }
  return (
    <div className="fixed inset-0 z-[80] flex items-center justify-center bg-black/35 p-5 backdrop-blur-sm" onClick={() => !busy && close()}>
      <section role="dialog" aria-modal="true" aria-labelledby="review-title" onClick={e => e.stopPropagation()}
        className="apple-glass animate-quicklook flex max-h-[85vh] w-full max-w-lg flex-col gap-4 rounded-[22px] p-5">
        <div className="flex items-center justify-between gap-4">
          <h3 id="review-title" className="text-base font-semibold">{review.title}</h3>
          <button type="button" aria-label="关闭" onClick={close} disabled={busy} className="apple-press p-1"><X size={16} /></button>
        </div>
        <p className="whitespace-pre-line break-words text-xs leading-relaxed" style={{color:"var(--ink-secondary)"}}>{review.details}</p>
        {review.items && (
          <div className="min-h-0 divide-y overflow-y-auto rounded-xl text-xs" style={{background:"var(--bg-surface-alt)"}}>
            {review.items.map(item => (
              <label key={item.appId} className="flex cursor-pointer items-start gap-3 px-4 py-3">
                <input type="checkbox" disabled={busy} checked={selected.has(item.appId)}
                  onChange={e => {
                    const next = new Set(selected);
                    if (e.target.checked) next.add(item.appId);
                    else next.delete(item.appId);
                    setSelected(next);
                  }} className="mt-1" />
                <div className="min-w-0 flex-1 break-words">
                  <div className="flex justify-between gap-2 font-semibold">
                    <span>{item.displayName}</span>
                    <span className="shrink-0">{statusNames[item.status]}</span>
                  </div>
                  <div className="mt-1 leading-relaxed" style={{color:"var(--ink-secondary)"}}>
                    {item.localApp && "本机 " + (item.localVersion || "未知") + " · "}
                    {item.installChannel === "website" ? "对方" : "目标"} {item.remoteVersion || "版本未知"} · {channelLabel(item, isMac)}
                    {item.installChannel === "website" && (
                      <div className="break-all">{item.remoteApp?.source.downloadPageUrl || item.remoteApp?.source.homepageUrl}</div>
                    )}
                    {item.installTargetPath && <div>{item.installChannel === "website" ? "后续操作" : "安装位置"} · {item.installTargetPath}</div>}
                  </div>
                </div>
              </label>
            ))}
          </div>
        )}
        {error && <p role="alert" className="break-words text-xs" style={{color:"var(--danger)"}}>{error}</p>}
        <div className="flex justify-end gap-2 text-xs font-semibold">
          <button onClick={close} disabled={busy} className="apple-press rounded-full px-4 py-2" style={{background:"var(--bg-surface-alt)"}}>取消</button>
          <button onClick={submit} disabled={busy || (!!review.items && !selected.size)}
            className="apple-press inline-flex items-center gap-1.5 rounded-full px-4 py-2 text-white disabled:opacity-50" style={{background:"var(--accent)"}}>
            {busy && <Loader2 size={14} className="animate-spin" />}
            {busy ? "正在处理…" : review.confirm + (review.items ? " (" + selected.size + ")" : "")}
          </button>
        </div>
      </section>
    </div>
  );
}
