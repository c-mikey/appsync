import test from "node:test";
import assert from "node:assert/strict";
import { updateHighlights } from "../src/updateNotes.ts";
import {
  afterUninstaller, batchSummary, canBatchInstall, canInstall, channelLabel, comparisonRefresh, comparisonRequestAction, createShareStatusLoader, downloadSource,
  includePairedDevice, inventoryCaption, matchesLocal, taskOutcome, installAction, installActionNotice, installationOrigin, installReviewRequiresRefresh, matchesMissing, missingPriority, needsConsent,
  packageScanNotice, peerIconKey, canBatchIdentify, sourceRemoved, trackSnapshotRefresh, previewRelease, productTitle, readPreference, sameInstallBatch, savePreference, selectedInstallItems,
  pairingCode, pairingPIN, retainSelections, retrySelection, settlingInstallBatch, snapshotTime, sourceHint, verifiedDeployment, verifiedInstalledApp, working, softwareUpdateSummary, updateInventoryKey, readableVersion,
} from "../src/workflow.ts";

test("show only the independently written highlights in the update dialog", () => {
  assert.deepEqual(updateHighlights("• 优化安装提示。\r\n\r\n• 修复进度停在 90% 的问题。\r\n"),
    ["优化安装提示。", "修复进度停在 90% 的问题。"]);
  for (const body of [undefined, "", "## AppSync v1.2.3\n### 本次更新\n- 修复进度", "• 优化提示。\n### 使用说明",
    "• AppSync v1.2.3", "• `文件名`", "• [链接](https://example.org)", "• SHA-256", "• " + "a".repeat(64),
    "• " + "新".repeat(73), "• 一\n• 二\n• 三\n• 四", "• 一\n• 一"]) {
    assert.deepEqual(updateHighlights(body), []);
  }
});

test("a successful pair exposes the device menu before its inventory finishes loading", () => {
  const reply = { success: true, machineId: "b", machineName: "Office", appCount: 12, mode: "lan_direct" };
  const original = [{ machineId: "a", isCurrent: true }];
  const list = includePairedDevice(original, reply);
  assert.equal(list.length, 2);
  assert.equal(list[1].machineName, "Office");
  assert.equal(list[1].appCount, 12);
  assert.equal(list[1].refreshMode, undefined);
  assert.equal(original.length, 1);
  assert.equal(includePairedDevice(list, reply), list);
  assert.equal(includePairedDevice(original, {...reply, success: false}), original);
  assert.equal(includePairedDevice(original, {...reply, mode: "public_relay"})[1].refreshMode, "relay");
});

test("refresh only promises a remote scan when a direct route exists", () => {
  assert.equal(comparisonRefresh("direct").live, true);
  assert.match(comparisonRefresh("direct").hint, /不会实时更新.*刷新清单.*两台电脑/);
  for (const mode of ["cloud", "relay", "incoming", "saved", undefined]) {
    assert.equal(comparisonRefresh(mode).live, false);
    assert.equal(comparisonRefresh(mode).label, "刷新本机");
    assert.match(comparisonRefresh(mode).hint, /已保存在本机，不会实时更新.*只扫描这台电脑/);
  }
  assert.match(comparisonRefresh("saved").hint, /重新配对/);
  assert.doesNotMatch(comparisonRefresh(undefined).hint, /重新配对/);
  assert.match(comparisonRefresh("relay").hint, /公网配对码/);
  assert.match(comparisonRefresh("incoming").hint, /对方开启共享/);
  assert.match(comparisonRefresh("cloud").hint, /同步云仓/);
});

test("local and peer snapshots show an unambiguous date or an explicit unknown time", () => {
  assert.match(snapshotTime("2026-12-24T00:03:00"), /2026.*12.*24.*00:03/);
  assert.match(snapshotTime("2025-01-01T22:15:00"), /2025.*1.*1.*22:15/);
  for (const invalid of ["", "bad date", undefined]) assert.equal(snapshotTime(invalid), "时间未知");
});

test("package coverage distinguishes both sides and clears after recovery", () => {
  assert.equal(packageScanNotice(false, false), "");
  assert.match(packageScanNotice(true, false), /^本机.*不完整/);
  assert.match(packageScanNotice(false, true), /^对方电脑.*不完整/);
  assert.match(packageScanNotice(true, true), /^两台电脑.*不完整/);
  const partial = {remoteMachineId:"test",remoteUpdatedAt:"now",remoteStoreScanIncomplete:true,freshness:"live"};
  const complete = {...partial, remoteStoreScanIncomplete:false, freshness:"cached"};
  const failures = new Map();
  trackSnapshotRefresh(partial, failures);
  assert.equal(trackSnapshotRefresh(complete, failures).remoteStoreScanIncomplete, false);
});

test("product labels show the recorded version once without losing an edition or architecture", () => {
  assert.equal(productTitle("Antigravity 2.42.0", "2.42.0"), "Antigravity");
  assert.equal(productTitle("WinRAR 4.10 (64 位)", "4.10.0"), "WinRAR (64 位)");
  assert.equal(productTitle("CAD快速看图v6.5.3.105", "6.5.3.105"), "CAD快速看图");
  assert.equal(productTitle("Python 3.15.1 (64-bit)", "3.15.1"), "Python (64-bit)");
  assert.equal(productTitle("T3 Code (Beta) 0.1.18", "v0.1.18"), "T3 Code (Beta)");
  for (const [name, version] of [["Adobe Photoshop 2025", "2025"], ["Dev1.2.3", "1.2.3"],
    ["Editor 1.2", "1.2.1"], ["App 1.2 Beta", "1.2"], ["Editor 0.0.0", "0.0.0"], ["7-Zip 24.09", ""]]) {
    assert.equal(productTitle(name, version), name);
  }
  assert.equal(matchesLocal({displayName: "Antigravity", version: "2.42.0"}, "2.42.0"), true);
});

test("software updates distinguish skipped packages, timeouts and actual checks", () => {
  const empty = { checkedCount: 0, skippedLocked: 2, updatesFound: 0, results: {} };
  assert.match(softwareUpdateSummary(empty).message, /没有可自动检查的软件.*跳过 2 款/);
  const partial = { ...empty, checkedCount: 3, results: { first: {failed:true}, next: {}, last: {} } };
  const summary = softwareUpdateSummary(partial);
  assert.equal(summary.completed, 2);
  assert.equal(summary.failures, 1);
  assert.doesNotMatch(summary.message, /未发现新版|已是最新/);
  assert.match(softwareUpdateSummary({ ...partial, updatesFound: 1 }).message, /有新版 1 款.*1 款检查失败/);
  assert.match(softwareUpdateSummary({ ...partial, results: {} }).message, /已检查 3 款，未发现新版/);
  assert.equal(readableVersion("0.0.0.0"), "版本未知");
});

test("a repeated inventory check ignores usage, invalidates changed update targets", () => {
  const a = { appId: "a", displayName: "A", source: { githubRepo: "vendor/A" }, version: "1" };
  const b = { appId: "b", displayName: "B", version: "3" };
  const key = updateInventoryKey([a,b]);
  assert.equal(key, updateInventoryKey([b, { ...a, lastSeenAt: "now", actuallyUsed: true }]));
  for (const difference of [{source: {}}, {version:"2"}, {customLocked:true}, {locationUnavailable:true}, {installPath:"other"}]) {
    assert.notEqual(key, updateInventoryKey([{...a,...difference},b]));
  }
});

test("preference failures do not interrupt startup or a successful comparison", t => {
  const original = Object.getOwnPropertyDescriptor(globalThis, "localStorage");
  t.after(() => {
    if (original) Object.defineProperty(globalThis, "localStorage", original);
    else delete globalThis.localStorage;
  });
  Object.defineProperty(globalThis, "localStorage", {
    configurable: true, get() { throw new Error("storage blocked"); },
  });
  assert.equal(readPreference("appsync_theme"), null);
  assert.doesNotThrow(() => savePreference("appsync_guide_seen", "1"));
  Object.defineProperty(globalThis, "localStorage", {
    configurable: true, value: {
      getItem: key => key === "appsync_remote" ? "old-pc" : null,
      setItem() { throw new Error("quota exceeded"); },
    },
  });
  assert.equal(readPreference("appsync_remote"), "old-pc");
  assert.doesNotThrow(() => savePreference("appsync_remote", "new-pc"));
});

test("confirm makes the install method and preview consent explicit", () => {
  assert.equal(previewRelease({tag:"v0.3.11-platform-preview.1"}),true);
  assert.equal(previewRelease({tag:"v0.4.7"}),false);
  assert.equal(previewRelease({tag:"v0.4.7",prerelease:true}),true);
  assert.match(installAction({kind:"portable",chooseRoot:true},false),/解压.*无安装向导/);
  assert.match(installAction({kind:"portable",chooseRoot:false},false),/替换原便携目录/);
  assert.match(installAction({kind:"installer"},false),/运行安装程序/);
  assert.match(installAction({kind:"website"},false),/打开来源网站/);
  assert.match(installAction({kind:"installer",reason:"不匹配"},false),/无法继续/);
});
test("a different version requires separate consent and protected sources stay distinct", () => {
  assert.equal(needsConsent({kind:"installer",tag:"x64",alternative:"1.2 → 1.3"}),true);
  assert.equal(needsConsent({kind:"installer",tag:"x64"}),false);
  assert.notEqual(peerIconKey("A","app"),peerIconKey("B","app"));
  assert.notEqual(peerIconKey("A","app"),"app");
  assert.equal(downloadSource({source:{resolvedBy:"registry_url",homepageUrl:"https://vendor.example/support"}}).prefix,"登记网站");
  assert.equal(installationOrigin({source:{resolvedBy:"product_catalog"}}),"未记录");
  assert.match(installAction({kind:"installer",channel:"winget_manifest"},false),/Windows 签名/);
  assert.ok(missingPriority(missing)<missingPriority({...missing,installChannel:"website"}));
  assert.ok(missingPriority({...missing,installChannel:"website"})<missingPriority({...missing,installBlockedReason:"no source"}));
});
test("review retries retain only eligible, unchanged selections and require fresh preview consent", () => {
  const regular = { appId: "regular", version: "1.2", kind: "installer", digest: "original" };
  const unchecked = { ...regular, appId: "unchecked" };
  const portable = { ...regular, appId: "portable", kind: "portable", chooseRoot: true, target: "D:/Apps/Portable" };
  const preview = { ...regular, appId: "preview", tag: "v1.2-preview.1" };
  const alternative = { ...regular, appId: "alternative", alternative: "1.2 → 1.3" };
  const blocked = { ...regular, appId: "blocked", reason: "目标无法访问" };
  const items = [regular, unchecked, portable, preview, alternative, blocked];
  assert.deepEqual([...selectedInstallItems(items)], ["regular", "unchecked", "portable"]);

  const previous = { items, selected: new Set(["regular", "portable", "preview", "alternative"]) };
  assert.deepEqual([...selectedInstallItems(items, previous)], ["regular", "portable"]);
  assert.deepEqual([...selectedInstallItems([
    { ...regular, digest: "changed" },
    unchecked,
    { ...portable, target: "E:/Apps/Portable" },
    preview,
    { ...alternative, alternative: undefined },
    { ...blocked, reason: "" },
    { ...regular, appId: "new" },
  ], previous)], []);
  assert.deepEqual([...selectedInstallItems(items, { ...previous, selected: new Set() })], []);
});
test("stale reviews need refreshed inventory or update information", () => {
  for (const error of [
    "RuntimeError: 确认已过期，请重新核对安装信息",
    "本机已安装此软件",
    "安装计划已变更，请刷新差异清单并重新确认",
    "GitHub 返回的发布标签已变更，请刷新后重新确认",
    "更新信息已变更，请重新检查更新",
    "清单已改变，请返回列表重新选择",
  ]) assert.equal(installReviewRequiresRefresh(error), true);
  assert.equal(installReviewRequiresRefresh("暂时无法连接下载来源"), false);
});
test("deployment navigation follows the verified local ID even with a different name", () => {
  const task = { status: "done", appId: "peer-app", verifiedAppId: "local-app", displayName: "Remote name" };
  const unrelated = { appId: "peer-app", displayName: "Remote name" };
  const installed = { appId: "local-app", displayName: "Local name" };
  assert.equal(verifiedInstalledApp(task, [unrelated, installed]), installed);
  assert.equal(verifiedInstalledApp(task, [unrelated]), undefined);
  assert.equal(verifiedInstalledApp(task, [{ ...installed, locationUnavailable: true }]), undefined);
  assert.equal(verifiedInstalledApp({ ...task, verifiedAppId: undefined }, [unrelated, installed]), undefined);
  assert.equal(verifiedInstalledApp({ ...task, status: "unverified" }, [installed]), undefined);
});
const app = {displayName: "Sip", source: {githubRepo: "joeseesun/sip", wingetId:"Test.Sip"}};
const missing = {displayName: "Sip", status:"missing_on_local", remoteApp:app, installChannel:"github_release"};

test("re-review is scoped to the same peer and the exact uncompleted items", () => {
  const a = {...missing,appId:"a",remoteVersion:"0.5.6"};
  const b = {...a,appId:"b"};
  const c = {...a,appId:"c"};
  const source = {machine:"peer",items:[a,b,c]};
  const current = {remoteMachineId:"peer",items:[a,b,c]};
  const batch = {tasks:[{appId:"a",status:"done"},{appId:"b",status:"cancelled"},{appId:"c",status:"failed"}]};
  assert.deepEqual(retrySelection(batch,source,current),[b,c]);
  for (const items of [[a,b], [a,b,b], [b,{...c,remoteVersion:"0.5.7"}],
      [b,{...c,remoteApp:{...app,source:{githubRepo:"other/repo"}}}], [b,{...c,installTargetPath:"D:/other"}],
      [b,{...c,installBlockedReason:"locked"}], [b,{...c,installChannel:"website"}]]) {
    assert.deepEqual(retrySelection(batch,source,{ ...current, items }),[]);
  }
  assert.deepEqual(retrySelection(batch,source,{...current,remoteMachineId:"other"}),[]);
  assert.deepEqual(retrySelection({...batch,running:true},source,current),[]);
  assert.deepEqual(retrySelection({...batch,refreshError:"error"},source,current),[]);
  assert.deepEqual(retrySelection({...batch,tasks:[...batch.tasks,{appId:"d",status:"unverified"}]},source,current),[]);
  assert.deepEqual(retrySelection(batch,null,current),[]);
});

test("manual installation observations never count as verified deployment", () => {
  for (const status of ["opened_store","opened_browser"]) {
    const before = { tasks:[{appId:"remote",status}], succeeded:0, total:1 };
    const task = { ...before.tasks[0],detectedAppId:"local",detectedVersion:"6.0" };
    const after = { ...before, tasks:[task] };
    assert.equal(sameInstallBatch(before,after),false);
    assert.equal(taskOutcome(before),"manual");
    assert.equal(taskOutcome(after),"detected");
    assert.equal(batchSummary(after),"本机已识别 1");
    assert.equal(verifiedInstalledApp(task,[{appId:"local"}]),undefined);
    assert.equal(taskOutcome({...after,tasks:[{...task,status:"unverified"}]}),"review");
  }
});
const older = {...missing, status:"outdated_local", localApp:app};

test("refresh only retains the same actionable product and the same installation plan", () => {
  const first = {...missing, appId:"sip", remoteVersion:"1.2", installTargetPath:"D:/Apps"};
  const same = {...first, remoteApp:{...app,lastSeenAt:"2026-12-27"}};
  const other = {...first, appId:"other"};
  assert.deepEqual(retainSelections([first], [other, same]), [same]);
  for (const change of [
    {installChannel:"website"}, {installChannel:"lan_peer"}, {installBlockedReason:"offline"},
    {installTargetPath:"C:/Apps"}, {remoteVersion:"1.3"}, {localApp:app},
    {remoteApp:{...app,customLocked:true}}, {remoteApp:{...app,signerSubject:"new signer"}},
    {remoteApp:{...app,source:{githubRepo:"vendor/other"}}}, {remoteApp:{...app,backupAsset:{sha256:"changed"}}},
  ]) assert.deepEqual(retainSelections([first], [{...first,...change}]), []);
  assert.ok(!canBatchInstall({...first, installChannel:"website"}));
  assert.deepEqual(retainSelections([first], []), []);
});

test("pairing distinguishes a PIN from a share code and preserves the LAN device payload", () => {
  assert.equal(pairingPIN(" ００１-２３４ "), "001234");
  assert.equal(pairingPIN("12 345 6"), "123456");
  for (const bad of ["12345","123-4567","abcdef","1e0006",""]) assert.equal(pairingPIN(bad),"");
  assert.equal(pairingCode(" APPSYNC-LAN:aB_C-dE89 "), "APPSYNC-LAN:aB_C-dE89");
  assert.equal(pairingCode("8492-JADE-Fox"), "8492-jade-fox");
  for (const bad of ["123456","123-456","APPSYNC-LAN:","APPSYNC-LAN:a#b","app-name"]) assert.equal(pairingCode(bad),"");
});

test("receipts, metadata and management cannot stand in for original installation evidence", () => {
  for (const signal of ["package_receipt:app_store", "install_channel:app_store", "install_channel:homebrew", "manager_registration:homebrew_cask"]) {
    assert.match(installationOrigin({exactSignals:[signal]}), /安装渠道未记录/);
  }
  const clue = {source:{kind:"metadata_web", resolvedBy:"electron_meta", homepageUrl:"https://example.org/"}};
  assert.match(downloadSource(clue).prefix,/待核验/);
  assert.match(sourceHint(clue),/待核验/);
});

test("a delayed uninstall is rechecked without launching twice or authorizing cleanup on reboot", () => {
  assert.equal(afterUninstaller({success:true,exitCode:0},false),"scan");
  assert.equal(afterUninstaller({success:true,exitCode:0},true),"finished");
  assert.equal(afterUninstaller({success:false,reviewPending:true,exitCode:0},false),"review_error");
  assert.equal(afterUninstaller({success:false,reviewPending:true,exitCode:0},true),"plan");
  assert.equal(afterUninstaller({success:true,skipped:true},false),"plan");
  assert.equal(afterUninstaller({success:false,exitCode:1602},false),"plan");
  for (const exitCode of [1641,3010]) assert.equal(afterUninstaller({success:true,reviewPending:true,exitCode},false),"restart");
});
test("only absent applications can be selected, irrespective of version or search", () => {
  assert.equal(matchesMissing(missing, " JOESEESUN "), true);
  assert.equal(matchesMissing(missing, "other"), false);
  assert.equal(canInstall(missing),true);
  for (const status of ["version_unknown","ambiguous","outdated_local","local_newer","local_only","synced"]) {
    assert.equal(matchesMissing({...missing,status}, ""),false);
    assert.equal(canInstall({...missing,status}),false);
  }
  for (const change of [{installBlockedReason:"locked"},{localApp:app},{remoteApp:{customLocked:true}},
    {remoteApp:{locationUnavailable:true}}, {installChannel:""}, {remoteApp:null}])
    assert.equal(canInstall({...missing, ...change}), false);
});
test("download recommendations are distinct from original installation evidence", () => {
  assert.match(sourceHint({sourceStatus:"identified",source:{homepageUrl:"https://example.org/"}}), /仅有网站/);
  assert.match(sourceHint({sourceStatus:"identified",source:{wingetId:"Vendor.App"}}), /候选来源/);
  assert.match(downloadSource({source:{resolvedBy:"product_catalog",wingetId:"Vendor.App"}}).prefix, /候选/);
  const tim = downloadSource({source:{resolvedBy:"product_catalog",wingetId:"Tencent.TIM"}});
  assert.equal(tim.address,"https://tim.qq.com/download.html");
  assert.match(tim.label,/腾讯 TIM 官方下载页/);
  assert.equal(installationOrigin({...app,exactSignals:["winget_catalog_match"]}), "未记录");
  assert.equal(installationOrigin({...app,exactSignals:["install_channel:winget"]}), "WinGet");
  assert.match(downloadSource(app).label, /GitHub/);
  assert.equal(downloadSource(app).address,"https://github.com/joeseesun/sip");
  assert.match(channelLabel({...missing,installChannel:"winget"}, false),/WinGet/);
  assert.match(channelLabel({...missing,installChannel:"lan_peer"}, false),/局域网/);
  assert.match(channelLabel(missing, true), /GitHub/);
});
test("Git catalog matches, WinGet directories and unavailable sources never imply how an app was installed", () => {
  const git = {displayName:"Git", installKind:"installer", sourceStatus:"identified", exactSignals:["builtin_catalog"],
    source:{kind:"github_release", resolvedBy:"builtin_catalog", githubRepo:"git-for-windows/git"}};
  assert.equal(installationOrigin(git), "未记录");
  assert.equal(downloadSource(git).prefix, "下载候选");
  assert.equal(inventoryCaption(git), "安装版 · GitHub 候选仓库 · git-for-windows/git");
  assert.equal(inventoryCaption({...git,source:{resolvedBy:"winget_catalog",wingetId:"Vendor.App"}}), "安装版 · WinGet 候选包 · Vendor.App");
  assert.equal(inventoryCaption({...git,source:{resolvedBy:"product_catalog",wingetId:"Vendor.App"}}), "安装版 · 厂商安装包候选 · Vendor.App");
  assert.equal(inventoryCaption({...git,source:{kind:"unknown"}}), "安装版 · 下载来源未知");
  assert.equal(inventoryCaption({...git,installKind:"unknown",source:{kind:"unknown"}}), "安装方式待确认 · 下载来源未知");
  assert.equal(inventoryCaption({...git,installKind:"msix",source:{kind:"msix",msixFamily:"Family"}}), "Windows 应用包");
  assert.equal(inventoryCaption({...git,installKind:"unknown",source:{kind:"official_web",homepageUrl:"https://example.org/"}}), "安装方式待确认 · 产品网站 · example.org");
  assert.match(inventoryCaption({...git,source:{...git.source,resolvedBy:"ai_engine"}}), /^安装版 · AI 建议，待确认/);
  assert.match(inventoryCaption({...git,source:{...git.source,resolvedBy:"manual_user"}}), /^安装版 · 手动指定 · GitHub/);
});
test("current build receipts distinguish installs, upgrades and legacy evidence even after a source edit", () => {
  const base = {installKind:"installer", source:{kind:"github_release",githubRepo:"new/source",resolvedBy:"manual_user"}};
  const legacy = {...base,exactSignals:["verified_deployment:github_release"]};
  const upgrade = {...base,exactSignals:[...legacy.exactSignals, "deployment_operation:update", "deployment_package:old/source"]};
  assert.deepEqual(verifiedDeployment(upgrade), {action:"经 AppSync 更新",channel:"GitHub Releases",packageId:"old/source"});
  assert.equal(inventoryCaption(upgrade), "安装版 · 经 AppSync 更新 · GitHub Releases");
  assert.equal(installationOrigin(upgrade), "未记录");
  assert.equal(downloadSource(upgrade).label, "GitHub · new/source");
  assert.equal(inventoryCaption(legacy), "安装版 · AppSync 已核验 · GitHub Releases");
  assert.equal(inventoryCaption({...base,exactSignals:["verified_deployment:lan_peer","deployment_operation:install"]}), "安装版 · 经 AppSync 安装 · 配对电脑");
  assert.equal(verifiedDeployment({...base,exactSignals:["deployment_operation:install"]}), undefined);
  assert.equal(verifiedDeployment({...base,exactSignals:["verified_deployment:constructor"]}), undefined);
});
test("manual steps and cancellations are terminal but cannot be counted as verified", () => {
  const tasks = ["done","opened_browser","unverified","cancelled","failed"].map(status=>({status}));
  assert.equal(tasks.some(working), false);
  assert.equal(working({status:"installing"}),true);
  assert.equal(batchSummary({tasks}), "已验证 1 · 需手动安装 1 · 待复核 1 · 失败 1 · 已取消 1");
});

test("inventory changes queue behind a live refresh and switching devices stays responsive", () => {
  const live = { machineId: "laptop", mode: "live" };
  assert.equal(comparisonRequestAction(live, "laptop", "inventory"), "queue");
  assert.equal(comparisonRequestAction(live, "laptop", "live"), "keep");
  assert.equal(comparisonRequestAction(live, "laptop", "select"), "keep");
  assert.equal(comparisonRequestAction(live, "desktop", "select"), "start");
  assert.equal(comparisonRequestAction({ ...live, mode: "select" }, "laptop", "live"), "start");
  assert.equal(comparisonRequestAction(null, "laptop", "inventory"), "start");
});

test("a removed source is explicit and excluded from the batch lookup count", () => {
  const unknown = { installKind: "installer", sourceStatus: "unresolved", source: {kind:"unknown"} };
  const removed = { ...unknown, source: {kind:"unknown", resolvedBy:"manual_user"} };
  assert.equal(sourceRemoved(removed), true);
  assert.equal(sourceRemoved(unknown), false);
  assert.equal(sourceRemoved({source:{kind:"github_release",resolvedBy:"manual_user"}}), false);
  assert.equal(inventoryCaption(removed), "安装版 · 已移除下载来源");
  assert.match(sourceHint(removed), /批量查源会跳过/);
  const list = [unknown, removed, {...unknown,customLocked:true}, {...unknown,locationUnavailable:true}, {...unknown,sourceStatus:"identified"}];
  assert.deepEqual(list.filter(canBatchIdentify), [unknown]);
});

test("switching devices and local scans keep failures scoped to the same saved snapshot", () => {
  const failures = new Map();
  const read = next => trackSnapshotRefresh(next, failures);
  const cached = { remoteMachineId: "laptop", remoteUpdatedAt: "2026-12-26", freshness: "cached", items: [] };
  const live = { ...cached, freshness: "live", items: [{ appId: "newly-installed" }] };
  assert.equal(read(live), live);
  assert.equal(read(cached), cached);
  const fallback = { ...cached, refreshError: "peer offline" };
  assert.equal(read(fallback), fallback);
  const anotherDevice = { ...cached, remoteMachineId: "desktop" };
  assert.equal(read(anotherDevice), anotherDevice);
  read({...anotherDevice,refreshError:"timeout"});
  assert.deepEqual(read(cached), fallback);
  const nextError = {...cached,refreshError:"different error"};
  assert.equal(read(nextError), nextError);
  assert.deepEqual(read(cached), nextError);
  assert.equal(read(live), live);
  assert.equal(read(cached), cached);
  assert.equal(read(anotherDevice).refreshError, "timeout");
  read(fallback);
  const anotherSnapshot = { ...cached, remoteUpdatedAt: "2026-12-27" };
  assert.equal(read(anotherSnapshot), anotherSnapshot);
  assert.equal(read(cached), cached);
  read({...anotherDevice,remoteUpdatedAt:""});
  assert.equal(failures.size,0);
  assert.equal(cached.refreshError, undefined);
});

test("closing LAN share invalidates a pending status poll", async () => {
  const open = { hosting: true };
  const closed = { hosting: false };
  let finishPoll;
  let finishStop;
  let reads = 0;
  const published = [];
  const status = createShareStatusLoader(() => {
    reads++;
    return new Promise(resolve => { finishPoll = resolve; });
  }, next => published.push(next));
  const poll = status.poll(() => true);
  const stop = status.update(() => new Promise(resolve => { finishStop = resolve; }));
  await status.poll(() => true);
  assert.equal(reads, 1);
  assert.equal(await status.update(() => assert.fail("share changes must not overlap")), undefined);
  finishStop(closed);
  await stop;
  finishPoll(open);
  await poll;
  assert.deepEqual(published, [closed]);

  const laterPoll = status.poll(() => true);
  finishPoll(closed);
  await laterPoll;
  assert.deepEqual(published, [closed, closed]);
});

test("management waits for native reconciliation even when every requested product is verified", () => {
  const verified = {status:"done", verifiedAppId:"local", progress:100};
  const settling = {running:true, total:1, completed:1, succeeded:1, tasks:[verified]};
  assert.match(installActionNotice(settling), /刷新本机清单/);
  assert.match(installActionNotice({...settling, total:2, tasks:[verified, {status:"installing"}]}), /安装或更新/);
  assert.equal(installActionNotice({...settling, running:false}), "");
  assert.equal(installActionNotice(null), "");
});

test("completed task rows can precede batch cleanup and unchanged polls preserve the previous state", () => {
  const settling = { running: true, startedAt: "start", total: 1, completed: 1, succeeded: 1, failed: 0,
    tasks: [{ appId: "app", status: "done", progress: 100, verifiedAppId: "local-app" }] };
  const finished = { ...settling, running: false, finishedAt: "finish" };
  assert.equal(settlingInstallBatch(settling), true);
  assert.equal(settlingInstallBatch({ ...settling, completed: 0 }), false);
  assert.equal(settlingInstallBatch(finished), false);
  assert.equal(sameInstallBatch(settling, structuredClone(settling)), true);
  assert.equal(sameInstallBatch(settling, finished), false);
  assert.equal(sameInstallBatch(finished, { ...finished, refreshError: "blocked" }), false);
  assert.equal(sameInstallBatch(settling, { ...settling, tasks: [{ ...settling.tasks[0], message: "updated" }] }), false);
  assert.equal(sameInstallBatch(settling, { ...settling, tasks: [{ ...settling.tasks[0], verifiedAppId: "other" }] }), false);
});

test("Store and manual pages are explicit handoffs and never batch actions", () => {
  const item = { ...missing, installChannel: "microsoft_store" };
  assert.equal(canInstall(item), true);
  assert.equal(canBatchInstall(item), false);
  assert.equal(missingPriority(item), 1);
  assert.match(channelLabel(item, false), /Microsoft Store/);
  assert.match(installAction({kind:"microsoft_store"},false), /价格/);
  const store = {status:"opened_store"};
  assert.equal(working(store), false);
  const batch = {total:1,succeeded:0,failed:0,tasks:[store]};
  assert.equal(taskOutcome(batch), "manual");
  assert.equal(batchSummary(batch), "需手动安装 1");
  assert.equal(taskOutcome({...batch, tasks:[{status:"cancelled"}]}), "cancelled");
  assert.equal(taskOutcome({...batch, tasks:[{status:"failed"}]}), "failed");
  assert.equal(taskOutcome({...batch, tasks:[{status:"unverified"}]}), "review");
  assert.equal(taskOutcome({...batch,succeeded:1,tasks:[{status:"done"}],refreshError:"scan failed"}), "review");
  assert.equal(taskOutcome({...batch,succeeded:1,tasks:[{status:"done"}]}), "verified");
});

test("list captions show the installation type, hide link details and preserve useful search terms", () => {
  const sample = {displayName:"A",installKind:"portable",publisher:"Vendor",source:{kind:"official_web",homepageUrl:"https://www.example.org/download?campaign=hidden"}};
  assert.equal(inventoryCaption(sample),"便携版 · 产品网站 · example.org");
  assert.equal(inventoryCaption({...sample,installKind:"pkg_manager",source:{wingetId:"brew:obsidian"}}),"包管理器 · Homebrew 候选包 · obsidian");
  assert.ok(matchesLocal(sample," EXAMPLE.org "));
  assert.ok(matchesMissing({...missing,remoteApp:sample},"EXAMPLE.ORG"));
  assert.match(inventoryCaption({...sample,source:{kind:"app_store",msixFamily:"example"}}),/Mac App Store/);
  assert.match(inventoryCaption({...sample,source:{kind:"metadata_web",homepageUrl:sample.source.homepageUrl}}),/待核验/);
  assert.match(inventoryCaption({...sample,source:{kind:"unknown",resolvedBy:"review_required"}}),/待确认/);
  const cloud = {...sample,source:{kind:"cloud_share",downloadPageUrl:"https://example.org/secret",shareCode:"test-code"}};
  assert.doesNotMatch(inventoryCaption(cloud),/secret|test-code/);
  assert.equal(matchesLocal(cloud,"secret"),false);
  assert.ok(!matchesLocal(cloud,"test-code"));
});
