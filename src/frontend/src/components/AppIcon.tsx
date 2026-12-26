import React from "react";

const MONOGRAM_PALETTE = [
  "linear-gradient(145deg, #2c2c2e, #1c1c1e)",
  "linear-gradient(145deg, #007aff, #0051c7)",
  "linear-gradient(145deg, #34c759, #248a3d)",
  "linear-gradient(145deg, #ff9500, #c93400)",
  "linear-gradient(145deg, #5856d6, #3634a3)",
  "linear-gradient(145deg, #32ade6, #0071a4)",
  "linear-gradient(145deg, #636366, #3a3a3c)",
];

function hashString(s: string): number {
  let h = 0;
  for (let i = 0; i < s.length; i++) {
    h = (h * 31 + s.charCodeAt(i)) | 0;
  }
  return Math.abs(h);
}

interface Props {
  name: string;
  iconDataUrl?: string;
  size?: "sm" | "md" | "lg";
}

export function AppIcon({ name, iconDataUrl, size = "md" }: Props) {
  const [failedIconUrl, setFailedIconUrl] = React.useState<string>();
  const dims =
    size === "lg"
      ? "h-12 w-12 rounded-[13px] text-base"
      : size === "sm"
      ? "h-8 w-8 rounded-[9px] text-xs"
      : "h-10 w-10 rounded-[10px] text-sm";

  if (iconDataUrl && iconDataUrl !== failedIconUrl) {
    return (
      <div
        className={`flex shrink-0 items-center justify-center overflow-hidden ${dims}`}
        style={{
          background: "var(--bg-surface-alt)",
          boxShadow: "inset 0 0 0 1px var(--border-hairline), 0 1px 2px rgba(0,0,0,0.06)",
        }}
      >
        <img
          key={iconDataUrl}
          src={iconDataUrl}
          alt={name}
          className="h-full w-full object-cover"
          draggable={false}
          onError={() => setFailedIconUrl(iconDataUrl)}
        />
      </div>
    );
  }

  const ch = (Array.from(name.trim())[0] || "?").toUpperCase();
  const bg = MONOGRAM_PALETTE[hashString(name) % MONOGRAM_PALETTE.length];

  return (
    <div
      title="未取得可用的程序图标，显示名称首字"
      className={`flex shrink-0 items-center justify-center font-semibold text-white select-none ${dims}`}
      style={{
        background: bg,
        boxShadow: "0 2px 8px rgba(0,0,0,0.12), inset 0 1px 0 rgba(255,255,255,0.22)",
      }}
    >
      {ch}
    </div>
  );
}
