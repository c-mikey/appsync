import test from "node:test";
import assert from "node:assert/strict";
import { previewRelease, installAction, canInstall, matchesFilter, channelLabel, working, batchSummary } from "../src/workflow.ts";

test("confirm makes the install method and preview consent explicit", () => {
  assert.equal(previewRelease({tag:"v0.3.11-platform-preview.1"}),true);
  assert.equal(previewRelease({tag:"v0.4.7"}),false);
  assert.match(installAction({kind:"portable",chooseRoot:true},false),/解压.*无安装向导/);
  assert.match(installAction({kind:"portable",chooseRoot:false},false),/替换原便携目录/);
  assert.match(installAction({kind:"installer"},false),/运行安装程序/);
  assert.match(installAction({kind:"website"},false),/打开下载页/);
  assert.match(installAction({kind:"installer",reason:"不匹配"},false),/无法继续/);
});
const app = {displayName: "Sip", source: {githubRepo: "joeseesun/sip", wingetId:"Test.Sip"}};
const missing = {displayName: "Sip", status:"missing_on_local", remoteApp:app, installChannel:"github_release"};
const older = {...missing, status:"outdated_local", localApp:app};
test("selection stays within the requested category and search", () => {
  const items = [missing, older, {...missing, installBlockedReason:"demo"}, {...missing, remoteApp:{...app, source:{}}}];
  assert.deepEqual(items.filter(i => matchesFilter(i,"missing_on_local","JOESEESUN")).filter(canInstall), [missing]);
  assert.equal(matchesFilter(older, "actionable"," sip "),true);
  for (const status of ["version_unknown","ambiguous"]) {
    assert.equal(matchesFilter({...older, status}, "review", ""),true);
    assert.equal(matchesFilter({...older, status}, "actionable", ""),false);
  }
});
test("blocked, unavailable, unconfirmed and locked rows are never actionable", () => {
  assert.equal(canInstall(older),true);
  for (const change of [{installBlockedReason:"locked"},{localApp:{customLocked:true}},
    {remoteApp:{locationUnavailable:true}}, {installChannel:""}, {status:"local_newer"}, {status:"synced"}])
    assert.equal(canInstall({...older, ...change}), false);
});
test("the chosen channel takes precedence over incidental source fields", () => {
  assert.match(channelLabel({...older,installChannel:"winget"}, false),/WinGet/);
  assert.match(channelLabel({...older,installChannel:"lan_peer"}, false),/局域网/);
  assert.match(channelLabel(older, true), /GitHub/);
});
test("manual steps and cancellations are terminal but cannot be counted as verified", () => {
  const tasks = ["done","opened_browser","unverified","cancelled","failed"].map(status=>({status}));
  assert.equal(tasks.some(working), false);
  assert.equal(working({status:"installing"}),true);
  assert.equal(batchSummary({tasks}), "已验证 1 · 需手动安装 1 · 待复核 1 · 失败 1 · 已取消 1");
});
