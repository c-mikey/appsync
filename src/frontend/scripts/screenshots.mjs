import { createHash } from "node:crypto";
import { existsSync, readFileSync, writeFileSync, mkdirSync, copyFileSync, rmSync } from "node:fs";
import { resolve } from "node:path";
import { pathToFileURL } from "node:url";
import { execFileSync } from "node:child_process";
import assert from "node:assert/strict";

process.chdir(resolve(import.meta.dirname, ".."));
const assets = "../../docs/assets";
const pages = ["missing", "local"];
const work = resolve("../../.toolchain/docs-render");
const manifest = assets + "/screenshots.json";
const inputs = [
  "src/main.tsx", "src/App.tsx", "src/components/AppIcon.tsx", "src/workflow.ts",
  "src/components/InstallReviewModal.tsx", "src/components/UninstallModal.tsx", "src/components/QuickLookSheet.tsx",
  "src/components/PeerConnectPanel.tsx", "src/components/WelcomeGuideSheet.tsx", "src/components/InstallProgressModal.tsx",
  "src/components/Sheet.tsx", "src/components/SettingsSheet.tsx", "src/components/ActionReview.tsx",
  "src/components/SelfUpdateModal.tsx", "src/components/WatcherEnrollPanel.tsx", "src/components/CircularProgress.tsx",
  "src/components/ProgressBar.tsx",
  "src/index.css", "src/assets/appicon.png", "vite.config.ts", "package-lock.json",
  "scripts/capture-api.js", "scripts/capture.html", "scripts/screenshots.mjs",
  "../internal/scanner/icons_common.go", "../internal/scanner/icons_windows.go",
  "../internal/scanner/inbox.go", "../internal/scanner/msix_windows.go", "../internal/scanner/discovery_windows.go",
  "../internal/scanner/registry_windows.go", "../internal/scanner/scanner.go", "../internal/scanner/sources_windows.go",
  "../internal/scanner/metadata_windows.go", "../internal/scanner/shortcuts_windows.go", "../internal/scanner/usage_windows.go",
  "../internal/scanner/product_catalog.go", "../internal/scanner/product_web.go",
  "../internal/scanner/store_listing.go", "../internal/scanner/office_windows.go",
  "../internal/service/migration.go", "../internal/installer/manager.go",
  "../internal/service/install_review.go", "../internal/service/uninstall_review.go",
  "../internal/service/comparison.go", "../internal/service/app_service.go",
  "../internal/service/pairing.go", "../internal/scanner/normalize.go", "../internal/scanner/source_metadata.go",
  "../internal/scanner/known_sources.go", "../internal/scanner/pedigree.go", "../internal/syncer/syncer.go",
  "../internal/service/inventory.go", "../internal/syncer/shareable.go",
  "../../docs/capture/inventory_test.go", "../../docs/capture/loopback.go",
];

function hash(paths) {
  const digest = createHash("sha256");
  for (const path of paths) {
    const bytes = readFileSync(path);
    digest.update(path + "\0").update(path.endsWith(".png") ? bytes : bytes.toString().replaceAll("\r\n", "\n"));
  }
  return digest.digest("hex");
}

function captureInventory() {
  assert.equal(process.platform, "win32", "These screenshots require the Windows scanner");
  assert(existsSync(resolve(work, "portable-apps")), "Prepare the portable apps described in CONTRIBUTING.md");
  const overlay = resolve(work, "capture-overlay.json");
  // Test-only files never become part of the installed app. Bind both peers to loopback.
  writeFileSync(overlay, JSON.stringify({ Replace: {
    [resolve("../internal/service/capture_test.go")]: resolve("../../docs/capture/inventory_test.go"),
    [resolve("../internal/peer/capture_loopback.go")]: resolve("../../docs/capture/loopback.go"),
  } }));
  rmSync(resolve(work, "capture.json"), { force: true });
  execFileSync("go", ["test", "-overlay", overlay, "./internal/service", "-run", "^TestCaptureInventory$", "-v", "-count=1"], {
    cwd: resolve(".."), windowsHide: true, stdio: "inherit",
    env: { ...process.env, CAPTURE_ROOT: work, TEMP: work, TMP: work },
  });
}

async function render() {
  const { build } = await import("vite");
  const browser = [process.env.CHROME_PATH,
    "C:/Program Files/Google/Chrome/Application/chrome.exe",
    "C:/Program Files (x86)/Microsoft/Edge/Application/msedge.exe",
  ].find(path => path && existsSync(path));
  assert(browser, "Set CHROME_PATH to Chrome or Edge");
  mkdirSync(work, { recursive: true });
  captureInventory();
  const fixture = resolve("scripts/capture-api.js");
  await build({
    base: "./",
    resolve: { alias: [
      { find: "appsync-capture", replacement: resolve(work, "capture.json") },
      { find: /^\.\.?\/api$/, replacement: fixture },
      { find: "@wailsio/runtime", replacement: fixture },
    ] },
    build: {
      outDir: resolve(work, "site"), emptyOutDir: true,
      rollupOptions: { input: "scripts/capture.html" },
    },
  });
  const url = pathToFileURL(resolve(work, "site/scripts/capture.html"));
  for (const page of [...pages, "review", "removal"]) {
    const args = ["--headless", "--disable-gpu", "--no-first-run", "--disable-background-networking",
      "--allow-file-access-from-files", "--hide-scrollbars", "--window-size=960,680",
      "--force-device-scale-factor=2", "--virtual-time-budget=5000",
      "--user-data-dir=" + resolve(work, "profile"), url.href + "?" + page];
    const output = resolve(work, page + ".png");
    rmSync(output, { force: true });
    const screenshot = pages.includes(page) ? ["--screenshot=" + output] : [];
    const dom = execFileSync(browser, ["--dump-dom", ...screenshot, ...args], {
      encoding: "utf8", windowsHide: true, timeout: 30000, stdio: ["ignore", "pipe", "pipe"],
    });
    assert.match(dom.slice(0, 300), /data-capture="ready"/, page + " view missing, blocked or missing scanned icons");
    if (!pages.includes(page)) continue;
    const png = readFileSync(output);
    assert.equal(png.readUInt32BE(16), 1920);
    assert.equal(png.readUInt32BE(20), 1360);
  }
  for (const page of pages) copyFileSync(work + "/" + page + ".png", assets + "/" + page + ".png");
}

const generate = process.argv.includes("--render");
if (generate) await render();
const fingerprints = { inputs: hash(inputs) };
for (const page of pages) fingerprints[page] = hash([assets + "/" + page + ".png"]);
if (generate) writeFileSync(manifest, JSON.stringify(fingerprints, null, 2) + "\n");
assert.deepEqual(fingerprints, JSON.parse(readFileSync(manifest)), "Refresh screenshots with npm run docs:render");
for (const name of ["README.md", "README_EN.md"]) {
  const doc = readFileSync("../../" + name, "utf8");
  for (const page of pages) assert(doc.includes('src="./docs/assets/' + page + '.png"'), name + " needs " + page + ".png");
  assert(doc.includes("https://img.shields.io/github/v/release/c-mikey/appsync?"), name + " missing release badge");
  assert(doc.includes("https://github.com/c-mikey/appsync/releases/latest"), name + " missing latest release");
  assert.doesNotMatch(doc, /hero-banner|feature-bento|双机同步|我的软件|动态记账|v\d+\.\d+\.\d+\b/);
}
if (process.env.GITHUB_REF_TYPE === "tag") {
  const tag = process.env.GITHUB_REF_NAME;
  const sections = readFileSync("../../CHANGELOG.md", "utf8").split(/^## /m).slice(1);
  const entry = sections.find(section => section.startsWith("[" + tag.slice(1) + "] "));
  assert(entry?.split("\n").slice(1).join("").trim(), "Missing release notes for " + tag);
}
console.log("README screenshots and release links checked.");
