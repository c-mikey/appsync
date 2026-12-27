// Read-only replay of the Windows scanner and loopback pair. No invented rows,
// sources, icons, versions or update offers. Never link this into the desktop app.
import snapshot from "appsync-capture";

export const Window = { IsMaximised: async () => false };
export const Events = { On: () => () => {} };
export const Browser = {};
export const Dialogs = {};
export const api = {
  reportWindowReady: async () => {},
  getConfig: async () => ({ machineName: snapshot.scan.manifest.machineName }),
  getLastScan: async () => snapshot.scan,
  getInstallBatchState: async () => ({ running: false, tasks: [] }),
  listSyncedMachines: async () => snapshot.list,
  compareWithMachine: async id => {
    if (id !== snapshot.diff.remoteMachineId) throw Error("Missing recorded comparison");
    return snapshot.diff;
  },
  getAppIcons: async () => snapshot.icons,
  getUninstallPlan: async id => {
    if (id !== snapshot.removal.appId) throw Error("Missing recorded removal plan");
    return snapshot.removal;
  },
  prepareInstall: async (machine, ids) => {
    if (machine !== snapshot.diff.remoteMachineId || ids.length !== 1 || ids[0] !== snapshot.review.items[0].appId)
      throw Error("Missing recorded installation review");
    return snapshot.review;
  },
  probeAIProviders: async () => [],
  getAPIPresets: async () => [],
  consumePendingEnrollPath: async () => "",
  isAutoStartEnabled: async () => false,
  getAppVersion: async () => "",
  getShareActivity: async () => ({hosting: false, waitingForPeer: false}),
  checkAllUpdates: async () => { throw new Error("Update checks disabled during capture"); },
  checkAppSelfUpdate: async () => null,
};
