<div align="center">

<img src="./docs/assets/hero-banner.png" alt="AppSync Hero Banner" width="100%" />

<br />
<br />

# AppSync

**Zero-Server, Privacy-First Software Inventory & Cross-Device Sync for Windows & macOS**

<p>
  <a href="./README.md">简体中文</a> ·
  <a href="./README_EN.md"><strong>English</strong></a> ·
  <a href="https://github.com/chengmignqi6-dot/appsync/releases/latest"><strong>Download Latest (v0.2.2)</strong></a> ·
  <a href="./docs/architecture.md">Architecture</a> ·
  <a href="./DESIGN.md">Design System</a> ·
  <a href="./SECURITY.md">Security</a>
</p>

<p>
  <img src="https://img.shields.io/badge/Windows-10%20%2F%2011%20x64-0078D6?style=flat-square&logo=windows&logoColor=white" alt="Windows 10/11 x64" />
  <img src="https://img.shields.io/badge/macOS-Apple%20Silicon%20%26%20Intel-111319?style=flat-square&logo=apple&logoColor=white" alt="macOS Apple Silicon & Intel" />
  <img src="https://img.shields.io/badge/Stack-Wails%20v3%20%C2%B7%20Go%20%C2%B7%20React%2019-24292f?style=flat-square" alt="Wails v3 Go React 19" />
  <img src="https://img.shields.io/badge/Server-Zero%20Server%20%2F%20E2EE-0a84ff?style=flat-square" alt="Zero Server" />
  <img src="https://img.shields.io/badge/License-MIT-248a3d?style=flat-square" alt="MIT License" />
</p>

</div>

---

## Why AppSync?

Switching between a **home PC**, **work laptop**, or mixing **Windows and macOS** shouldn't mean spending a whole afternoon trying to remember what apps you actually used, hunting down portable tools, or worrying about bloated third-party app managers.

**AppSync** is an open-source, **zero-server** desktop utility built with **Wails v3 (Go + React 19 + Tailwind CSS v4)** for both **Windows 10/11 (x64)** and **macOS (Apple Silicon & Intel)**. It discovers the software you *actually use* in under 2 seconds, pairs two computers bidirectionally with real app logo icons over E2EE pairing codes, LAN P2P, or your private Git repo, safely installs missing apps with SHA-256 verification, tracks updates, and cleanly uninstalls unwanted apps with zero leftovers.

<br />

<div align="center">
  <img src="./docs/assets/feature-bento.png" alt="AppSync Core Capabilities" width="100%" />
</div>

---

## Quick Start (Windows & macOS)

### Option 1: Download Prebuilt Binaries (Recommended)

Grab the latest release from **[GitHub Releases](https://github.com/chengmignqi6-dot/appsync/releases/latest)** (every release includes CI-generated `SHA256SUMS.txt` matching the release body):

| Platform / Arch | Download | Size | Notes |
|---|---|---|---|
| **Windows 10 / 11 (x64)** | `AppSync-v*-windows-amd64.exe` | ~14 MB | Single portable binary — put in its own folder (e.g. `D:\AppSync\`) and double-click. State stays in sibling `data/`. |
| **macOS Apple Silicon (M1–M4)** | `AppSync-v*-darwin-arm64.dmg` | ~5.5 MB | Drag `AppSync.app` into `/Applications`. State stays in `~/Library/Application Support/AppSync`. |
| **macOS Intel (x64)** | `AppSync-v*-darwin-amd64.dmg` | ~6.1 MB | Same as above (`.zip` assets are also published for built-in self-updates). |

> [!WARNING]
> **macOS First-Launch Notice (No Paid Apple Notarization Yet)**:
> AppSync is a free personal open-source project. macOS releases are currently ad-hoc signed and **not notarized with a paid ($99/yr) Apple Developer certificate**.
> On first launch, macOS Gatekeeper will warn *"AppSync cannot be opened because the developer cannot be verified / Apple cannot check it for malicious software"*. This is expected for un-notarized open-source apps — allow it once via either method:
> - **GUI**: Click *Done* → open **System Settings → Privacy & Security** → scroll down and click **Open Anyway**.
> - **Terminal (one-liner)**:
>   ```bash
>   xattr -cr /Applications/AppSync.app
>   ```

#### First Pairing & Auto-Updates
1. Click **Pair Code** on Computer A, paste the code into the bottom omnibox on Computer B, and press Enter — **both computers automatically connect bidirectionally within ~2 seconds** and display each other's apps with real logo icons.
2. AppSync checks for **client self-updates** automatically on startup (or manually in **Settings → Check Client Update**) with a zero-rate-limit fallback channel, system-proxy awareness, SHA-256 verification, and atomic swap-and-relaunch.

### Option 2: Build from Source

Prerequisites: Node.js 22+, Go 1.26+ (matching [src/go.mod](./src/go.mod)).

```powershell
# Windows: build frontend and compile single-file binary to bin\appsync.exe
.\scripts\build.ps1

# Run all Go unit test suites (10 packages)
cd src
go test -v ./...
```

```bash
# macOS (Apple Silicon / Intel)
cd src/frontend && npm ci && npm run build
cd .. && CGO_ENABLED=1 go build -ldflags "-s -w" -o ../bin/appsync .
```

---

## Key Highlights

1. **Cross-Platform Offline Discovery (< 2s) & Real App Icons**
   - **Windows**: Scans Uninstall Registry (auto-filtering runtime/uninstaller noise), portable folders, and MSIX; extracts `Go buildinfo`, `Electron app-update.yml`, offline X.509 signers, and 128px `.exe` icons with full-bleed normalization.
   - **macOS**: Scans `/Applications`, `~/Applications`, Mac App Store (`_MASReceipt`), and Homebrew Cask; parses `Info.plist`, Sparkle `SUFeedURL`, `kMDItemWhereFroms`, and `.icns` icons via native `sips`.
   - **Remote Icon Sync**: Compact 48px PNG icons travel E2EE-encrypted alongside manifests and cache locally so paired devices always render authentic logos.

2. **Bidirectional Zero-Server Sync Modes**
   - **Public E2EE Pair Code**: Cross-network `AES-256-GCM` bidirectional handshake with automatic reply channel — no account or self-hosted server required.
   - **LAN / Tailscale Direct**: UDP auto-discovery + 6-digit PIN one-RTT bidirectional exchange + **peer-to-peer ZIP streaming** for portable apps.
   - **Private GitHub / Gitee Repo**: Per-machine `machines/<id>.json` manifests prevent Git merge conflicts.

3. **Pluggable BYO AI Engine + One-Click CLI Installer (100% Optional)**
   - Works out-of-the-box without AI.
   - When enabled, reuses your existing **7 local Agent CLI subscriptions** (Codex, Claude Code, Kimi, Qwen, CodeBuddy, Gemini, OpenCode — with smart PATH discovery, one-click CLI install, mirror fallback & one-click login terminal) or **12 OpenAI-compatible API presets / local Ollama**.
   - **Strict Inversion of Control**: AI is read-only advisory and can never download or execute installers.

4. **4-Channel Safe Installer, Cancellable Upgrades & Built-In Self-Updater**
   - Channels: `Private GitHub Release Vault → LAN Peer Transfer → Winget / Homebrew Cask → GitHub Releases (smart Win64 / macOS arm64 / amd64 picker)`.
   - Verifies SHA-256, guards against Zip-Slip, supports instant manual cancellation, and includes an atomic self-updater for AppSync itself.

5. **Geek-Grade Two-Stage Deep Uninstaller**
   - **Windows**: Standard/MSIX/portable uninstall → leftover scan → moves files to **Recycle Bin** and exports **`.reg` backups** behind 5 protected-path guardrails.
   - **macOS**: Moves `.app` bundles and selected `~/Library` leftovers safely to **Trash (`~/.Trash`)** via Finder — never irreversible `rm -rf`.

---

## Architecture: Zero-Server & Inversion of Control

<div align="center">
  <img src="./docs/assets/architecture-flow.png" alt="AppSync Architecture" width="100%" />
</div>

---

## Privacy & Security Commitments

- **No telemetry, no central server, no bundled adware.**
- **Local credential encryption**: API keys and GitHub PATs are encrypted locally via **Windows DPAPI** or **macOS hardware-keyed AES-256-GCM (`IOPlatformUUID`)** and never leave your machine.
- **Path sanitization**: Personal usernames are stripped (`%USERPROFILE%` on Windows, `$HOME` on macOS) before any manifest sync. See [SECURITY.md](./SECURITY.md).

---

If **AppSync** saves you hours when setting up a new Windows PC or Mac, consider giving it a **Star ⭐**!

## License

[MIT License](./LICENSE)
