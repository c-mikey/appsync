import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { existsSync, readFileSync } from "node:fs";
import { resolve } from "node:path";
import { pathToFileURL } from "node:url";
import { build } from "vite";
import { updateHighlights } from "../src/updateNotes.ts";

process.chdir(resolve(import.meta.dirname, ".."));
const entries = readFileSync("../../CHANGELOG.md", "utf8").split(/^## /m).slice(1);
const latest = entries.find(entry => /^\[\d/.test(entry))?.match(/^\[([^\]]+)\]/)?.[1];
const tag = process.argv[2] ?? (process.env.GITHUB_REF_TYPE === "tag" ? process.env.GITHUB_REF_NAME : "v" + latest);
assert.match(tag, /^v\d+\.\d+\.\d+(?:-[\w.-]+)?$/);
const details = entries.filter(entry => entry.startsWith("[" + tag.slice(1) + "] "));
assert(details.length === 1 && details[0].split("\n").slice(1).join("").trim(), "Missing or duplicate CHANGELOG entry for " + tag);
const previous = entries[entries.indexOf(details[0]) + 1]?.match(/^\[(\d[^\]]*)\]/)?.[1];
const body = readFileSync("../../docs/releases/" + tag + ".txt", "utf8").trim().replaceAll("\r\n", "\n");
const items = updateHighlights(body);
assert(items.length && items.map(item => "• " + item).join("\n\n") === body,
  "Provide 1–3 short, distinct, plain-text highlights prefixed with • and separated by blank lines for " + tag);

// Exercise the production modal without network access or an updater bridge.
const browser = [process.env.CHROME_PATH,
  "C:/Program Files/Google/Chrome/Application/chrome.exe",
  "C:/Program Files (x86)/Microsoft/Edge/Application/msedge.exe",
].find(path => path && existsSync(path));
assert(browser, "Set CHROME_PATH to Chrome or Edge");
const work = resolve("../../.toolchain/release-check", tag);
const input = "scripts/update-dialog.html";
await build({
  base: "./",
  define: { __RELEASE__: JSON.stringify({ version: tag.slice(1), previous, body, items }) },
  plugins: [{
    name: "offline-update-dialog",
    resolveId(id) { if (id === "@wailsio/runtime") return "\0offline-bridge"; },
    load(id) { if (id === "\0offline-bridge") return "export const Browser = {};"; },
  }],
  build: { outDir: resolve(work, "site"), emptyOutDir: true, rollupOptions: { input } },
});
const url = pathToFileURL(resolve(work, "site", input));
for (const theme of ["light", "dark"]) {
  const image = resolve(work, theme + ".png");
  const dom = execFileSync(browser, ["--headless", "--disable-gpu", "--no-first-run", "--disable-background-networking",
    "--allow-file-access-from-files", "--window-size=880,600", "--force-device-scale-factor=1", "--virtual-time-budget=3000",
    "--user-data-dir=" + resolve(work, "profile"), "--dump-dom", "--screenshot=" + image, url.href + "?" + theme],
    { encoding: "utf8", windowsHide: true, timeout: 30000, stdio: ["ignore", "pipe", "pipe"] });
  assert(dom.includes('data-release-check="ready"'), "Verify summary, controls, hidden hashes and layout in " + image);
  console.log("Checked " + tag + " update dialog: " + image);
}
