# 一键生成 Wails v3 TypeScript 绑定、构建前端并编译单文件 Windows 桌面程序 bin\appsync.exe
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

Write-Host "[1/3] 生成 Wails v3 TypeScript 绑定..." -ForegroundColor Cyan
Set-Location (Join-Path $ProjectRoot "src")
& wails3 generate bindings -ts -d frontend/bindings

Write-Host "[2/3] 编译 React + Tailwind 前端..." -ForegroundColor Cyan
Set-Location (Join-Path $ProjectRoot "src\frontend")
& npm.cmd run build

Write-Host "[3/3] 编译 Windows 单文件桌面应用 bin\appsync.exe..." -ForegroundColor Cyan
Set-Location (Join-Path $ProjectRoot "src")
New-Item -ItemType Directory -Force -Path (Join-Path $ProjectRoot "bin") | Out-Null
& go build -ldflags "-s -w -H windowsgui" -o (Join-Path $ProjectRoot "bin\appsync.exe") .

$exe = Get-Item (Join-Path $ProjectRoot "bin\appsync.exe")
Write-Host "[完成] 输出文件: $($exe.FullName) ($([math]::Round($exe.Length/1MB, 2)) MB)" -ForegroundColor Green
