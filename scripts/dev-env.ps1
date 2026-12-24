# 激活项目根目录内的便携 Go + Wails v3 开发环境（不污染系统全局目录）
# 用法: . .\scripts\dev-env.ps1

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
    Write-Host "[AppSync] 已激活项目本地 Go/Wails 工具链: $(& go version)" -ForegroundColor Green
} else {
    Write-Host "[AppSync] 未检测到 .toolchain\go，将尝试使用系统全局 Go 环境。" -ForegroundColor Yellow
}
