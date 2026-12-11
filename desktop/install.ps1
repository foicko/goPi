param([switch]$Release)

$ErrorActionPreference = 'Stop'
Set-Location (Split-Path -Parent $PSScriptRoot)

$target = Join-Path $PSScriptRoot 'target'
$cargoArgs = @(
    '+stable-x86_64-pc-windows-msvc', 'build', '--locked',
    '--manifest-path', 'desktop/Cargo.toml', '--target-dir', $target
)
$profile = 'debug'
if ($Release) {
    $cargoArgs += '--release'
    $profile = 'release'
}
cargo @cargoArgs
if ($LASTEXITCODE -ne 0) { throw 'Could not build goPi Desktop.' }

$bin = go env GOBIN
if ($LASTEXITCODE -ne 0) { throw 'Could not read GOBIN.' }
if (!$bin) {
    $goPath = go env GOPATH
    if ($LASTEXITCODE -ne 0) { throw 'Could not read GOPATH.' }
    $bin = Join-Path ($goPath -split ';')[0] 'bin'
}
New-Item -ItemType Directory -Path $bin -Force | Out-Null
$desktop = Join-Path $bin 'gopi-desktop.exe'
Copy-Item -LiteralPath (Join-Path $target "$profile/gopi-desktop.exe") -Destination $desktop

go install ./cmd/gopi
if ($LASTEXITCODE -ne 0) { throw 'Could not install the gopi command.' }

$shortcutPath = Join-Path ([Environment]::GetFolderPath('DesktopDirectory')) 'goPi.lnk'
$shortcut = (New-Object -ComObject WScript.Shell).CreateShortcut($shortcutPath)
$shortcut.TargetPath = $desktop
$shortcut.WorkingDirectory = $bin
$shortcut.IconLocation = "$desktop,0"
$shortcut.Save()
Write-Output "Installed $desktop"
Write-Output "Created $shortcutPath"
