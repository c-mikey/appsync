<div align="center">

<img src="./docs/assets/hero-banner.png" alt="AppSync Hero Banner" width="100%" />

<br />
<br />

# AppSync

**Zero-Server, Privacy-First Windows App Inventory & Cross-PC Sync — Single ~14MB Portable Binary**

<p>
  <a href="./README.md">简体中文</a> ·
  <a href="./README_EN.md"><strong>English</strong></a> ·
  <a href="./docs/architecture.md">Architecture</a> ·
  <a href="./DESIGN.md">Design System</a> ·
  <a href="./SECURITY.md">Security</a>
</p>

<p>
  <img src="https://img.shields.io/badge/Platform-Windows%2010%20%2F%2011%20x64-0078D6?style=flat-square&logo=windows&logoColor=white" alt="Windows 10/11 x64" />
  <img src="https://img.shields.io/badge/Stack-Wails%20v3%20%C2%B7%20Go%20%C2%B7%20React%2019-111319?style=flat-square" alt="Wails v3 Go React 19" />
  <img src="https://img.shields.io/badge/Binary-~14.5%20MB%20Portable-248a3d?style=flat-square" alt="Single Portable Binary" />
  <img src="https://img.shields.io/badge/Server-Zero%20Server%20%2F%20E2EE-0a84ff?style=flat-square" alt="Zero Server" />
  <img src="https://img.shields.io/badge/License-MIT-black?style=flat-square" alt="MIT License" />
</p>

</div>

---

## Why AppSync?

Switching between a **home PC**, **work laptop**, or setting up a **fresh Windows install** shouldn't mean spending a whole afternoon trying to remember what apps you actually used, hunting down portable tools, or worrying about bloated third-party app managers.

**AppSync** is an open-source, **zero-server** desktop utility built with **Wails v3 (Go + React 19 + Tailwind CSS v4)**. It discovers the software you *actually use* (installers, portable green apps, and MSIX apps) in under 2 seconds, compares two PCs side-by-side over encrypted peer pairing or your private GitHub repo, safely installs missing apps with SHA-256 verification, tracks updates, and cleanly uninstalls unwanted apps with zero leftovers.

<br />

<div align="center">
  <img src="./docs/assets/feature-bento.png" alt="AppSync Core Capabilities" width="100%" />
</div>

---

## Key Highlights

1. **Offline-First Discovery (< 2s) & Real App Pedigree**
   - Scans Windows Uninstall Registry (auto-filtering runtime/driver noise), portable folders, and MSIX packages, prioritizing apps you actually use via shortcuts, `UserAssist`, and `MuiCache`.
   - Extracts embedded provenance offline (`Go debug/buildinfo`, `Electron app-update.yml / package.json`, offline X.509 digital signers), auto-sanitizes personal usernames (`%USERPROFILE%`), and extracts crisp 128px `.exe` icons with auto-trimmed full-bleed normalization.

2. **Three Zero-Server Multi-Device Sync Modes**
   - **LAN / Tailscale Direct**: UDP auto-discovery + 6-digit PIN pairing, including **peer-to-peer ZIP streaming** for portable apps.
   - **Public E2EE Pair Code**: Works across different networks with **AES-256-GCM end-to-end encryption** — no account or self-hosted server required.
   - **Private GitHub / Gitee Repo**: Per-machine `machines/<id>.json` manifests prevent Git merge conflicts and work even when the other PC is offline.

3. **Pluggable BYO AI Engine (100% Optional, Zero API Markup)**
   - Works out-of-the-box *without* any AI configured.
   - When enabled, silently identifies obscure app homepages/repos in the background using your existing **local Agent CLI subscriptions** (Codex, Claude Code, Kimi, Qwen, CodeBuddy, Gemini, OpenCode, or custom CLI) or **12 OpenAI-compatible API presets / local Ollama**.
   - **Strict Inversion of Control**: AI is read-only advisory and can never download, execute installers, or bypass local safety gates.

4. **4-Channel Safe Installer & Live Cancellable Upgrades**
   - Priority channels: `Private GitHub Release Vault → LAN Peer Portable Transfer → Winget → GitHub Releases (smart Win64 picker)`.
   - Verifies SHA-256 & offline signatures, guards against Zip-Slip extraction, displays real-time progress modal + inline circular rings, and supports **instant manual cancellation** with automatic partial-file cleanup.

5. **Updates, Custom-Source Lock & Geek-Grade Deep Uninstaller**
   - Detects official GitHub updates with one-click in-place upgrades; lock custom/non-official versions to prevent accidental overwrites.
   - Two-stage deep uninstaller: runs standard/MSIX/portable uninstall → scans filesystem, AppData, shortcuts & registry leftovers → moves files to the **Windows Recycle Bin** and auto-exports **`.reg` backups** behind 5 hardcoded protected-path guardrails.

---

## Architecture: Zero-Server & Inversion of Control

<div align="center">
  <img src="./docs/assets/architecture-flow.png" alt="AppSync Architecture" width="100%" />
</div>

---

## Quick Start (Windows 10 / 11 x64)

### Download Portable Binary
1. Grab `AppSync-v1.0.0-windows-amd64.exe` (~14.5 MB) from **GitHub Releases**.
2. Place it in its own folder (e.g. `D:\AppSync\AppSync.exe`) and double-click to launch. All local state stays neatly inside the sibling `data/` directory.
3. Click **Pair Code** on PC A, paste the code into the bottom omnibox on PC B, and press Enter to diff & sync.

### Build from Source

Prerequisites: Windows 10/11 x64, Node.js 20+, Go 1.24+.

```powershell
# Build frontend and compile single-file Windows binary to bin\appsync.exe
.\scripts\build.ps1

# Run all Go test suites
cd src
go test -v ./...
```

---

## Privacy & Security Commitments

- **No telemetry, no central server, no bundled adware.**
- **Local credential encryption**: API keys and GitHub PATs are encrypted locally via **Windows DPAPI** and never leave your machine.
- **Path sanitization**: Personal Windows usernames are stripped before any manifest sync. See [SECURITY.md](./SECURITY.md).

---

If **AppSync** saves you hours when setting up a new Windows PC, consider giving it a **Star ⭐**!

## License

[MIT License](./LICENSE)
