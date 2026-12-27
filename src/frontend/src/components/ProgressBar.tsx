export function ProgressBar({label, value}: {label: string; value: number}) {
  const percent = Number.isFinite(value) ? Math.min(100, Math.max(0, value)) : 0;
  return (
    <div role="progressbar" aria-label={label} aria-valuenow={percent}
      className="mt-2.5 h-1.5 w-full overflow-hidden rounded-full bg-[var(--bg-surface-alt)]">
      <div className="h-full rounded-full bg-[var(--accent)] transition-[width] duration-300"
        style={{width: percent + "%"}}/>
    </div>
  );
}
