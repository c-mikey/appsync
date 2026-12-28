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

<img src="./docs/assets/missing.png" alt="Everything and Notepad++ selected from three missing portable apps in AppSync" width="100%" />

*Two isolated AppSync instances paired over loopback on one Windows computer. B shared five portable apps from its test folder. A already had two, so the missing list shows the other three. Two are selected. Installation has yet to start.*

## Choose what to install

Check the local scan time and the date of the saved peer snapshot. The list does not update continuously. **刷新清单** requests a new inventory from the peer and scans this computer. **刷新本机** scans only this computer. Follow the hint to renew the snapshot by pairing again, asking the peer to refresh, or syncing the cloud repository.

**Missing apps (差异清单)** shows only shared apps absent from this computer. An older local version still counts as installed. Use **可选装** to review the source, version and destination before installation. Alternative versions and previews require a separate selection. **需手动获取** opens a website, release page or Microsoft Store listing. Refresh the local list after finishing there. **暂不可安装** explains missing evidence and discontinued products. Conflicting identities are held back to prevent duplicate installs.

## Manage installed apps

AppSync lists installed and portable apps. It skips known Windows inbox tools such as Calculator, Photos and Clock when scanning and comparing devices. Other Microsoft Store apps remain eligible.

**Local apps (本机软件)** lists installed software. Open an app to see its original installation channel, any verified AppSync install or update for the current version, and suggested downloads. A GitHub repository, WinGet package or product website can help you find a download even when the original channel is unknown. Missing channel history does not affect comparison. Updates and removal depend on the available release source, executable and installation evidence.

<img src="./docs/assets/local.png" alt="Rufus and SumatraPDF with their icons, installation types, websites and versions in the local app list" width="100%" />

*Both images replay recorded scan and pairing results in the current frontend. The local list shows Rufus and SumatraPDF from A’s test folder with icons extracted from their executables. The missing list received its icons from B.*

- **Updates** come from supported GitHub releases and, on Windows, WinGet or selected vendor installers. Lock a custom version to exclude it from updates. Check for AppSync itself in Settings.
- **Uninstall** from the app details. Check the version and installation scope on Windows. Each confirmation applies only to the installation you reviewed. Review leftovers after removal. Managed portable apps can be removed from their dedicated folders. Back up important data first.

## Quick Start (Windows & macOS)

### Download a release

Check the files available on [GitHub Releases](https://github.com/c-mikey/appsync/releases/latest) against `SHA256SUMS.txt`. On Windows x64, use the EXE and keep its data folder when upgrading. On macOS, use the arm64 DMG for Apple Silicon or amd64 for Intel. Mac builds are ad hoc signed and have no Apple notarization.

In **Local apps**, refresh the list and select **仅看共享清单** to review the apps being shared. Open **配对与共享** in **Missing apps**.

- On a trusted LAN, enable sharing on both devices before pairing. Re-enable it after restarting. **刷新清单** checks both computers. With a one-way connection, ask the other device to enable sharing and request a refresh to establish the return route.
- Internet codes exchange encrypted snapshots through ntfy.sh. **刷新本机** rescans this device. Exchange a new code for a fresh remote snapshot.
- Direct file transfer requires a trusted LAN and an eligible self-contained portable directory. For installed software the receiving device needs its own installer. It can download supported packages from a vendor or GitHub, or open a page for manual installation.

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
- Automatic recording starts paused and clipboard capture for cloud links defaults to off on new configurations. Existing settings are preserved. Optional AI services receive app metadata for identification.
- Review cleanup items individually. Some uninstall operations cannot be undone.

[Changelog](./CHANGELOG.md) · [Roadmap](./docs/roadmap.md) · [Contributing](./CONTRIBUTING.md)

## License

[MIT License](./LICENSE)
