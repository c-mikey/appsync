// Read-only replay of the Windows scanner and loopback pair. No invented rows,
// sources, icons, versions or update offers. Never link this into the desktop app.
import snapshot from "appsync-capture";

export const Window = { IsMaximised: async () => false };
export const Browser = {};
export const api = {
  getConfig: async () => ({ machineName: snapshot.scan.manifest.machineName }),
  getLastScan: async () => snapshot.scan,
  listSyncedMachines: async () => snapshot.list,
  compareWithMachine: async id => {
    if (id !== snapshot.diff.remoteMachineId) throw Error("Missing recorded comparison");
    return snapshot.diff;
  },
  getAppIcons: async () => snapshot.icons,
  probeAIProviders: async () => [],
  getAPIPresets: async () => [],
  consumePendingEnrollPath: async () => "",
  isAutoStartEnabled: async () => false,
  getAppVersion: async () => "",
  getShareStatus: async () => ({}),
  checkAllUpdates: async () => { throw new Error("Update checks disabled during capture"); },
  checkAppSelfUpdate: async () => null,
};
