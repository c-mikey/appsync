import { useEffect, useRef, useState, type FormEvent } from "react";
import { Check, ChevronDown, Copy, Globe, Laptop, Loader2, Radar, Wifi, X } from "lucide-react";
import { api } from "../api";
import { createShareStatusLoader, pairingCode, pairingPIN } from "../workflow";
import type { DiscoveredPeer, IncomingPeerEvent, LANAuthorization, PeerConnectResult, ShareStatus } from "../types";
import { Sheet } from "./Sheet";

interface Props {
  onPairedSuccess: (res: PeerConnectResult) => void;
  incoming: IncomingPeerEvent | null;
  onViewIncoming: (event: IncomingPeerEvent) => void;
  onShareChanged: (status: ShareStatus) => void;
  onAccessChanged: (machineId: string) => void;
  initialCode?: string;
  initialRelay?: boolean;
  waiting?: boolean;
  onClose: () => void;
}

type Mode = "lan" | "relay";
type Action = "share" | "public" | "stop" | "connect" | "revoke";
const primary = "apple-press inline-flex shrink-0 items-center justify-center gap-1.5 rounded-full bg-[var(--accent-fill)] px-4 py-1.5 font-semibold text-white disabled:opacity-50";
const secondary = "apple-press inline-flex shrink-0 items-center justify-center gap-1.5 rounded-full bg-[var(--bg-surface-alt)] px-3.5 py-1.5 font-medium text-[var(--accent)] disabled:opacity-50";
const field = "min-w-0 flex-1 rounded-[10px] border border-[var(--border-strong)] bg-[var(--bg-surface)] px-3 py-2";
const hint = "leading-relaxed text-[var(--ink-secondary)]";

export function PeerConnectPanel({ initialCode = "", initialRelay = false, waiting, incoming, onViewIncoming, onPairedSuccess, onShareChanged, onAccessChanged, onClose }: Props) {
  const direct = initialCode.startsWith("APPSYNC-LAN:");
  const [mode, setMode] = useState<Mode>(direct || (!initialCode && !waiting && !initialRelay) ? "lan" : "relay");
  const [share, setShare] = useState<ShareStatus | null>(null);
  const [shareStatus] = useState(() => createShareStatusLoader(api.getShareStatus, setShare));
  const [busy, setBusy] = useState<Action | null>(null);
  const [discovering, setDiscovering] = useState(false);
  const [lanPeers, setLanPeers] = useState<DiscoveredPeer[] | null>(null);
  const [directCode, setDirectCode] = useState(direct ? initialCode : "");
  const [relayCode, setRelayCode] = useState(direct ? "" : initialCode);
  const [copied, setCopied] = useState("");
  const [pinTarget, setPinTarget] = useState<DiscoveredPeer | null>(null);
  const [pinInput, setPinInput] = useState("");
  const [authorizations, setAuthorizations] = useState<LANAuthorization[]>([]);
  const [revoking, setRevoking] = useState<LANAuthorization | null>(null);
  const [error, setError] = useState("");
  const [loadError, setLoadError] = useState("");
  const mounted = useRef(false);
  const loadingShare = !share;
  const watchingShare = !!(share?.waitingForPeer || share?.hosting);
  const lan = mode === "lan";
  const value = lan ? directCode : relayCode;
  const code = pairingCode(value);
  const valid = !!code && code.startsWith("APPSYNC-LAN:") === lan;
  const pin = pairingPIN(pinInput);

  useEffect(() => {
    mounted.current = true;
    return () => { mounted.current = false; };
  }, []);
  useEffect(() => {
    if (busy) return;
    let active = true;
    void api.listLANAuthorizations().then(list => { if (active) setAuthorizations(list); })
      .catch(() => { if (active) setError("无法读取直连授权，请重新打开配对窗口。"); });
    return () => { active = false; };
  }, [incoming?.seq, busy]);
  useEffect(() => {
    if (!loadingShare && !watchingShare) return;
    let active = true;
    let timer: ReturnType<typeof setTimeout>;
    const poll = async () => {
      try {
        await shareStatus.poll(() => active);
        if (active) setLoadError("");
      } catch {
        if (active) setLoadError("暂时无法读取共享状态，正在重试…");
      }
      if (active) timer = setTimeout(poll, 2500);
    };
    timer = setTimeout(poll, loadingShare ? 0 : 2500);
    return () => { active = false; clearTimeout(timer); };
  }, [loadingShare, watchingShare, shareStatus]);
  useEffect(() => {
    if (!copied) return;
    const timer = setTimeout(() => setCopied(""), 2200);
    return () => clearTimeout(timer);
  }, [copied]);

  const report = (e: unknown) => {
    if (mounted.current) setError(String(e).replace(/^(RuntimeError|Error):\s*/i,""));
  };

  function copyButton(label: string, text: string) {
    return <button type="button" className={secondary} disabled={!text || !!busy}
      onClick={async () => {
        try {
          await navigator.clipboard.writeText(text);
          setCopied(label);
          setError("");
        } catch { setError("无法写入剪贴板，请选中文字后手动复制。"); }
      }}>
      {copied === label ? <Check size={14}/> : <Copy size={14}/>}
      {copied === label ? "已复制" : label}
    </button>;
  }

  async function changeShare(action: Action, write: () => Promise<ShareStatus>) {
    if (busy || !share) return;
    setBusy(action);
    setError("");
    try {
      const next = await shareStatus.update(write);
      if (next) onShareChanged(next);
      if (action === "revoke" && revoking) {
        const id = revoking.machineId;
        setAuthorizations(list => list.filter(item => item.machineId !== id));
        setRevoking(null);
        onAccessChanged(id);
      }
    } catch (e) {
      report(e);
      // Revocation can stop the listener even if persisting the change failed.
      await shareStatus.poll(() => mounted.current).catch(() => {});
    } finally { setBusy(null); }
  }

  async function discover() {
    if (busy || discovering) return;
    setDiscovering(true);
    setLanPeers(null);
    setPinTarget(null);
    setError("");
    try {
      const list = await api.discoverLANPeers();
      if (mounted.current) setLanPeers(list ?? []);
    } catch (e) { report(e); }
    finally { if (mounted.current) setDiscovering(false); }
  }

  async function connect(e: FormEvent, target?: DiscoveredPeer) {
    e.preventDefault();
    if (busy || (target ? !pin : !valid)) return;
    setBusy("connect");
    setError("");
    try {
      const res = target
        ? await api.connectByLANDevice(target.ips, target.port, pin, target.machineId)
        : await api.connectByPairCode(code);
      if (!res?.success || !res.machineId) throw new Error(res?.message || "未收到对方清单，请重试。");
      onPairedSuccess(res);
      onClose();
    } catch (e) { report(e); }
    finally { setBusy(null); }
  }

  const codeForm = <form onSubmit={e => connect(e)} className="space-y-1.5">
    <div className="flex items-center gap-2">
      <input value={value} readOnly={!!busy} autoComplete="off" spellCheck={false}
        aria-label={lan ? "对方的直连码" : "对方的公网配对码"}
        placeholder={lan ? "粘贴以 APPSYNC-LAN: 开头的直连码" : "输入对方的公网配对码"}
        onChange={e => { (lan ? setDirectCode : setRelayCode)(e.target.value); setError(""); }}
        className={field}/>
      <button type="submit" disabled={!!busy || !valid} className={primary}>交换清单</button>
    </div>
    {value.trim() && !valid && <p className="text-[var(--warn)]">{pairingPIN(value)
      ? "这是 6 位验证码。请在「局域网」查找电脑后输入。"
      : lan ? "请粘贴完整的直连码。数字和两个英文单词组成的码请在「跨网络」输入。"
      : "公网配对码由 4 位数字和两个英文单词组成，用短横线连接。"}</p>}
  </form>;

  return (
    <Sheet label="配对另一台电脑" width={616} onClose={onClose} busy={!!busy}>
      <div className="apple-glass animate-quicklook flex max-h-[90vh] flex-col overflow-hidden rounded-[20px] text-xs">
        <header className="flex shrink-0 items-center justify-between gap-3 px-6 pt-5 pb-3">
          <h2 className="text-base font-semibold">配对另一台电脑</h2>
          <button className="apple-press rounded-full bg-[var(--bg-surface-alt)] p-1.5 text-[var(--ink-secondary)]"
            aria-label="关闭配对窗口" disabled={!!busy} onClick={onClose}><X size={16}/></button>
        </header>
        <div className="shrink-0 space-y-3 border-b border-[var(--border-hairline)] px-6 pb-4">
          <div role="group" aria-label="配对方式" className="flex rounded-[10px] bg-[var(--bg-surface-alt)] p-1">
            {(["lan", "relay"] as const).map(key =>
              <button key={key} aria-pressed={mode === key} disabled={!!busy}
                onClick={() => { setMode(key); setError(""); setRevoking(null); }}
                className="apple-press inline-flex flex-1 items-center justify-center gap-2 rounded-[7px] px-3 py-1.5 font-medium aria-pressed:bg-[var(--bg-surface)] aria-pressed:shadow-[var(--shadow-card)]">
                {key === "lan" ? <Wifi size={15}/> : <Globe size={15}/>}
                {key === "lan" ? "局域网" : "跨网络"}
                {key === "lan" && share?.hosting && <span className="text-[var(--ok)]">共享中</span>}
                {key === "relay" && share?.waitingForPeer && <span className="text-[var(--accent)]">等待中</span>}
              </button>)}
          </div>
          <p className={hint}>配对会互换设备名和共享清单，包括软件名、版本、来源和图标。请只和可信电脑配对。</p>
          {incoming && <div role="status" className="flex items-center gap-3 rounded-xl bg-[var(--accent-soft)] px-3 py-1.5">
            <span className="min-w-0 flex-1 truncate">已收到「{incoming.machineName}」的清单，共 {incoming.appCount} 款软件</span>
            <button className={primary} disabled={!!busy} onClick={() => onViewIncoming(incoming)}>查看差异</button>
          </div>}
        </div>

        <div className="min-h-0 divide-y divide-[var(--border-hairline)] overflow-y-auto px-6">
          {lan ? <>
            <section className="space-y-3 py-4">
              <div className="flex items-center justify-between gap-3">
                <div>
                  <h3 className="mb-1 text-[13px] font-semibold">连接附近的电脑</h3>
                  <p className={hint}>在另一台电脑开启局域网共享，再到这里查找。</p>
                </div>
                <button onClick={discover} className={primary} disabled={!!busy || discovering}>
                  {discovering ? <Loader2 size={14} className="animate-spin"/> : <Radar size={14}/>}
                  {discovering ? "正在查找…" : lanPeers ? "重新查找" : "查找电脑"}
                </button>
              </div>
              {lanPeers && !lanPeers.length && <p role="status" className="text-[var(--warn)]">
                未发现已共享的电脑。请检查两台电脑是否在同一网络，也可以让对方复制直连码。
              </p>}
              {lanPeers?.map(peer => <div key={peer.machineId} className="space-y-2 rounded-xl bg-[var(--bg-surface-alt)] p-3">
                <div className="flex items-center gap-3">
                  <Laptop size={18} className="shrink-0 text-[var(--ink-secondary)]"/>
                  <div className="min-w-0 flex-1">
                    <p className="break-words font-semibold">{peer.machineName}</p>
                    <p className={hint}>{peer.ips?.[0]} · 共享 {peer.appCount} 款软件</p>
                  </div>
                  {pinTarget !== peer && <button className="apple-press shrink-0 font-semibold text-[var(--accent)]"
                    disabled={!!busy} onClick={() => { setPinTarget(peer); setPinInput(""); setError(""); }}>输入验证码</button>}
                </div>
                {pinTarget === peer && <form className="flex items-center gap-2" onSubmit={e => connect(e, peer)}>
                  <input autoFocus value={pinInput} readOnly={!!busy} inputMode="numeric" autoComplete="one-time-code"
                    aria-label="对方的 6 位验证码" placeholder="对方的 6 位验证码"
                    className={field} onChange={e => { setPinInput(e.target.value); setError(""); }}/>
                  <button type="submit" className={primary} disabled={!!busy || !pin}>交换清单</button>
                </form>}
              </div>)}
              <details open={direct || lanPeers?.length === 0 || undefined}>
                <summary className="py-1 font-medium text-[var(--accent)]">使用直连码</summary>
                <div className="mt-2">{codeForm}</div>
              </details>
            </section>
            <section className="space-y-3 py-4">
              <div className="flex items-center justify-between gap-3">
                <div className="min-w-0">
                  <h3 className="mb-1 text-[13px] font-semibold">让对方连接本机</h3>
                  <p className={hint}>开启后，已授权的电脑可刷新清单、请求可直传的便携程序。使用 HTTP，仅在可信网络开启。</p>
                </div>
                <button className={secondary} onClick={() => changeShare("share", share?.hosting ? api.stopLANShare : api.startLANShare)}
                  disabled={!!busy || loadingShare}>
                  {loadingShare || busy === "share" ? "正在读取…" : share?.hosting ? "关闭共享" : "开启局域网共享"}
                </button>
              </div>
              {share?.hosting && <>
                <div className="flex flex-wrap items-center gap-3">
                  <span className="text-[var(--ink-secondary)]">本机验证码</span>
                  <strong className="select-text text-[18px] tracking-wide">{share.lanPin}</strong>
                  {copyButton("复制验证码", share.lanPin)}
                  {copyButton("复制直连码", share.directShareKey)}
                </div>
                <p className={hint}>双方都开启共享即可互相刷新和直传。若已配对，在后开启共享的电脑上刷新一次差异清单。重启后需重新开启共享。</p>
              </>}
            </section>
            {authorizations.length > 0 && <details className="py-3">
              <summary className="flex items-center justify-between py-1 font-semibold">直连授权（{authorizations.length}）<ChevronDown size={14}/></summary>
              {authorizations.map(peer => <div key={peer.machineId} className="mt-2 space-y-2">
                <div className="flex items-center justify-between gap-2">
                  <p className="min-w-0">{peer.machineName || peer.machineId}
                    <span className="ml-2 text-[var(--ink-secondary)]">{peer.pairedAt && new Date(peer.pairedAt).toLocaleString()}</span></p>
                  <button className="apple-press shrink-0 text-[var(--danger)]" disabled={!!busy} onClick={() => setRevoking(peer)}>解除授权</button>
                </div>
                {revoking === peer && <div className="space-y-2 rounded-xl bg-[var(--bg-surface-alt)] p-3">
                  <p className={hint}>解除后，这台电脑需要重新配对。为使旧验证码失效，本机共享将关闭。其他授权、已保存的清单和已安装的软件会保留。</p>
                  <div className="flex justify-end gap-3">
                    <button disabled={!!busy} onClick={() => setRevoking(null)}>取消</button>
                    <button disabled={!!busy || !share} className="apple-press font-semibold text-[var(--danger)]"
                      onClick={() => changeShare("revoke", () => api.revokeLANPeer(peer.machineId))}>确认解除</button>
                  </div>
                </div>}
              </div>)}
            </details>}
          </> : <>
            <section className="space-y-3 py-4">
              <h3 className="text-[13px] font-semibold">交换一次软件清单</h3>
              <p className={hint}>生成或使用公网码会通过 ntfy.sh 中继加密清单。跨网络不能直传程序文件，也不会持续同步。重新配对可更新快照。</p>
              {codeForm}
            </section>
            <section className="space-y-3 py-4">
              <h3 className="text-[13px] font-semibold">分享本机清单</h3>
              {share?.publicPairCode && share.waitingForPeer ? <>
                <div className="flex flex-wrap items-center gap-3">
                  <strong className="select-text text-[16px]">{share.publicPairCode}</strong>
                  {copyButton("复制公网码", share.publicPairCode)}
                  <button className="apple-press ml-auto text-[var(--accent)]" disabled={!!busy}
                    onClick={() => changeShare("stop", api.stopPublicPairing)}>停止等待</button>
                </div>
                <p role="status" className={hint}>等待另一台电脑回传清单{share.publicExpiresAt && "，截至 " + new Date(share.publicExpiresAt).toLocaleTimeString()}。停止等待无法撤回已经发出的加密快照。</p>
              </> : <>
                <p className={hint}>{share?.publicState === "expired" && "上次等待已结束。"}生成后，请在 20 分钟内让对方在这里输入公网码。等待期间保持 AppSync 运行。</p>
                <button disabled={!!busy || !share} className={secondary}
                  onClick={() => changeShare("public", () => api.createPublicPairCode())}>生成公网配对码</button>
              </>}
            </section>
          </>}
        </div>
        {(error || loadError || busy) && <div className="max-h-24 shrink-0 overflow-auto border-t border-[var(--border-hairline)] px-6 py-3">
          {busy ? <p role="status" className="flex items-center gap-2"><Loader2 size={15} className="animate-spin"/>
            {busy === "connect" ? "正在交换清单…" : busy === "public" ? "正在发送加密清单…" : "正在更新共享状态…"}</p>
            : <p role="alert" className="select-text text-[var(--danger)]">{error || loadError}</p>}
        </div>}
      </div>
    </Sheet>
  );
}
