import test from "node:test";
import assert from "node:assert/strict";
import { previewRelease, installAction, canInstall, matchesMissing, installationOrigin, downloadSource, channelLabel, working, batchSummary, needsConsent, missingPriority, peerIconKey, sourceHint, selectedInstallItems, installReviewRequiresRefresh, verifiedInstalledApp } from "../src/workflow.ts";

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
const older = {...missing, status:"outdated_local", localApp:app};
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
test("manual steps and cancellations are terminal but cannot be counted as verified", () => {
  const tasks = ["done","opened_browser","unverified","cancelled","failed"].map(status=>({status}));
  assert.equal(tasks.some(working), false);
  assert.equal(working({status:"installing"}),true);
  assert.equal(batchSummary({tasks}), "已验证 1 · 需手动安装 1 · 待复核 1 · 失败 1 · 已取消 1");
});
