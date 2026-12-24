import React from "react";

interface Props {
  progress: number; // 0..100
  size?: number;
}

export function CircularProgress({ progress, size = 26 }: Props) {
  const pct = Math.max(6, Math.min(100, progress));
  const r = 10;
  const c = 2 * Math.PI * r;
  const offset = c * (1 - pct / 100);

  return (
    <svg width={size} height={size} viewBox="0 0 24 24" className="shrink-0">
      <circle
        cx="12"
        cy="12"
        r={r}
        fill="none"
        stroke="var(--border-strong)"
        strokeWidth="2.2"
      />
      <circle
        cx="12"
        cy="12"
        r={r}
        fill="none"
        stroke="var(--accent)"
        strokeWidth="2.2"
        strokeDasharray={c}
        strokeDashoffset={offset}
        strokeLinecap="round"
        transform="rotate(-90 12 12)"
        style={{ transition: "stroke-dashoffset 260ms ease" }}
      />
      <rect x="9.3" y="9.3" width="5.4" height="5.4" rx="1.2" fill="var(--accent)" />
    </svg>
  );
}
