#!/usr/bin/env python3
"""
实验 B（只读验证）：存量软件 + 绿色免安装软件扫描、「真用过」过滤与“身世信息”静态提取覆盖率验证。

只读原则：
- 不修改任何系统设置、不安装/卸载软件、不上传数据。
- 所有输出路径自动脱敏（替换当前用户名）。
"""

from __future__ import annotations

import argparse
import codecs
import json
import os
import re
import subprocess
import winreg
from collections import Counter
from datetime import datetime
from pathlib import Path

NOISE_NAME_PATTERNS = (
    r"^microsoft visual c\+\+",
    r"^microsoft \.net",
    r"^windows sdk",
    r"^windows software development kit",
    r"^microsoft update health tools",
    r"^microsoft edge webview2",
    r"^update for ",
    r"^security update for ",
    r"^kb\d+",
    r"^intel\(r\)",
    r"^realtek",
    r"^nvidia (graphics|physx|hd audio|usbc|frameview|nview)",
    r"^amd (chipset|software|gpio|psp|smbus)",
    r"^vulkan run time",
    r"^directx",
    r"^python \d+\.\d+.*(core interpreter|standard library|development libraries|executables|pip bootstrap|tcl/tk|test suite|documentation|utility scripts|launcher)",
)
NOISE_RE = re.compile("|".join(NOISE_NAME_PATTERNS), re.IGNORECASE)

HELPER_EXE_NAMES = {
    "unins000.exe",
    "unins001.exe",
    "uninstall.exe",
    "uninst.exe",
    "update.exe",
    "updater.exe",
    "crashpad_handler.exe",
    "squirrel.exe",
    "elevate.exe",
    "createdump.exe",
    "vc_redist.x64.exe",
    "vc_redist.x86.exe",
    "setup.exe",
}

SYSTEM_DIR_PREFIXES = (
    r"c:\windows",
    r"c:\program files\windowsapps",
    r"c:\program files\common files\microsoft shared",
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


def norm_key(name: str) -> str:
    return re.sub(r"[^a-z0-9\u4e00-\u9fff]+", "", name.lower())


def clean_icon_or_cmd_path(raw: str) -> Path | None:
    if not raw:
        return None
    s = raw.strip()
    if s.startswith('"'):
        parts = s.split('"')
        if len(parts) >= 2:
            s = parts[1]
    else:
        # Handle ",0" icon index
        if "," in s:
            s = s.split(",", 1)[0]
        # Handle args after .exe
        m = re.search(r"(.+?\.exe)\b", s, flags=re.IGNORECASE)
        if m:
            s = m.group(1)
    s = os.path.expandvars(s.strip())
    p = Path(s)
    if p.suffix.lower() == ".exe" and p.exists():
        return p
    return None


def scan_uninstall_registry() -> tuple[list[dict], int]:
    roots = [
        (winreg.HKEY_LOCAL_MACHINE, r"SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall", "HKLM64"),
        (winreg.HKEY_LOCAL_MACHINE, r"SOFTWARE\WOW6432Node\Microsoft\Windows\CurrentVersion\Uninstall", "HKLM32"),
        (winreg.HKEY_CURRENT_USER, r"SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall", "HKCU"),
    ]
    raw_count = 0
    apps: dict[str, dict] = {}

    for hive, subkey, scope in roots:
        try:
            k = winreg.OpenKey(hive, subkey)
        except OSError:
            continue
        with k:
            i = 0
            while True:
                try:
                    name = winreg.EnumKey(k, i)
                    i += 1
                except OSError:
                    break
                try:
                    sk = winreg.OpenKey(k, name)
                except OSError:
                    continue
                with sk:
                    def gv(val_name: str, default=""):
                        try:
                            v, _ = winreg.QueryValueEx(sk, val_name)
                            return v
                        except OSError:
                            return default

                    display_name = str(gv("DisplayName", "")).strip()
                    if not display_name:
                        continue
                    raw_count += 1
                    if gv("SystemComponent", 0) == 1:
                        continue
                    if gv("ParentKeyName", ""):
                        continue
                    if gv("ReleaseType", "") in ("Update", "Security Update", "Hotfix"):
                        continue
                    if NOISE_RE.search(display_name):
                        continue

                    install_loc = str(gv("InstallLocation", "")).strip().strip('"')
                    display_icon = str(gv("DisplayIcon", "")).strip()
                    url_info = str(gv("URLInfoAbout", "") or gv("HelpLink", "") or gv("URLUpdateInfo", "")).strip()
                    publisher = str(gv("Publisher", "")).strip()
                    version = str(gv("DisplayVersion", "")).strip()

                    exe_path = clean_icon_or_cmd_path(display_icon)
                    if not exe_path and install_loc and Path(install_loc).exists():
                        exe_path = find_main_exe_in_dir(Path(install_loc), display_name)

                    dedup = norm_key(display_name)
                    if dedup not in apps or (not apps[dedup].get("exe_path") and exe_path):
                        apps[dedup] = {
                            "name": display_name,
                            "version": version,
                            "publisher": publisher,
                            "url_info": url_info,
                            "install_location": install_loc,
                            "exe_path": str(exe_path) if exe_path else "",
                            "source_type": "registry",
                            "scope": scope,
                        }
    return list(apps.values()), raw_count


def find_main_exe_in_dir(directory: Path, hint_name: str = "") -> Path | None:
    if not directory.exists() or not directory.is_dir():
        return None
    exes: list[Path] = []
    try:
        for p in directory.iterdir():
            if p.is_file() and p.suffix.lower() == ".exe" and p.name.lower() not in HELPER_EXE_NAMES:
                exes.append(p)
        # Also check 1 level deep (e.g. bin/ or app-x.y.z/)
        if not exes:
            for sub in directory.iterdir():
                if sub.is_dir() and sub.name.lower() not in {"resources", "locales", "logs", "cache", "data"}:
                    try:
                        for p in sub.iterdir():
                            if p.is_file() and p.suffix.lower() == ".exe" and p.name.lower() not in HELPER_EXE_NAMES:
                                exes.append(p)
                    except OSError:
                        continue
    except OSError:
        return None
    if not exes:
        return None
    hint_k = norm_key(hint_name or directory.name)
    for e in exes:
        if hint_k and (norm_key(e.stem) in hint_k or hint_k in norm_key(e.stem)):
            return e
    # Fallback: largest exe is usually main binary
    exes.sort(key=lambda x: x.stat().st_size if x.exists() else 0, reverse=True)
    return exes[0]


def scan_winget() -> dict[str, dict]:
    """Run read-only winget list and parse winget-sourced packages."""
    try:
        proc = subprocess.run(
            ["winget", "list", "--accept-source-agreements"],
            capture_output=True,
            text=True,
            encoding="utf-8",
            errors="replace",
            timeout=30,
        )
    except Exception:
        return {}

    lines = [l.rstrip("\r\n") for l in proc.stdout.splitlines()]
    sep_idx = -1
    for i, line in enumerate(lines):
        if line.startswith("----") and len(line) > 20:
            sep_idx = i
            break
    if sep_idx <= 0:
        return {}

    header = lines[sep_idx - 1]
    # Parse column positions approximately via multiple spaces
    entries: dict[str, dict] = {}
    for line in lines[sep_idx + 1 :]:
        if not line.strip():
            continue
        # Match lines ending with source 'winget' or 'msstore'
        parts = re.split(r"\s{2,}", line.strip())
        if len(parts) < 3:
            continue
        name = parts[0]
        pkg_id = parts[1]
        source = parts[-1] if parts[-1] in ("winget", "msstore") else ""
        if source in ("winget", "msstore") and not pkg_id.startswith("ARP\\"):
            entries[norm_key(name)] = {
                "winget_name": name,
                "winget_id": pkg_id,
                "winget_source": source,
            }
    return entries


def scan_dev_package_managers() -> dict[str, list[str]]:
    found: dict[str, list[str]] = {}
    # Scoop
    scoop_apps = Path.home() / "scoop" / "apps"
    if scoop_apps.exists():
        found["scoop"] = sorted(
            p.name for p in scoop_apps.iterdir() if p.is_dir() and p.name != "scoop"
        )
    # Chocolatey
    choco_lib = Path(r"C:\ProgramData\chocolatey\lib")
    if choco_lib.exists():
        found["chocolatey"] = sorted(p.name for p in choco_lib.iterdir() if p.is_dir())
    # Cargo
    cargo_crates = Path.home() / ".cargo" / ".crates2.json"
    if cargo_crates.exists():
        try:
            data = json.loads(cargo_crates.read_text(encoding="utf-8", errors="replace"))
            found["cargo"] = sorted(k.split()[0] for k in data.get("installs", {}).keys())
        except Exception:
            pass
    # uv tools
    uv_tools = Path(os.environ.get("APPDATA", "")) / "uv" / "tools"
    if uv_tools.exists():
        found["uv_tools"] = sorted(p.name for p in uv_tools.iterdir() if p.is_dir())
    # pipx
    pipx_venvs = Path.home() / ".local" / "pipx" / "venvs"
    if pipx_venvs.exists():
        found["pipx"] = sorted(p.name for p in pipx_venvs.iterdir() if p.is_dir())
    return found


def scan_userassist_and_muicache() -> tuple[dict[str, int], set[str]]:
    """Read UserAssist (ROT13) and MuiCache without admin rights."""
    run_counts: dict[str, int] = {}
    base = r"Software\Microsoft\Windows\CurrentVersion\Explorer\UserAssist"
    try:
        with winreg.OpenKey(winreg.HKEY_CURRENT_USER, base) as root:
            i = 0
            while True:
                try:
                    guid = winreg.EnumKey(root, i)
                    i += 1
                except OSError:
                    break
                try:
                    with winreg.OpenKey(root, rf"{guid}\Count") as ck:
                        j = 0
                        while True:
                            try:
                                raw_name, data, _ = winreg.EnumValue(ck, j)
                                j += 1
                            except OSError:
                                break
                            decoded = codecs.decode(raw_name, "rot_13")
                            if decoded.lower().endswith(".exe"):
                                count = 1
                                if isinstance(data, bytes) and len(data) >= 8:
                                    count = int.from_bytes(data[4:8], "little")
                                run_counts[decoded.lower()] = max(
                                    run_counts.get(decoded.lower(), 0), count
                                )
                except OSError:
                    continue
    except OSError:
        pass

    muicache_exes: set[str] = set()
    mui_key = r"Software\Classes\Local Settings\Software\Microsoft\Windows\Shell\MuiCache"
    try:
        with winreg.OpenKey(winreg.HKEY_CURRENT_USER, mui_key) as mk:
            i = 0
            while True:
                try:
                    val_name, _, _ = winreg.EnumValue(mk, i)
                    i += 1
                except OSError:
                    break
                m = re.match(r"^(.+?\.exe)\b", val_name, flags=re.IGNORECASE)
                if m:
                    p = m.group(1)
                    if Path(p).exists():
                        muicache_exes.add(p.lower())
    except OSError:
        pass

    return run_counts, muicache_exes


def scan_shortcuts_via_powershell() -> list[dict]:
    """Resolve Start Menu, Desktop, and Taskbar pinned .lnk shortcuts."""
    ps_script = r"""
$dirs = @(
  "$env:APPDATA\Microsoft\Windows\Start Menu\Programs",
  "$env:ProgramData\Microsoft\Windows\Start Menu\Programs",
  "$env:USERPROFILE\Desktop",
  "$env:PUBLIC\Desktop",
  "$env:APPDATA\Microsoft\Internet Explorer\Quick Launch\User Pinned\TaskBar"
)
$ws = New-Object -ComObject WScript.Shell
$out = @()
foreach ($d in $dirs) {
  if (Test-Path $d) {
    Get-ChildItem -Path $d -Filter *.lnk -Recurse -ErrorAction SilentlyContinue | ForEach-Object {
      try {
        $sc = $ws.CreateShortcut($_.FullName)
        if ($sc.TargetPath -and $sc.TargetPath.ToLower().EndsWith('.exe') -and (Test-Path $sc.TargetPath)) {
          $out += [PSCustomObject]@{
            ShortcutName = $_.BaseName
            TargetPath   = $sc.TargetPath
            SourceDir    = $d
          }
        }
      } catch {}
    }
  }
}
$out | ConvertTo-Json -Compress
"""
    try:
        proc = subprocess.run(
            ["powershell", "-NoProfile", "-Command", ps_script],
            capture_output=True,
            text=True,
            encoding="utf-8",
            errors="replace",
            timeout=25,
        )
        raw = proc.stdout.strip()
        if not raw:
            return []
        data = json.loads(raw)
        if isinstance(data, dict):
            return [data]
        return data
    except Exception:
        return []


def detect_electron_pedigree(exe_path: Path) -> dict | None:
    """Check resources/app-update.yml or resources/app/package.json next to exe."""
    app_dir = exe_path.parent
    res_dir = app_dir / "resources"
    if not res_dir.exists():
        # Sometimes exe is in app-x.y.z/ or bin/
        res_dir = app_dir.parent / "resources"
    if not res_dir.exists():
        return None

    info: dict[str, str] = {"framework": "electron"}
    upd = res_dir / "app-update.yml"
    if upd.exists():
        try:
            txt = upd.read_text(encoding="utf-8", errors="replace")
            for field in ("provider", "owner", "repo", "url"):
                m = re.search(rf"^\s*{field}\s*:\s*['\"]?([^'\"\r\n]+)", txt, flags=re.MULTILINE)
                if m:
                    info[field] = m.group(1).strip()
        except OSError:
            pass
    pkg = res_dir / "app" / "package.json"
    if pkg.exists():
        try:
            pj = json.loads(pkg.read_text(encoding="utf-8", errors="replace"))
            repo = pj.get("repository", "")
            if isinstance(repo, dict):
                repo = repo.get("url", "")
            if repo:
                info["repository"] = str(repo)
            if pj.get("homepage"):
                info["homepage"] = str(pj["homepage"])
        except Exception:
            pass
    return info if len(info) > 1 or (res_dir / "app.asar").exists() else None


def detect_go_buildinfo(exe_path: Path) -> str | None:
    """Scan binary for Go 1.18+ embedded buildinfo module path."""
    try:
        size = exe_path.stat().st_size
        if size > 80 * 1024 * 1024:
            return None
        data = exe_path.read_bytes()
    except OSError:
        return None

    if b"\xff Go buildinf:" not in data:
        return None
    m = re.search(rb"path\t([a-zA-Z0-9._/\-]+)\n", data)
    if m:
        return m.group(1).decode("utf-8", errors="ignore")
    m2 = re.search(rb"mod\t([a-zA-Z0-9._/\-]+)\t", data)
    if m2:
        return m2.group(1).decode("utf-8", errors="ignore")
    return "go_binary_unknown_mod"


def read_zone_url(exe_path: Path) -> str:
    try:
        with open(f"{exe_path}:Zone.Identifier", "r", encoding="utf-8", errors="replace") as f:
            raw = f.read()
        for key in ("ReferrerUrl", "HostUrl"):
            m = re.search(rf"^{key}=(.+)$", raw, flags=re.MULTILINE)
            if m and m.group(1).strip() != "about:internet":
                return m.group(1).strip()
    except OSError:
        pass
    return ""


def batch_pe_and_signature_info(exe_paths: list[str]) -> dict[str, dict]:
    """Batch read PE VersionInfo + Authenticode signature via single PowerShell call."""
    unique_paths = sorted(set(p for p in exe_paths if p and Path(p).exists()))
    if not unique_paths:
        return {}

    ps_script = r"""
$paths = [Console]::In.ReadToEnd() | ConvertFrom-Json
$res = @{}
foreach ($p in $paths) {
  try {
    $vi = (Get-Item -LiteralPath $p -ErrorAction Stop).VersionInfo
    $signer = ""
    $sigStatus = "NotSigned"
    try {
      $cert = [System.Security.Cryptography.X509Certificates.X509Certificate]::CreateFromSignedFile($p)
      if ($cert) {
        $signer = $cert.Subject
        $sigStatus = "SignedOffline"
      }
    } catch {}
    $res[$p.ToLower()] = [PSCustomObject]@{
      ProductName      = [string]$vi.ProductName
      CompanyName      = [string]$vi.CompanyName
      FileDescription  = [string]$vi.FileDescription
      OriginalFilename = [string]$vi.OriginalFilename
      ProductVersion   = [string]$vi.ProductVersion
      SigStatus        = $sigStatus
      Signer           = $signer
    }
  } catch {}
}
$res | ConvertTo-Json -Depth 3 -Compress
"""
    try:
        proc = subprocess.run(
            ["powershell", "-NoProfile", "-Command", ps_script],
            input=json.dumps(unique_paths),
            capture_output=True,
            text=True,
            encoding="utf-8",
            errors="replace",
            timeout=60,
        )
        raw = proc.stdout.strip()
        if not raw:
            return {}
        return json.loads(raw)
    except Exception:
        return {}


def is_system_exe(path_str: str) -> bool:
    low = path_str.lower()
    return any(low.startswith(pref) for pref in SYSTEM_DIR_PREFIXES)


def main() -> None:
    parser = argparse.ArgumentParser(description="Experiment B: Installed & Portable Apps Archaeology Probe")
    parser.add_argument(
        "--portable-dirs",
        nargs="*",
        default=[],
        help="User-specified portable software directories",
    )
    args = parser.parse_args()

    print("1/6 扫描卸载注册表...")
    reg_apps, reg_raw_count = scan_uninstall_registry()

    print("2/6 扫描 winget 与开发者包管理器...")
    winget_map = scan_winget()
    dev_pkg_managers = scan_dev_package_managers()

    print("3/6 读取运行痕迹 (UserAssist / MuiCache) 与快捷方式...")
    userassist_runs, muicache_exes = scan_userassist_and_muicache()
    shortcuts = scan_shortcuts_via_powershell()

    # Map exe/install dirs already covered by registry apps
    reg_exe_set = {a["exe_path"].lower() for a in reg_apps if a.get("exe_path")}
    reg_dir_set = {
        a["install_location"].rstrip("\\/").lower()
        for a in reg_apps
        if a.get("install_location")
    }
    shortcut_exe_set = {s["TargetPath"].lower() for s in shortcuts}

    def belongs_to_registered(exe_low: str) -> bool:
        if exe_low in reg_exe_set:
            return True
        for d in reg_dir_set:
            if d and exe_low.startswith(d + "\\"):
                return True
        return False

    # Discover portable / green apps from shortcuts + MuiCache + optional portable dirs
    portable_by_dir: dict[str, dict] = {}

    def register_portable(exe_p: Path, name_hint: str, discovered_via: str) -> None:
        exe_low = str(exe_p).lower()
        if is_system_exe(exe_low) or exe_p.name.lower() in HELPER_EXE_NAMES:
            return
        if belongs_to_registered(exe_low):
            return
        # Ignore uninstallers/installers in Downloads root or Temp
        if "\\temp\\" in exe_low or "\\appdata\\local\\temp\\" in exe_low:
            return
        parent_key = str(exe_p.parent).lower()
        if parent_key not in portable_by_dir:
            portable_by_dir[parent_key] = {
                "name": name_hint or exe_p.stem,
                "version": "",
                "publisher": "",
                "url_info": "",
                "install_location": str(exe_p.parent),
                "exe_path": str(exe_p),
                "source_type": "portable",
                "discovered_via": [discovered_via],
            }
        else:
            if discovered_via not in portable_by_dir[parent_key]["discovered_via"]:
                portable_by_dir[parent_key]["discovered_via"].append(discovered_via)

    for sc in shortcuts:
        tp = Path(sc["TargetPath"])
        if tp.exists():
            register_portable(tp, sc["ShortcutName"], "shortcut")

    for exe_str in muicache_exes:
        tp = Path(exe_str)
        # Skip raw Downloads installers in MuiCache
        if "\\downloads\\" in exe_str:
            continue
        if tp.exists():
            register_portable(tp, tp.stem, "muicache")

    # Auto-detect common portable dirs if not passed
    portable_dirs = [Path(d) for d in args.portable_dirs]
    if not portable_dirs:
        for cand in [Path("E:/Software"), Path("D:/Software"), Path("D:/Tools"), Path("E:/Tools")]:
            if cand.exists():
                portable_dirs.append(cand)

    for pd in portable_dirs:
        if not pd.exists():
            continue
        try:
            for child in pd.iterdir():
                if child.is_dir():
                    main_exe = find_main_exe_in_dir(child, child.name)
                    if main_exe:
                        register_portable(main_exe, child.name, f"portable_dir:{sanitize_path(pd)}")
        except OSError:
            continue

    all_apps = reg_apps + list(portable_by_dir.values())

    print(f"4/6 批量提取 PE 版本信息与数字签名（共 {len(all_apps)} 个候选软件）...")
    pe_map = batch_pe_and_signature_info([a["exe_path"] for a in all_apps if a.get("exe_path")])

    # Filter out OS built-in accessories discovered via shortcuts (e.g. IE, WordPad, WMP)
    def is_os_builtin(app_item: dict, pe_info: dict) -> bool:
        if app_item["source_type"] != "portable":
            return False
        prod = (pe_info.get("ProductName") or "").lower()
        if "windows" in prod and "operating system" in prod:
            return True
        if app_item["name"].lower() in {"internet explorer", "wordpad", "windows media player"}:
            return True
        return False

    print("5/6 提取 Electron / Go / Winget / MSIX / Zone.Identifier 身世信息与使用痕迹标注...")
    enriched = []
    for app in all_apps:
        exe_str = app.get("exe_path", "")
        exe_low = exe_str.lower()
        exe_path = Path(exe_str) if exe_str and Path(exe_str).exists() else None
        pe = pe_map.get(exe_low, {})
        if is_os_builtin(app, pe):
            continue

        # Match usage signals
        has_shortcut = exe_low in shortcut_exe_set
        if not has_shortcut and app.get("install_location"):
            iloc = app["install_location"].rstrip("\\/").lower()
            has_shortcut = any(s.startswith(iloc + "\\") for s in shortcut_exe_set)

        ua_runs = userassist_runs.get(exe_low, 0)
        if ua_runs == 0 and exe_path:
            # Match by filename suffix in UserAssist (GUID-prefixed paths like {6D809377-...}\foo.exe)
            ename = "\\" + exe_path.name.lower()
            for k, v in userassist_runs.items():
                if k.endswith(ename):
                    ua_runs = max(ua_runs, v)

        in_muicache = exe_low in muicache_exes
        actually_used = has_shortcut or ua_runs > 0 or in_muicache

        # Match winget
        wg = winget_map.get(norm_key(app["name"]))
        if not wg and exe_path:
            wg = winget_map.get(norm_key(exe_path.stem))

        electron = detect_electron_pedigree(exe_path) if exe_path else None
        go_mod = detect_go_buildinfo(exe_path) if exe_path else None
        zone_url = read_zone_url(exe_path) if exe_path else ""
        is_msix_alias = "\\microsoft\\windowsapps\\" in exe_low

        # Determine static pedigree tier
        exact_signals = []
        clue_signals = []

        if wg:
            exact_signals.append(f"winget:{wg['winget_id']}")
        if is_msix_alias:
            # Extract package family folder name right after WindowsApps\
            m_msix = re.search(r"\\windowsapps\\([^\\]+)\\", exe_low)
            exact_signals.append(f"msix_package:{m_msix.group(1)}" if m_msix else "msix_package")
        if electron and (electron.get("repo") or electron.get("repository") or electron.get("homepage") or electron.get("url")):
            exact_signals.append("electron_meta")
        if go_mod and ("github.com/" in go_mod or "/" in go_mod):
            exact_signals.append(f"go_buildinfo:{go_mod}")
        if app.get("url_info") and app["url_info"].startswith(("http://", "https://")):
            exact_signals.append("registry_url")
        if zone_url:
            exact_signals.append("zone_identifier")

        if pe.get("SigStatus") in ("Valid", "SignedOffline") and pe.get("Signer"):
            clue_signals.append("valid_signature")
        if pe.get("ProductName") or pe.get("CompanyName"):
            clue_signals.append("pe_version_info")
        if app.get("publisher"):
            clue_signals.append("registry_publisher")
        if electron:
            clue_signals.append("electron_app")

        if exact_signals:
            tier = "tier1_exact_source"
        elif clue_signals:
            tier = "tier2_strong_clues"
        else:
            tier = "tier3_weak_unknown"

        enriched.append(
            {
                "name": app["name"],
                "source_type": app["source_type"],
                "actually_used": actually_used,
                "usage_signals": {
                    "shortcut": has_shortcut,
                    "userassist_runs": ua_runs,
                    "muicache": in_muicache,
                },
                "tier": tier,
                "exact_signals": exact_signals,
                "clue_signals": clue_signals,
                "winget_id": wg["winget_id"] if wg else "",
                "electron": electron,
                "go_mod": go_mod or "",
                "pe_product": pe.get("ProductName", ""),
                "pe_company": pe.get("CompanyName", ""),
                "sig_status": pe.get("SigStatus", ""),
                "url_info": app.get("url_info", ""),
                "zone_url": zone_url,
                "exe_path": sanitize_path(exe_str) if exe_str else "",
            }
        )

    print("6/6 汇总统计...")
    used_apps = [a for a in enriched if a["actually_used"]]
    reg_used = [a for a in used_apps if a["source_type"] == "registry"]
    port_used = [a for a in used_apps if a["source_type"] == "portable"]

    def tier_stats(items: list[dict]) -> dict:
        n = len(items)
        if n == 0:
            return {"count": 0}
        c = Counter(i["tier"] for i in items)
        t1 = c["tier1_exact_source"]
        t2 = c["tier2_strong_clues"]
        t3 = c["tier3_weak_unknown"]
        return {
            "count": n,
            "tier1_exact_source": t1,
            "tier1_rate": round(t1 / n * 100, 1),
            "tier2_strong_clues": t2,
            "tier2_rate": round(t2 / n * 100, 1),
            "tier1_plus_tier2_rate": round((t1 + t2) / n * 100, 1),
            "tier3_weak_unknown": t3,
            "tier3_rate": round(t3 / n * 100, 1),
        }

    signal_counts = Counter()
    for a in used_apps:
        for s in a["exact_signals"]:
            signal_counts[s.split(":")[0]] += 1

    summary = {
        "generated_at": datetime.now().isoformat(timespec="seconds"),
        "registry_raw_entries": reg_raw_count,
        "registry_cleaned_entries": len(reg_apps),
        "portable_candidates": len(portable_by_dir),
        "total_candidates_before_usage_filter": len(enriched),
        "total_after_actually_used_filter": len(used_apps),
        "dev_package_managers": {k: len(v) for k, v in dev_pkg_managers.items()},
        "all_candidates_tiers": tier_stats(enriched),
        "used_apps_tiers": tier_stats(used_apps),
        "used_registry_tiers": tier_stats(reg_used),
        "used_portable_tiers": tier_stats(port_used),
        "used_apps_exact_signal_breakdown": dict(signal_counts),
        "portable_dirs_scanned": [sanitize_path(p) for p in portable_dirs],
    }

    out_dir = Path(__file__).resolve().parent / "output"
    out_dir.mkdir(parents=True, exist_ok=True)
    out_file = out_dir / "exp_b_installed_apps.json"
    out_file.write_text(
        json.dumps(
            {
                "summary": summary,
                "dev_package_managers_detail": dev_pkg_managers,
                "used_apps": used_apps,
            },
            ensure_ascii=False,
            indent=2,
        ),
        encoding="utf-8",
    )

    print("\n=== 实验 B：存量软件过滤与“身世信息”覆盖率报告 ===")
    print(json.dumps(summary, ensure_ascii=False, indent=2))
    print("\n--- 绿色/免安装（已使用）样本前 15 个 ---")
    for a in port_used[:15]:
        print(
            f"  [{a['tier']}] {a['name']} | exact={a['exact_signals']} | clues={a['clue_signals']} | pe={a['pe_product']}"
        )
    print("\n--- Tier 3（信息最弱，需 AI 考古或兜底）样本前 15 个 ---")
    for a in [x for x in used_apps if x["tier"] == "tier3_weak_unknown"][:15]:
        print(f"  [{a['source_type']}] {a['name']} | exe={a['exe_path']}")
    print(f"\n详细报告已保存至: {sanitize_path(out_file)}")


if __name__ == "__main__":
    main()
