import React from "react";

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
      <span
        className={`flex shrink-0 items-center justify-center overflow-hidden ${dims}`}
        style={{
          background: "var(--bg-surface-alt)",
          boxShadow: "inset 0 0 0 1px var(--border-hairline), 0 1px 2px rgba(0,0,0,0.06)",
        }}
      >
        <img
          key={iconDataUrl}
          src={iconDataUrl}
          alt=""
          className="h-full w-full object-contain"
          draggable={false}
          onError={() => setFailedIconUrl(iconDataUrl)}
        />
      </span>
    );
  }

  const ch = (Array.from(name.trim())[0] || "?").toUpperCase();


  return (
    <span
      title="未取得可用的程序图标，显示名称首字"
      className={`flex shrink-0 items-center justify-center font-semibold text-[var(--ink-secondary)] select-none ${dims}`}
      style={{
        background: "var(--bg-surface-alt)",
        boxShadow: "inset 0 0 0 1px var(--border-hairline)",
      }}
    >
      {ch}
    </span>
  );
}
