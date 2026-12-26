<div align="center">

# AppSync

**Compare two computers and choose which missing apps to install.**

<p>
  <a href="./README.md">简体中文</a> ·
  <a href="./README_EN.md"><strong>English</strong></a> ·
  <a href="https://github.com/c-mikey/appsync/releases/latest"><strong>Download Latest</strong></a> ·
  <a href="./docs/architecture.md">Architecture</a> ·
  <a href="./DESIGN.md">Design System</a> ·
  <a href="./SECURITY.md">Security</a>
</p>

<p>
  <a href="https://github.com/c-mikey/appsync/releases/latest"><img src="https://img.shields.io/github/v/release/c-mikey/appsync?style=flat-square&color=0071e3" alt="Latest release" /></a>
  <img src="https://img.shields.io/badge/Windows-10%20%2F%2011%20x64-0078D6?style=flat-square&logo=windows&logoColor=white" alt="Windows 10/11 x64" />
  <img src="https://img.shields.io/badge/macOS-Apple%20Silicon%20%26%20Intel-111319?style=flat-square&logo=apple&logoColor=white" alt="macOS Apple Silicon & Intel" />
  <img src="https://img.shields.io/badge/License-MIT-248a3d?style=flat-square" alt="MIT License" />
</p>

</div>

<img src="./docs/assets/missing.png" alt="Two of the five missing apps selected for installation in AppSync" width="100%" />

*Main branch test on Windows. Two isolated AppSync instances paired over loopback on one computer. Within the test scope, B shared 11 apps and A already had six. Five remain for selection. No installation has started.*

## Choose what to install

**Missing apps (差异清单)** shows only shared apps absent from this computer. An older local version still counts as installed. Filter by installation method and review the source, version and destination. Alternative versions and previews require a separate selection. Website links require manual installation.

## Manage installed apps

**Local apps (本机软件)** lists installed software. Open an app to see its original installation channel, any verified AppSync installation record and the available download source. An unknown original channel stays unrecorded.

<img src="./docs/assets/local.png" alt="Six Windows packaged apps with their icons, publishers and installed versions" width="100%" />

*Both images replay recorded scan and pairing results in the current frontend. A found six Windows apps in the test scope. Their icons come from installed packages or the Start menu. The missing apps received their icons from B.*

- **Updates** come from supported GitHub releases and, on Windows, WinGet or selected vendor installers. Lock a custom version to exclude it from updates. Check for AppSync itself in Settings.
- **Uninstall** from the app details. Check the version and installation scope on Windows. Each confirmation applies only to the installation you reviewed. Review leftovers after removal. Managed portable apps can be removed from their dedicated folders. Back up important data first.

## Quick Start (Windows & macOS)

### Download a release

Check the files available on [GitHub Releases](https://github.com/c-mikey/appsync/releases/latest) against `SHA256SUMS.txt`. On Windows x64, use the EXE and keep its data folder when upgrading. On macOS, use the arm64 DMG for Apple Silicon or amd64 for Intel. Mac builds are ad hoc signed and have no Apple notarization.

Enable sharing on both devices before pairing on a trusted LAN. Re-enable it after restarting. Internet codes exchange encrypted snapshots through ntfy.sh. Refresh Local apps on both computers, then refresh Missing apps. Exchange a new code for a new internet snapshot.

After downloading, AppSync checks whether the app has already been installed or updated. If a browser or wizard opens, finish the installation there. If Windows requires a restart, AppSync stops the remaining tasks. After restarting, refresh Local apps and select the remaining apps again.

### Build from source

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
cd ..
tag=$(git describe --tags --abbrev=0 --match 'v[0-9]*') &&
  CGO_ENABLED=1 go build -ldflags "-s -w -X github.com/appsync-project/appsync/internal/selfupdate.CurrentVersion=$tag" -o ../bin/appsync .
```

---

## Scope and privacy

- A scan can miss apps. Ambiguous identities and unknown versions need review. AppSync does not migrate accounts, licenses or work files.
- A matching release checksum confirms file integrity. It does not authenticate the publisher. Only installations confirmed by a new local scan count as verified.
- AppSync checks the download location, SHA-256, Windows trust and signer for supported vendor installers from the public WinGet catalog. Fresh installs of TIM use a pinned package from Tencent's official download page. The WinGet command-line route requires a functioning local package manager.
- The receiving computer checks GitHub project identity before offering installation. Unconfirmed repositories lead to a release page for manual review. Windows portable upgrades keep a recovery directory if verification fails or local changes could be lost.
- In Local apps, select **仅看共享清单** to preview which apps the current scan would share. The filter does not change what you share. Pairing exchanges device names, app names, versions, shareable sources and icons. The relay controls snapshot retention. LAN sharing uses HTTP. Only use trusted networks and peers.
- Git sync commits the local inventory separately from paired snapshots. Choose a private repository. Portable backups include selected program files only. Back up personal data and app settings separately.
- Clipboard capture for cloud links defaults to off on new configurations. Existing settings are preserved. Optional AI services receive app metadata for identification.
- Review cleanup items individually. Some uninstall operations cannot be undone.

[Changelog](./CHANGELOG.md) · [Roadmap](./docs/roadmap.md) · [Contributing](./CONTRIBUTING.md)

## License

[MIT License](./LICENSE)
