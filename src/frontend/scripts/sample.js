// Offline replacements for the Wails bridge. Never load desktop data in a capture.
const local = [
  ["7-Zip", "24.09", { wingetId: "7zip.7zip" }],
  ["Firefox", "140.0", { wingetId: "Mozilla.Firefox" }],
  ["Git", "2.49.0", { wingetId: "Git.Git" }],
  ["Obsidian", "1.14.5", { githubRepo: "obsidianmd/obsidian-releases" }],
  ["PowerToys", "0.91.1", { githubRepo: "microsoft/PowerToys" }],
  ["Visual Studio Code", "1.100.0", { wingetId: "Microsoft.VisualStudioCode" }],
].map(([displayName, version, source]) => ({
  appId: displayName, displayName, version, source, installKind: "installer",
  actuallyUsed: true, sourceStatus: "identified",
}));

const items = [
  ["Everything", "1.4.1.1026", "winget", { wingetId: "voidtools.Everything" }],
  ["KeePassXC", "2.7.10", "github_release", { githubRepo: "keepassxreboot/keepassxc" }],
  ["ShareX", "17.1.0", "github_release", { githubRepo: "ShareX/ShareX" }],
  ["VLC", "3.0.21", "winget", { wingetId: "VideoLAN.VLC" }],
  ["Zotero", "7.0.15", "website", { downloadPageUrl: "https://www.zotero.org/download/" }],
].map(([displayName, remoteVersion, installChannel, source]) => ({
  appId: displayName, displayName, remoteVersion, installChannel, status: "missing_on_local",
  remoteApp: { appId: displayName, displayName, version: remoteVersion, source },
}));

const remote = { machineId: "sample", machineName: "工作电脑", appCount: items.length + 3 };
export const Window = { IsMaximised: async () => false };
export const Browser = {};
export const api = {
  getConfig: async () => ({ machineName: "个人电脑" }),
  getLastScan: async () => ({ manifest: { apps: local }, summary: {} }),
  listSyncedMachines: async () => [remote],
  compareWithMachine: async () => ({
    remoteMachineName: remote.machineName, items, missingCount: items.length, freshness: "live",
  }),
  checkAllUpdates: async () => ({
    updatesFound: 1, results: { Obsidian: { hasUpdate: true, latestVersion: "1.16.2" } },
  }),
  probeAIProviders: async () => [],
  getAPIPresets: async () => [],
  consumePendingEnrollPath: async () => "",
  isAutoStartEnabled: async () => false,
  getAppIcons: async () => ({}),
  getAppVersion: async () => "",
  checkAppSelfUpdate: async () => ({}),
  getShareStatus: async () => ({}),
};
