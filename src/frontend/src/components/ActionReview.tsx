import { Sheet } from "./Sheet";
import { useState } from "react";
import { Loader2, X } from "lucide-react";
export interface Review {
  title: string;
  details: string;
  confirm: string;
  execute: () => Promise<void>;
  singleUse?: boolean;
}

export function ActionReview({ review, close }: { review: Review; close: () => void }) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  async function submit() {
    if (busy || (review.singleUse && error)) return;
    setBusy(true);
    setError("");
    try {
      await review.execute();
      close();
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
      setBusy(false);
    }
  }
  return (
    <Sheet label={review.title} width={512} onClose={close} busy={busy}>
      <section
        className="apple-glass animate-quicklook flex max-h-[85vh] w-full max-w-lg flex-col gap-4 rounded-[22px] p-5">
        <div className="flex items-center justify-between gap-4">
          <h3 id="review-title" className="text-base font-semibold">{review.title}</h3>
          <button type="button" aria-label="关闭" onClick={close} disabled={busy} className="apple-press p-1"><X size={16} /></button>
        </div>
        <p className="overflow-y-auto whitespace-pre-line break-words text-xs leading-relaxed" style={{color:"var(--ink-secondary)"}}>{review.details}</p>
        {error && <p role="alert" className="min-h-0 overflow-auto break-words text-xs leading-relaxed" style={{color:"var(--danger)"}}>{error}</p>}
        <div className="flex shrink-0 justify-end gap-2 text-xs font-semibold">
          <button onClick={close} disabled={busy} className="apple-press rounded-full px-4 py-2" style={{background:"var(--bg-surface-alt)"}}>{error && review.singleUse ? "返回详情" : "取消"}</button>
          {!(error && review.singleUse) && <button onClick={submit} disabled={busy}
            className="apple-press inline-flex items-center gap-1.5 rounded-full px-4 py-2 text-white disabled:opacity-50" style={{background:"var(--accent-fill)"}}>
            {busy && <Loader2 size={14} className="animate-spin" />}
            {busy ? "正在处理…" : review.confirm}
          </button>}
        </div>
      </section>
    </Sheet>
  );
}
