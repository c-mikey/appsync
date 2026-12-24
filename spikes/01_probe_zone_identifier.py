#!/usr/bin/env python3
"""
实验 A（只读验证）：探测 Windows 下载标记 (Zone.Identifier ADS) 与浏览器下载历史的真实覆盖率。

只读原则：
- 不修改任何文件、不写入注册表、不上传数据。
- 若读取浏览器 History 数据库，仅复制临时只读副本并在结束时立即清理。
- 所有输出路径自动脱敏（替换当前用户名）。
"""

from __future__ import annotations

import argparse
import configparser
import json
import os
import re
import shutil
import sqlite3
import tempfile
import winreg
from collections import Counter
from datetime import datetime
from pathlib import Path
from urllib.parse import urlparse

TARGET_EXTS = {".exe", ".msi", ".msix", ".zip", ".7z", ".rar", ".tar", ".gz", ".xz"}
ARCHIVE_EXTS = {".zip", ".7z", ".rar", ".tar", ".gz", ".xz"}
INSTALLER_EXTS = {".exe", ".msi", ".msix"}

CLOUD_OR_AGGREGATOR_HINTS = (
    "pan.baidu.com",
    "aliyundrive.com",
    "alipan.com",
    "123pan.com",
    "123684.com",
    "quark.cn",
    "lanzou",
    "weiyun.com",
    "feishu.cn",
    "dingtalk.com",
    "qq.com",
    "weixin.qq.com",
    "softpedia.com",
    "onlinedown.net",
    "pc6.com",
    "3dmgame.com",
)

GITHUB_HINTS = (
    "github.com",
    "githubusercontent.com",
    "github.io",
)


def sanitize_path(p: str | Path) -> str:
    s = str(p)
    user_profile = os.environ.get("USERPROFILE", "")
    username = os.environ.get("USERNAME", "")
    if user_profile:
        s = re.sub(re.escape(user_profile), "%USERPROFILE%", s, flags=re.IGNORECASE)
    if username and len(username) >= 2:
        s = re.sub(
            rf"(?<=\\Users\\){re.escape(username)}(?=\\|$)",
            "<USER>",
            s,
            flags=re.IGNORECASE,
        )
    return s


def get_windows_downloads_dir() -> Path:
    try:
        with winreg.OpenKey(
            winreg.HKEY_CURRENT_USER,
            r"Software\Microsoft\Windows\CurrentVersion\Explorer\User Shell Folders",
        ) as key:
            val, _ = winreg.QueryValueEx(key, "{374DE290-123F-4565-9164-39C4925E467B}")
            expanded = os.path.expandvars(val)
            p = Path(expanded)
            if p.exists():
                return p
    except OSError:
        pass
    return Path.home() / "Downloads"


def read_zone_identifier(file_path: Path) -> dict[str, str] | None:
    ads_path = f"{file_path}:Zone.Identifier"
    try:
        with open(ads_path, "r", encoding="utf-8", errors="replace") as f:
            raw = f.read()
    except OSError:
        return None

    result: dict[str, str] = {}
    for line in raw.splitlines():
        line = line.strip()
        if not line or line.startswith("[") or "=" not in line:
            continue
        k, v = line.split("=", 1)
        result[k.strip()] = v.strip()
    return result


def classify_url(url: str) -> str:
    if not url or url == "about:internet":
        return "empty_or_generic"
    parsed = urlparse(url)
    host = (parsed.netloc or "").lower()
    if not host:
        return "empty_or_generic"
    if any(h in host for h in GITHUB_HINTS):
        return "github"
    if any(h in host for h in CLOUD_OR_AGGREGATOR_HINTS):
        return "cloud_drive_or_aggregator"
    return "official_or_web"


def classify_ads(ads: dict[str, str] | None) -> tuple[str, str]:
    if ads is None:
        return "no_ads", ""
    ref = ads.get("ReferrerUrl", "")
    host = ads.get("HostUrl", "")
    ref_cls = classify_url(ref)
    host_cls = classify_url(host)

    if ref_cls != "empty_or_generic":
        return f"has_referrer:{ref_cls}", ref
    if host_cls != "empty_or_generic":
        return f"host_only:{host_cls}", host
    if "ZoneId" in ads:
        return "zone_id_only", ""
    return "empty_ads", ""


def load_browser_download_history() -> dict[str, list[dict[str, str]]]:
    """只读复制 Edge / Chrome 的 History SQLite，按文件名索引下载记录。"""
    local_app = Path(os.environ.get("LOCALAPPDATA", ""))
    candidates = [
        ("edge", local_app / "Microsoft/Edge/User Data/Default/History"),
        ("chrome", local_app / "Google/Chrome/User Data/Default/History"),
        ("brave", local_app / "BraveSoftware/Brave-Browser/User Data/Default/History"),
    ]
    # Also scan Profile 1..3
    for browser, base in [
        ("edge", local_app / "Microsoft/Edge/User Data"),
        ("chrome", local_app / "Google/Chrome/User Data"),
    ]:
        if base.exists():
            for prof in base.glob("Profile *"):
                h = prof / "History"
                if h.exists():
                    candidates.append((f"{browser}:{prof.name}", h))

    by_filename: dict[str, list[dict[str, str]]] = {}
    seen_dbs: set[Path] = set()

    with tempfile.TemporaryDirectory(prefix="appsync_probe_") as tmpdir:
        for idx, (label, db_path) in enumerate(candidates):
            if not db_path.exists() or db_path in seen_dbs:
                continue
            seen_dbs.add(db_path)
            tmp_db = Path(tmpdir) / f"history_{idx}.sqlite"
            try:
                shutil.copy2(db_path, tmp_db)
                conn = sqlite3.connect(f"file:{tmp_db}?mode=ro", uri=True)
                cur = conn.cursor()
                cur.execute(
                    """
                    SELECT d.target_path, d.tab_url, d.referrer,
                           (SELECT c.url FROM downloads_url_chains c
                            WHERE c.id = d.id ORDER BY c.chain_index DESC LIMIT 1) AS final_url
                    FROM downloads d
                    WHERE d.target_path IS NOT NULL
                    """
                )
                for target_path, tab_url, referrer, final_url in cur.fetchall():
                    if not target_path:
                        continue
                    fname = Path(target_path).name.lower()
                    ext = Path(target_path).suffix.lower()
                    if ext not in TARGET_EXTS:
                        continue
                    by_filename.setdefault(fname, []).append(
                        {
                            "browser": label,
                            "tab_url": tab_url or "",
                            "referrer": referrer or "",
                            "final_url": final_url or "",
                        }
                    )
                conn.close()
            except Exception:
                continue
    return by_filename


def scan_directory(
    root: Path,
    max_depth: int,
    browser_history: dict[str, list[dict[str, str]]],
) -> dict:
    records = []
    if not root.exists():
        return {"root": sanitize_path(root), "exists": False, "count": 0, "records": []}

    root_depth = len(root.parts)
    for dirpath, dirnames, filenames in os.walk(root):
        cur_depth = len(Path(dirpath).parts) - root_depth
        if cur_depth >= max_depth:
            dirnames[:] = []
        # Skip noisy folders
        dirnames[:] = [
            d
            for d in dirnames
            if d.lower() not in {"node_modules", ".git", "__pycache__", "$recycle.bin"}
        ]
        for fname in filenames:
            fpath = Path(dirpath) / fname
            ext = fpath.suffix.lower()
            if ext not in TARGET_EXTS:
                continue
            ads = read_zone_identifier(fpath)
            ads_status, primary_url = classify_ads(ads)
            domain = urlparse(primary_url).netloc.lower() if primary_url else ""

            hist_matches = browser_history.get(fname.lower(), [])
            hist_url = ""
            if hist_matches:
                m = hist_matches[-1]
                hist_url = m["tab_url"] or m["referrer"] or m["final_url"]
            hist_cls = classify_url(hist_url) if hist_url else "none"

            records.append(
                {
                    "name": fname,
                    "ext": ext,
                    "rel_depth": cur_depth,
                    "ads_status": ads_status,
                    "ads_domain": domain,
                    "has_ads_url": ads_status.startswith(("has_referrer:", "host_only:")),
                    "browser_hist_hit": bool(hist_matches),
                    "browser_hist_class": hist_cls,
                    "browser_hist_domain": urlparse(hist_url).netloc.lower() if hist_url else "",
                    "recovered_by_either": ads_status.startswith(("has_referrer:", "host_only:"))
                    or (hist_cls != "none" and hist_cls != "empty_or_generic"),
                }
            )

    return {
        "root": sanitize_path(root),
        "exists": True,
        "count": len(records),
        "records": records,
    }


def summarize_records(records: list[dict]) -> dict:
    total = len(records)
    if total == 0:
        return {"total": 0}
    status_counts = Counter(r["ads_status"] for r in records)
    ext_counts = Counter(r["ext"] for r in records)
    ads_url_count = sum(1 for r in records if r["has_ads_url"])
    ref_count = sum(1 for r in records if r["ads_status"].startswith("has_referrer:"))
    host_only_count = sum(1 for r in records if r["ads_status"].startswith("host_only:"))
    hist_hit_count = sum(1 for r in records if r["browser_hist_hit"])
    hist_rescue_count = sum(
        1 for r in records if (not r["has_ads_url"]) and r["recovered_by_either"]
    )
    either_count = sum(1 for r in records if r["recovered_by_either"])
    top_domains = Counter(
        r["ads_domain"] for r in records if r["ads_domain"]
    ).most_common(10)

    return {
        "total": total,
        "ads_url_count": ads_url_count,
        "ads_url_rate": round(ads_url_count / total * 100, 1),
        "referrer_count": ref_count,
        "referrer_rate": round(ref_count / total * 100, 1),
        "host_only_count": host_only_count,
        "host_only_rate": round(host_only_count / total * 100, 1),
        "browser_hist_hit_count": hist_hit_count,
        "browser_hist_rescue_count": hist_rescue_count,
        "combined_recovery_count": either_count,
        "combined_recovery_rate": round(either_count / total * 100, 1),
        "status_breakdown": dict(status_counts),
        "ext_breakdown": dict(ext_counts),
        "top_ads_domains": top_domains,
    }


def main() -> None:
    parser = argparse.ArgumentParser(description="Experiment A: Zone.Identifier & Browser History Probe")
    parser.add_argument(
        "--extra-dirs",
        nargs="*",
        default=[],
        help="Additional directories (e.g. portable software folders) to probe for propagated Zone.Identifier",
    )
    parser.add_argument("--depth", type=int, default=2, help="Max directory scan depth")
    args = parser.parse_args()

    downloads_dir = get_windows_downloads_dir()
    browser_history = load_browser_download_history()

    downloads_scan = scan_directory(downloads_dir, max_depth=args.depth, browser_history=browser_history)
    downloads_summary = summarize_records(downloads_scan["records"])

    # Split Downloads root files vs subfolder extracted .exe files
    top_level_files = [r for r in downloads_scan["records"] if r["rel_depth"] == 0]
    extracted_exes = [
        r for r in downloads_scan["records"] if r["rel_depth"] > 0 and r["ext"] == ".exe"
    ]

    extra_scans = []
    # Auto-detect common portable dirs if not passed
    extra_dirs = [Path(d) for d in args.extra_dirs]
    if not extra_dirs:
        for cand in [Path("E:/Software"), Path("D:/Software"), Path("D:/Tools"), Path("E:/Tools")]:
            if cand.exists():
                extra_dirs.append(cand)

    for d in extra_dirs:
        sc = scan_directory(d, max_depth=2, browser_history=browser_history)
        extra_scans.append(
            {
                "root": sc["root"],
                "summary": summarize_records(sc["records"]),
            }
        )

    output = {
        "generated_at": datetime.now().isoformat(timespec="seconds"),
        "downloads_dir": sanitize_path(downloads_dir),
        "browser_history_unique_filenames": len(browser_history),
        "downloads_all": downloads_summary,
        "downloads_top_level": summarize_records(top_level_files),
        "downloads_extracted_exes": summarize_records(extracted_exes),
        "extra_portable_dirs": extra_scans,
    }

    out_dir = Path(__file__).resolve().parent / "output"
    out_dir.mkdir(parents=True, exist_ok=True)
    out_file = out_dir / "exp_a_zone_identifier.json"
    out_file.write_text(json.dumps(output, ensure_ascii=False, indent=2), encoding="utf-8")

    print("=== 实验 A：Zone.Identifier & 浏览器下载历史覆盖率报告 ===")
    print(f"Downloads 目录: {output['downloads_dir']}")
    print(f"浏览器下载历史索引到的软件/压缩包文件名数: {output['browser_history_unique_filenames']}")
    print("\n[1] Downloads 全部目标文件 (.exe/.msi/.zip/.7z/.rar 等):")
    print(json.dumps(output["downloads_all"], ensure_ascii=False, indent=2))
    print("\n[2] Downloads 根目录直接下载文件:")
    print(json.dumps(output["downloads_top_level"], ensure_ascii=False, indent=2))
    print("\n[3] Downloads 子目录解压出的 .exe（检验 ADS 传播）:")
    print(json.dumps(output["downloads_extracted_exes"], ensure_ascii=False, indent=2))
    if extra_scans:
        print("\n[4] 常见软件目录（检验移动/安装/解压后 ADS 留存）:")
        for es in extra_scans:
            print(f"  目录: {es['root']}")
            s = es["summary"]
            if s.get("total", 0) > 0:
                print(
                    f"    总数={s['total']}, 含ADS网址={s['ads_url_count']} ({s['ads_url_rate']}%), "
                    f"含Referrer={s['referrer_count']} ({s['referrer_rate']}%), "
                    f"结合浏览器历史总覆盖={s['combined_recovery_count']} ({s['combined_recovery_rate']}%)"
                )
            else:
                print("    总数=0")
    print(f"\n详细报告已保存至: {sanitize_path(out_file)}")


if __name__ == "__main__":
    main()
