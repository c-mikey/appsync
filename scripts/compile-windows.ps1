# Generate versioned Windows resources in a private staging directory. Go
# does not replace .syso inputs through file overlays on every toolchain.
[CmdletBinding()]
param(
    [Parameter(Mandatory)]
    [ValidatePattern('^v[0-9]+\.[0-9]+\.[0-9]+(?:-[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*)?$')]
    [string]$Version,
    [Parameter(Mandatory)][string]$OutputPath
)

$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
$src = Join-Path $root 'src'
$target = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($OutputPath)
$versionText = $Version.Substring(1)
$core = ($versionText -split '-', 2)[0]
$revision = 0
if ($versionText -match '-[a-zA-Z]+\.(\d+)$') { $revision = [uint16]$Matches[1] }
$fileVersion = "$core.$revision"
foreach ($part in $fileVersion.Split('.')) { $null = [uint16]$part }

$parent = Join-Path $root '.toolchain\windows-build'
New-Item -ItemType Directory -Force -Path $parent | Out-Null
$parent = (Resolve-Path -LiteralPath $parent).ProviderPath
$id = [Guid]::NewGuid().ToString('N')
$stage = Join-Path $parent $id
New-Item -ItemType Directory -Path $stage | Out-Null
$previousArch = $env:GOARCH
$previousOS = $env:GOOS
$previousCgo = $env:CGO_ENABLED
Push-Location -LiteralPath $stage
try {
    $env:GOARCH = 'amd64'
    $env:GOOS = 'windows'
    $env:CGO_ENABLED = '0'
    $utf8 = [Text.UTF8Encoding]::new($false)
    $assets = Join-Path $src 'build\windows'
    $metadata = Get-Content -LiteralPath "$assets\info.json" -Raw -Encoding UTF8 | ConvertFrom-Json
    $metadata.fixed.file_version = $fileVersion
    $metadata.fixed.product_version = $fileVersion
    $metadata.info.'0409'.ProductVersion = $versionText
    $metadata.info.'0409'.FileVersion = $fileVersion
    [IO.File]::WriteAllText("$stage\version.json", ($metadata | ConvertTo-Json -Depth 5), $utf8)
    $manifest = [IO.File]::ReadAllText("$assets\wails.exe.manifest")
    $manifest = $manifest -replace '(<assemblyIdentity type="win32" name="com.appsync.desktop" version=")[0-9.]+', ('${1}' + $fileVersion)
    [IO.File]::WriteAllText("$stage\app.manifest", $manifest, $utf8)
    & wails3 generate syso -arch amd64 -icon "$assets\icon.ico" -manifest "$stage\app.manifest" -info "$stage\version.json" -out "$stage\appsync_windows_amd64.syso"
    if ($LASTEXITCODE) { throw 'Windows resource generation failed' }

    New-Item -ItemType Directory -Path 'build','frontend' | Out-Null
    Get-ChildItem -LiteralPath $src -File | Where-Object {
        $_.Extension -eq '.go' -or $_.Name -in @('go.mod','go.sum')
    } | ForEach-Object { Copy-Item -LiteralPath $_.FullName -Destination $stage }
    Copy-Item -LiteralPath "$src\internal" -Destination "$stage\internal" -Recurse
    Copy-Item -LiteralPath "$src\frontend\dist" -Destination "$stage\frontend\dist" -Recurse
    Copy-Item -LiteralPath "$src\build\trayicon.png" -Destination "$stage\build"
    & go build -trimpath -ldflags "-s -w -H windowsgui -X github.com/appsync-project/appsync/internal/selfupdate.CurrentVersion=$Version" -o "$stage\AppSync.exe" .
    if ($LASTEXITCODE) { throw 'Windows build failed' }
    $info = (Get-Item -LiteralPath "$stage\AppSync.exe").VersionInfo
    if ($info.ProductVersion -cne $versionText -or $info.FileVersion -cne $fileVersion -or $info.ProductName -cne 'AppSync') {
        throw 'Windows product metadata does not match the requested version'
    }
    Copy-Item -LiteralPath "$stage\AppSync.exe" -Destination $target
} finally {
    Pop-Location
    $env:GOARCH = $previousArch
    $env:GOOS = $previousOS
    $env:CGO_ENABLED = $previousCgo
    $resolved = (Resolve-Path -LiteralPath $stage).ProviderPath
    if ((Split-Path -Parent $resolved) -eq $parent -and (Split-Path -Leaf $resolved) -ceq $id -and
        !((Get-Item -LiteralPath $resolved).Attributes -band [IO.FileAttributes]::ReparsePoint)) {
        Remove-Item -LiteralPath $resolved -Recurse -Force
    }
}
