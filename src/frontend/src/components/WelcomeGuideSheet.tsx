import { Laptop, ListChecks, PanelTop, X } from "lucide-react";
import appIconImg from "../assets/appicon.png";
import { Sheet } from "./Sheet";

interface Props {
  appCount?: number;
  onClose: () => void;
  onStartPair: () => void;
  onOpenLocal: () => void;
}

export function WelcomeGuideSheet({appCount, onClose, onStartPair, onOpenLocal}: Props) {
  const steps = [
    { icon: Laptop, title: "连接另一台电脑", detail: "在两台电脑上打开「配对与共享」。同一网络可查找附近的电脑，跨网络可交换配对码。" },
    { icon: ListChecks, title: "只选这台电脑缺少的软件", detail: "「差异清单」只列对方已共享、本机未安装的软件。两个版本不同也算已安装。" },
    { icon: PanelTop, title: "核对后再安装", detail: "先看版本、来源和保存位置。能直传的便携软件会复制到本机，其他软件会说明安装步骤。打开下载页后仍需自行安装。" },
  ];
  return (
    <Sheet label="使用 AppSync" width={500} onClose={onClose} dismissOutside>
      <section className="apple-glass animate-quicklook flex max-h-[88vh] flex-col overflow-hidden rounded-[20px]">
        <header className="flex shrink-0 items-center gap-3 px-6 pt-5">
          <img src={appIconImg} alt="" width="42" height="42" draggable={false}/>
          <div className="min-w-0 flex-1">
            <h2 className="text-[17px] font-semibold">在这台电脑上补装软件</h2>
            <p className="mt-1 text-xs text-[var(--ink-secondary)]">AppSync 会先对比两台电脑的软件清单。</p>
          </div>
          <button className="apple-press grid place-items-center rounded-full bg-[var(--bg-surface-alt)]"
            aria-label="关闭指引" onClick={onClose}><X size={15}/></button>
        </header>
        <div className="min-h-0 overflow-y-auto px-6 py-5">
          <ol className="space-y-4">
            {steps.map(({icon: Icon, title, detail}) => <li key={title} className="flex gap-3">
              <span className="grid w-[42px] shrink-0 place-items-start justify-center pt-0.5 text-[var(--accent)]"><Icon size={21} aria-hidden/></span>
              <div>
                <h3 className="text-[13px] font-semibold">{title}</h3>
                <p className="mt-1 text-xs leading-relaxed text-[var(--ink-secondary)]">{detail}</p>
              </div>
            </li>)}
          </ol>
          <p className="mt-5 border-t border-[var(--border-hairline)] pt-4 text-xs leading-relaxed text-[var(--ink-secondary)]">
            {appCount ? "已识别本机软件 " + appCount + " 款。" : ""}在「本机软件」中查看来源、更新或卸载。两台电脑配对无需配置 AI 或云仓。
          </p>
        </div>
        <footer className="flex shrink-0 justify-end gap-2 px-6 pb-5 text-[13px] font-medium">
          <button className="apple-press rounded-full bg-[var(--bg-surface-alt)] px-4 py-2" onClick={() => { onClose(); onOpenLocal(); }}>查看本机软件</button>
          <button className="apple-press rounded-full bg-[var(--accent-fill)] px-4 py-2 text-white" onClick={() => { onClose(); onStartPair(); }}>配对与共享</button>
        </footer>
      </section>
    </Sheet>
  );
}
