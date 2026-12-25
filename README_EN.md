<div align="center">

<img src="./docs/assets/hero-banner.png" alt="AppSync Hero Banner" width="100%" />

<br />
<br />

# AppSync

**Software Inventory and Cross-Device Comparison for Windows & macOS**

<p>
  <a href="./README.md">简体中文</a> ·
  <a href="./README_EN.md"><strong>English</strong></a> ·
  <a href="https://github.com/c-mikey/appsync/releases/latest"><strong>Download Latest</strong></a> ·
  <a href="./docs/architecture.md">Architecture</a> ·
  <a href="./DESIGN.md">Design System</a> ·
  <a href="./SECURITY.md">Security</a>
</p>

<p>
  <img src="https://img.shields.io/badge/Windows-10%20%2F%2011%20x64-0078D6?style=flat-square&logo=windows&logoColor=white" alt="Windows 10/11 x64" />
  <img src="https://img.shields.io/badge/macOS-Apple%20Silicon%20%26%20Intel-111319?style=flat-square&logo=apple&logoColor=white" alt="macOS Apple Silicon & Intel" />
  <img src="https://img.shields.io/badge/Stack-Wails%20v3%20%C2%B7%20Go%20%C2%B7%20React%2019-24292f?style=flat-square" alt="Wails v3 Go React 19" />

  <img src="https://img.shields.io/badge/License-MIT-248a3d?style=flat-square" alt="MIT License" />
</p>

</div>

---

## Why AppSync?

Switching between a **home PC**, **work laptop**, or mixing **Windows and macOS** shouldn't mean spending a whole afternoon trying to remember what apps you actually used, hunting down portable tools, or worrying about bloated third-party app managers.

**AppSync** compares software inventories on Windows and macOS. Review which apps are missing or older, inspect their sources, then select what to install. AppSync does not migrate accounts, licenses or user data.

<br />

<div align="center">
  <img src="./docs/assets/feature-bento.png" alt="AppSync Core Capabilities" width="100%" />
</div>

---

## Quick Start (Windows & macOS)

### Download a release

Check the files available on [GitHub Releases](https://github.com/c-mikey/appsync/releases/latest) against `SHA256SUMS.txt`. On Windows x64, use the EXE and keep its data folder when upgrading. On macOS, use the arm64 DMG for Apple Silicon or amd64 for Intel. Mac builds are ad hoc signed and have no Apple notarization.

Enable sharing on both devices before pairing on a trusted LAN. Re-enable it after restarting. Internet codes exchange encrypted snapshots through ntfy.sh. Check the snapshot time, filter the comparison and review the version and source of each selected app. A browser or wizard launch still requires manual follow-up.

### Option 2: Build from Source

Prerequisites: Node.js 22.6+, Wails v3 CLI, Go 1.26+ (matching [src/go.mod](./src/go.mod)).

```powershell
# Windows: build frontend and compile single-file binary to bin\appsync.exe
.\scripts\build.ps1

# Run all Go unit test suites
cd src
go test -v ./...
```

```bash
# macOS (Apple Silicon / Intel)
cd src/frontend && npm ci && npm run build
cd .. && CGO_ENABLED=1 go build -ldflags "-s -w" -o ../bin/appsync .
```

---

## Scope and privacy

- A scan can miss apps. Ambiguous identities and unknown versions need review. Background checks for third-party updates currently focus on GitHub Releases.
- A matching release checksum confirms file integrity. It does not authenticate the publisher. Only installations confirmed by a new local scan count as verified.
- Pairing shares device names, frequently used apps, versions, shareable sources and icons. The relay controls snapshot retention. LAN sharing uses HTTP. Only use trusted networks and peers.
- Git sync commits the local inventory separately from paired snapshots. Choose a private repository. Portable backups include selected program files only. Back up personal data and app settings separately.
- Clipboard capture for cloud links defaults to off on new configurations. Existing settings are preserved. Optional AI services receive app metadata for identification.
- Review cleanup items individually. Some uninstall operations cannot be undone.

## License

[MIT License](./LICENSE)
