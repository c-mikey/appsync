import test from "node:test";
import assert from "node:assert/strict";
import { previewRelease, installAction, canInstall, matchesMissing, installationOrigin, downloadSource, channelLabel, working, batchSummary } from "../src/workflow.ts";

test("confirm makes the install method and preview consent explicit", () => {
  assert.equal(previewRelease({tag:"v0.3.11-platform-preview.1"}),true);
  assert.equal(previewRelease({tag:"v0.4.7"}),false);
  assert.equal(previewRelease({tag:"v0.4.7",prerelease:true}),true);
  assert.match(installAction({kind:"portable",chooseRoot:true},false),/解压.*无安装向导/);
  assert.match(installAction({kind:"portable",chooseRoot:false},false),/替换原便携目录/);
  assert.match(installAction({kind:"installer"},false),/运行安装程序/);
  assert.match(installAction({kind:"website"},false),/打开下载页/);
  assert.match(installAction({kind:"installer",reason:"不匹配"},false),/无法继续/);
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
