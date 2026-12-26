import React, { useEffect, useState } from "react";
import {
  Check,
  Copy,
  Globe,
  KeyRound,
  Laptop,
  Link2,
  Loader2,
  Power,
  Radar,
  ShieldCheck,
  Wifi,
  X,
} from "lucide-react";
import { api } from "../api";
import type { DiscoveredPeer, PeerConnectResult, ShareStatus } from "../types";

interface Props {
  onPairedSuccess: (res: PeerConnectResult) => void;
  onNotify: (type: "ok" | "err", text: string) => void;
  initialCode?: string;
  onClose: () => void;
}

export function PeerConnectPanel({ initialCode, onPairedSuccess, onNotify, onClose }: Props) {
  const [share, setShare] = useState<ShareStatus | null>(null);
  const [busyLAN, setBusyLAN] = useState(false);
  const [busyPublic, setBusyPublic] = useState(false);
  const [discovering, setDiscovering] = useState(false);
  const [lanPeers, setLanPeers] = useState<DiscoveredPeer[]>([]);
  const [inputCode, setInputCode] = useState(initialCode || "");
  const [connecting, setConnecting] = useState(false);
  const [copiedKey, setCopiedKey] = useState("");
  const [pinTarget, setPinTarget] = useState<DiscoveredPeer | null>(null);
  const [pinInput, setPinInput] = useState("");

  useEffect(() => {
    void api.getShareStatus().then(setShare).catch(() => {});
  }, []);

  useEffect(() => {
    if (!share?.waitingForPeer && !share?.hosting) return;
    const timer = setInterval(() => {
      void api.getShareStatus().then(setShare).catch(() => {});
    }, 2000);
    return () => clearInterval(timer);
  }, [share?.waitingForPeer, share?.hosting]);

  async function copyText(label: string, text: string) {
    if (!text) return;
    try { await navigator.clipboard.writeText(text); }
    catch { onNotify("err", "剪贴板不可用，请手动复制"); return; }
    setCopiedKey(label);
    setTimeout(() => setCopiedKey((c) => (c === label ? "" : c)), 2000);
    onNotify("ok", `已复制${label}`);
  }

  async function handleToggleLAN() {
    setBusyLAN(true);
    try {
      const st = share?.hosting ? await api.stopLANShare() : await api.startLANShare();
      setShare(st);
      onNotify("ok", st.hosting ? "已开启局域网共享" : "已关闭局域网共享");
    } catch (e: unknown) {
      onNotify("err", String(e));
    } finally {
      setBusyLAN(false);
    }
  }

  async function handleGeneratePublicCode() {
    setBusyPublic(true);
    try {
      const st = await api.createPublicPairCode("");
      setShare(st);
      onNotify("ok", "已生成公网加密快照配对码");
    } catch (e: unknown) {
      onNotify("err", String(e));
    } finally {
      setBusyPublic(false);
    }
  }

  async function handleDiscoverLAN() {
    setDiscovering(true);
    try {
      const list = await api.discoverLANPeers();
      setLanPeers(list);
      onNotify("ok", list.length ? `发现 ${list.length} 台附近电脑` : "局域网暂未发现其他已共享电脑");
    } catch (e: unknown) {
      onNotify("err", String(e));
    } finally {
      setDiscovering(false);
    }
  }

  async function handleConnectByCode(e: React.FormEvent) {
    e.preventDefault();
    if (!inputCode.trim()) return;
    setConnecting(true);
    try {
      const res = await api.connectByPairCode(inputCode.trim(), "");
      onPairedSuccess(res);
      onClose();
    } catch (err: unknown) {
      onNotify("err", String(err));
    } finally {
      setConnecting(false);
    }
  }

  async function handleConnectLANPeer(e: React.FormEvent) {
    e.preventDefault();
    if (!pinTarget || !pinInput.trim()) return;
    setConnecting(true);
    try {
      const res = await api.connectByLANPeer(pinTarget.ips, pinTarget.port, pinInput.trim());
      setPinTarget(null);
      setPinInput("");
      onPairedSuccess(res);
      onClose();
    } catch (err: unknown) {
      onNotify("err", String(err));
    } finally {
      setConnecting(false);
    }
  }

  return (
    <div
      onClick={onClose}
      className="fixed inset-0 z-40 flex items-center justify-center bg-black/30 p-5 backdrop-blur-[4px]"
    >
      <div
        onClick={(e) => e.stopPropagation()}
        className="apple-glass animate-quicklook flex max-h-[88vh] w-full max-w-[680px] flex-col overflow-hidden rounded-[22px]"
      >
        <div
          className="flex items-center justify-between border-b px-6 py-4"
          style={{ borderColor: "var(--border-hairline)" }}
        >
          <div>
            <h2 className="text-[16px] font-semibold tracking-tight" style={{ color: "var(--ink-primary)" }}>
              配对另一台电脑
            </h2>
            <p className="text-[11.5px]" style={{ color: "var(--ink-secondary)" }}>
              双方会交换设备名、软件名、版本、来源及图标。可在「本机软件」勾选「仅看共享清单」预览范围。请只与可信设备配对。
            </p>
          </div>
          <button
            onClick={onClose}
            className="apple-press rounded-full p-1.5"
            style={{ background: "var(--bg-surface-alt)", color: "var(--ink-secondary)" }}
          >
            <X className="h-4 w-4" />
          </button>
        </div>

        <div className="flex-1 space-y-4 overflow-auto p-6">
          <p className="text-xs leading-relaxed" style={{color: "var(--ink-secondary)"}}>
            使用或生成公网码会通过 ntfy.sh 交换加密快照。中继负责缓存，配对后不会持续同步。
            局域网使用 HTTP，请只在可信网络中连接，开启共享后已授权的设备可再次读取清单并请求符合条件的便携程序文件。
          </p>
          <form onSubmit={handleConnectByCode} className="flex gap-2">
            <input
              value={inputCode}
              onChange={(e) => setInputCode(e.target.value)}
              placeholder="输入对方配对码（如 8492-jade-fox 或 APPSYNC-LAN:...）"
              className="flex-1 rounded-[12px] border px-3.5 py-2.5 font-mono text-xs outline-none"
              style={{
                background: "var(--bg-surface)",
                borderColor: "var(--border-hairline)",
                color: "var(--ink-primary)",
              }}
            />
            <button
              type="submit"
              disabled={connecting || !inputCode.trim()}
              className="apple-press inline-flex items-center gap-1.5 rounded-[12px] px-4 py-2 text-xs font-semibold text-white disabled:opacity-40"
              style={{ background: "var(--accent)" }}
            >
              {connecting ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <ShieldCheck className="h-3.5 w-3.5" />}
              确认交换
            </button>
          </form>

          {/* 两种分享本机的方式 */}
          <div className="grid grid-cols-2 gap-3.5">
            <div className="apple-surface flex flex-col justify-between rounded-[16px] p-4">
              <div>
                <div className="flex items-center gap-2 text-xs font-semibold" style={{ color: "var(--ink-primary)" }}>
                  <Globe className="h-4 w-4" style={{ color: "var(--accent)" }} />
                  公网加密配对码（跨网可用）
                </div>
                <p className="mt-1 text-[11px] leading-relaxed" style={{ color: "var(--ink-secondary)" }}>
                  本机会等待回传 20 分钟。请保持 AppSync 运行。
                </p>
                {share?.publicState === "expired" && <p className="mt-2 text-xs">等待回传已超时，请重新生成。</p>}
                {share?.publicState === "paired" && <p className="mt-2 text-xs">已收到对方快照</p>}
                {share?.publicPairCode && share.publicState === "waiting" && (
                  <div className="mt-3 space-y-2">
                    <div className="flex items-center justify-between rounded-[11px] px-3 py-2.5" style={{ background: "var(--bg-surface-alt)" }}>
                      <span className="font-mono text-base font-bold tracking-wider" style={{ color: "var(--ink-primary)" }}>
                        {share.publicPairCode}
                      </span>
                      <button
                        onClick={() => copyText("公网配对码", share.publicPairCode)}
                        className="apple-press inline-flex items-center gap-1 text-[11px] font-semibold"
                        style={{ color: "var(--accent)" }}
                      >
                        {copiedKey === "公网配对码" ? <Check className="h-3.5 w-3.5" /> : <Copy className="h-3.5 w-3.5" />}
                        复制
                      </button>
                    </div>
                    <div className="flex items-center gap-1.5 text-[10.5px]" style={{ color: share.waitingForPeer ? "var(--accent)" : "var(--ok)" }}>
                      <span
                        className={`h-1.5 w-1.5 rounded-full ${share.waitingForPeer ? "animate-pulse" : ""}`}
                        style={{ background: share.waitingForPeer ? "var(--accent)" : "var(--ok)" }}
                      />
                      <span>
                        等待对方回传快照 {share.publicExpiresAt && " · 截至 " + new Date(share.publicExpiresAt).toLocaleTimeString()}
                      </span>
                    </div>
                  </div>
                )}
              </div>
              <button
                onClick={handleGeneratePublicCode}
                disabled={busyPublic}
                className="apple-press mt-3.5 flex w-full items-center justify-center gap-1.5 rounded-[11px] py-2 text-xs font-semibold text-white disabled:opacity-50"
                style={{ background: "var(--ink-primary)", color: "var(--bg-surface)" }}
              >
                {busyPublic ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <KeyRound className="h-3.5 w-3.5" />}
                {share?.publicPairCode ? "刷新配对码" : "生成公网配对码"}
              </button>
            </div>

            <div className="apple-surface flex flex-col justify-between rounded-[16px] p-4">
              <div>
                <div className="flex items-center justify-between text-xs font-semibold" style={{ color: "var(--ink-primary)" }}>
                  <span className="inline-flex items-center gap-1.5">
                    <Wifi className="h-4 w-4" style={{ color: "var(--ok)" }} />
                    局域网 / Tailscale 直连
                  </span>
                  <span className="text-[10.5px]" style={{ color: share?.hosting ? "var(--ok)" : "var(--ink-muted)" }}>
                    {share?.hosting ? "共享中" : "未开启"}
                  </span>
                </div>
                <p className="mt-1 text-[11px] leading-relaxed" style={{ color: "var(--ink-secondary)" }}>
                  两端均开启共享后配对，才可双向刷新。重启后需手动重新开启。
                </p>
                {share?.hosting && (
                  <div className="mt-3 flex items-center justify-between rounded-[11px] px-3 py-2.5" style={{ background: "var(--bg-surface-alt)" }}>
                    <span className="font-mono text-base font-bold tracking-widest" style={{ color: "var(--ok)" }}>
                      {share.lanPin}
                    </span>
                    <button
                      onClick={() => copyText("直连分享码", share.directShareKey)}
                      className="apple-press inline-flex items-center gap-1 text-[11px] font-semibold"
                      style={{ color: "var(--accent)" }}
                    >
                      {copiedKey === "直连分享码" ? <Check className="h-3.5 w-3.5" /> : <Copy className="h-3.5 w-3.5" />}
                      复制直连码
                    </button>
                  </div>
                )}
              </div>
              <button
                onClick={handleToggleLAN}
                disabled={busyLAN}
                className="apple-press mt-3.5 flex w-full items-center justify-center gap-1.5 rounded-[11px] py-2 text-xs font-semibold disabled:opacity-50"
                style={{
                  background: share?.hosting ? "var(--bg-surface-alt)" : "var(--ok-soft)",
                  color: share?.hosting ? "var(--ink-primary)" : "var(--ok)",
                }}
              >
                {busyLAN ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Power className="h-3.5 w-3.5" />}
                {share?.hosting ? "关闭局域网共享" : "开启局域网共享"}
              </button>
            </div>
          </div>

          {/* 附近发现 */}
          <div className="apple-surface rounded-[16px] p-4">
            <div className="mb-2.5 flex items-center justify-between">
              <span className="inline-flex items-center gap-1.5 text-xs font-semibold" style={{ color: "var(--ink-primary)" }}>
                <Radar className="h-4 w-4" style={{ color: "var(--accent)" }} />
                附近局域网电脑
              </span>
              <button
                onClick={handleDiscoverLAN}
                disabled={discovering}
                className="apple-press inline-flex items-center gap-1 rounded-full px-3 py-1 text-[11px] font-semibold"
                style={{ background: "var(--bg-surface-alt)", color: "var(--accent)" }}
              >
                {discovering && <Loader2 className="h-3 w-3 animate-spin" />}
                {discovering ? "扫描中..." : "扫描附近"}
              </button>
            </div>

            {lanPeers.length === 0 ? (
              <p className="py-3 text-center text-[11px]" style={{ color: "var(--ink-muted)" }}>
                另一台电脑开启局域网共享后，点击「扫描附近」会自动出现在这里。
              </p>
            ) : (
              <div className="space-y-2">
                {lanPeers.map((p) => (
                  <div
                    key={p.machineId}
                    className="flex items-center justify-between rounded-[12px] px-3 py-2"
                    style={{ background: "var(--bg-surface-alt)" }}
                  >
                    <div className="flex items-center gap-2.5">
                      <Laptop className="h-4 w-4" style={{ color: "var(--ink-secondary)" }} />
                      <div>
                        <div className="text-xs font-semibold" style={{ color: "var(--ink-primary)" }}>
                          {p.machineName}
                        </div>
                        <div className="text-[10.5px]" style={{ color: "var(--ink-muted)" }}>
                          {p.ips[0]}:{p.port} · {p.appCount} 款软件
                        </div>
                      </div>
                    </div>
                    <button
                      onClick={() => {
                        setPinTarget(p);
                        setPinInput("");
                      }}
                      className="apple-press rounded-full px-3 py-1 text-[11px] font-semibold text-white"
                      style={{ background: "var(--accent)" }}
                    >
                      输 PIN 连接
                    </button>
                  </div>
                ))}
              </div>
            )}
          </div>

          {pinTarget && (
            <form
              onSubmit={handleConnectLANPeer}
              className="flex items-center gap-2 rounded-[14px] p-3"
              style={{ background: "var(--accent-soft)" }}
            >
              <Link2 className="h-4 w-4 shrink-0" style={{ color: "var(--accent)" }} />
              <span className="text-xs font-medium" style={{ color: "var(--ink-primary)" }}>
                {pinTarget.machineName} 的 6 位 PIN：
              </span>
              <input
                autoFocus
                value={pinInput}
                onChange={(e) => setPinInput(e.target.value)}
                placeholder="xxx-xxx"
                className="w-28 rounded-[9px] border px-2.5 py-1 text-center font-mono text-xs outline-none"
                style={{
                  background: "var(--bg-surface)",
                  borderColor: "var(--border-hairline)",
                  color: "var(--ink-primary)",
                }}
              />
              <button
                type="submit"
                disabled={connecting}
                className="apple-press ml-auto rounded-full px-3.5 py-1 text-xs font-semibold text-white"
                style={{ background: "var(--accent)" }}
              >
                配对
              </button>
            </form>
          )}
        </div>
      </div>
    </div>
  );
}
