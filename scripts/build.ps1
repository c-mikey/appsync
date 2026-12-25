# 一键生成 Wails v3 TypeScript 绑定、构建前端并编译单文件 Windows 桌面程序 bin\appsync.exe
param([ValidatePattern('^v?\d+\.\d+\.\d+$')][string]$Version)
$ErrorActionPreference = 'Stop'

$ProjectRoot = Split-Path -Parent $PSScriptRoot
$ToolchainDir = Join-Path $ProjectRoot ".toolchain"
$GoDir = Join-Path $ToolchainDir "go"
$GoPath = Join-Path $ToolchainDir "gopath"
$GoCache = Join-Path $ToolchainDir "gocache"

if (Test-Path (Join-Path $GoDir "bin\go.exe")) {
    $env:GOROOT = $GoDir
    $env:GOPATH = $GoPath
    $env:GOCACHE = $GoCache
    $env:GOPROXY = "https://goproxy.cn,direct"
    $env:PATH = "$GoDir\bin;$GoPath\bin;$env:PATH"
}

if (-not $Version) {
    $Version = git -C $ProjectRoot describe --tags --abbrev=0 --match "v[0-9]*"
    if ($LASTEXITCODE -ne 0 -or $Version -notmatch '^v\d+\.\d+\.\d+$') {
        throw "请用 -Version 指定构建版本"
    }
}
$Version = "v" + $Version.TrimStart("v")
Write-Host "[1/3] 生成 Wails v3 TypeScript 绑定..." -ForegroundColor Cyan
Set-Location (Join-Path $ProjectRoot "src")
& wails3 generate bindings -ts -d frontend/bindings
if ($LASTEXITCODE -ne 0) { throw '生成绑定失败' }

Write-Host "[2/3] 编译 React + Tailwind 前端..." -ForegroundColor Cyan
Set-Location (Join-Path $ProjectRoot "src\frontend")
if (-not (Test-Path "node_modules")) {
    & npm.cmd ci
    if ($LASTEXITCODE -ne 0) { throw "安装前端依赖失败" }
}
& npm.cmd test
if ($LASTEXITCODE -ne 0) { throw "前端测试失败" }
& npm.cmd run build
if ($LASTEXITCODE -ne 0) { throw "前端编译失败" }

Write-Host "[3/3] 编译 Windows 单文件桌面应用 bin\appsync.exe..." -ForegroundColor Cyan
Set-Location (Join-Path $ProjectRoot "src")
New-Item -ItemType Directory -Force -Path (Join-Path $ProjectRoot "bin") | Out-Null
& go build -ldflags "-s -w -H windowsgui -X github.com/appsync-project/appsync/internal/selfupdate.CurrentVersion=$Version" -o (Join-Path $ProjectRoot "bin\appsync.exe") .

if ($LASTEXITCODE -ne 0) { throw "客户端编译失败" }
$exe = Get-Item (Join-Path $ProjectRoot "bin\appsync.exe")
Write-Host "[完成] 输出文件: $($exe.FullName) ($([math]::Round($exe.Length/1MB, 2)) MB)" -ForegroundColor Green
