import { useLayoutEffect, useRef, useSyncExternalStore, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { CheckCircle2, Info, ShieldAlert, X } from "lucide-react";

// A native modal makes the rest of the document inert. Put feedback in the
// same top layer, including when a confirmation opens over another sheet.
const stack: HTMLDialogElement[] = [];
const subscribers = new Set<() => void>();
const currentSheet = () => stack.at(-1);
function subscribe(fn: () => void) {
  subscribers.add(fn);
  return () => { subscribers.delete(fn); };
}

interface SheetProps {
  children: ReactNode;
  label: string;
  width: number;
  onClose: () => void;
  busy?: boolean;
  dismissOutside?: boolean;
}

export function Sheet({children, label, width, onClose, busy, dismissOutside}: SheetProps) {
  const ref = useRef<HTMLDialogElement>(null);
  const outside = useRef(false);
  useLayoutEffect(() => {
    const el = ref.current!;
    el.showModal();
    stack.push(el);
    subscribers.forEach(fn => fn());
    return () => {
      el.close();
      const i = stack.indexOf(el);
      if (i !== -1) stack.splice(i, 1);
      subscribers.forEach(fn => fn());
    };
  }, []);
  return (
    <dialog ref={ref} className="app-sheet" aria-label={label} style={{width}}
      onCancel={event => { event.preventDefault(); if (!busy) onClose(); }}
      onPointerDown={event => { outside.current = event.target === event.currentTarget; }}
      onClick={event => {
        if (dismissOutside && !busy && outside.current && event.target === event.currentTarget) onClose();
        outside.current = false;
      }}>
      {children}
    </dialog>
  );
}

export type Notice = { type: "ok" | "err" | "info"; text: string };

export function Feedback({notice, close}: { notice: Notice; close: () => void }) {
  const sheet = useSyncExternalStore(subscribe, currentSheet);
  const error = notice.type === "err";
  const alert = (
    <div className="app-feedback apple-glass flex items-start gap-2 rounded-[14px] px-3.5 py-2.5 text-xs font-medium leading-relaxed"
      role={error ? "alert" : "status"}>
      {error ? <ShieldAlert size={16} className="mt-px shrink-0 text-[var(--danger)]"/> :
        notice.type === "info" ? <Info size={16} className="mt-px shrink-0 text-[var(--accent)]"/> :
        <CheckCircle2 size={16} className="mt-px shrink-0 text-[var(--ok)]"/>}
      <span className="min-w-0 select-text break-words">{notice.text}</span>
      <button type="button" className="apple-press -my-1 -mr-1 grid shrink-0 place-items-center rounded-full text-[var(--ink-secondary)] hover:bg-[var(--bg-hover)]" aria-label="关闭提示" onClick={close}>
        <X size={14}/>
      </button>
    </div>
  );
  return sheet ? createPortal(alert, sheet) : alert;
}
