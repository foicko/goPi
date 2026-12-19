#Requires -Version 7.2
param([switch]$PortableOnly,[string]$Compiler = "$env:LOCALAPPDATA\Programs\Inno Setup 6\ISCC.exe")
$ErrorActionPreference='Stop'
$root = (Resolve-Path "$PSScriptRoot\..\..").Path
$id = [guid]::NewGuid().ToString('N')
$qa = Join-Path $root "desktop\target\qa-$id"
$dest = Join-Path $qa '测试 安装'
$stage = Join-Path $root 'desktop\target\package-stage'
$version = (Select-String -Path "$root\desktop\Cargo.toml" -Pattern '^version = "(\d+\.\d+\.\d+)"$').Matches[0].Groups[1].Value
$zip = "$root\dist\goPi-Portable-$version-x64.zip"
$setup = "$qa\goPi-Setup-$version-x64.exe"
function Invoke-SetupTest($file,$options) {
    $proc=Start-Process -FilePath $file -ArgumentList "/VERYSILENT /SP- /NORESTART /SUPPRESSMSGBOXES $options" -WindowStyle Hidden -Wait -PassThru
    if ($proc.ExitCode) { throw "Installer returned $($proc.ExitCode)" }
}
function Test-Payload($path,$source = $stage) {
    foreach ($name in 'gopi.exe','gopi-desktop.exe') {
        if ((Get-FileHash "$source\$name").Hash -ne (Get-FileHash "$path\$name").Hash) { throw "$name mismatch" }
    }
    $reported = & "$path\gopi.exe" -version
    if ($reported -notlike "gopi $version *") { throw "Version mismatch: $reported" }
    if ($LASTEXITCODE) { throw 'CLI failed' }
}
New-Item -ItemType Directory -Path $qa | Out-Null
Expand-Archive -LiteralPath $zip -DestinationPath "$qa\zip"
if ((Get-ChildItem "$qa\zip" -Force).Count -ne 2) { throw 'Unexpected ZIP contents' }
Test-Payload "$qa\zip" "$root\desktop\target\portable-stage"
foreach ($line in Get-Content "$root\dist\SHA256SUMS.txt") {
    $hash,$name = $line -split '  ',2
    if ((Get-FileHash "$root\dist\$name").Hash -ne $hash) { throw "Invalid $name" }
}
& "$PSScriptRoot\test-portable.ps1" -Folder "$qa\zip"
if ($PortableOnly) { return }
# Isolate uninstall records and shell integration from any existing user installation.
& $Compiler /Q "/DSmoke=$id" "/DVersion=$version" "/DStage=$stage" "/O$qa" "$PSScriptRoot\setup.iss"
if ($LASTEXITCODE) { throw 'QA installer failed to build' }
$uninstaller="$dest\unins000.exe"
$key="HKCU:\Software\goPi-QA-$id"
New-Item "$key\Environment" -Force | Out-Null
Set-ItemProperty "$key\Environment" -Name Path -Value 'C:\first;C:\second'
try {
    Invoke-SetupTest $setup "/TASKS=addpath,contextmenu /DIR=""$dest"" /LOG=""$qa\install.log"""
    Test-Payload $dest
    Set-Content "$dest\keep.txt" 'user file'
    Invoke-SetupTest $setup "/TASKS=addpath,contextmenu /DIR=""$dest"" /LOG=""$qa\upgrade.log"""
    Test-Payload $dest
    if ((Get-ItemPropertyValue "$key\Environment" Path) -ne "$dest;C:\first;C:\second") { throw ("PATH mismatch: " + (Get-ItemPropertyValue "$key\Environment" Path)) }
    foreach ($dir in 'Directory','Directory\Background') {
        $cmd = (Get-Item "$key\Classes\$dir\shell\goPi.Desktop\command").GetValue('')
        if (!$cmd.StartsWith("""$dest\gopi-desktop.exe"" ")) { throw 'Invalid menu' }
    }
} finally {
    if (Test-Path $uninstaller) { Invoke-SetupTest $uninstaller "/LOG=""$qa\uninstall.log""" }
}
if ((Test-Path "$dest\gopi.exe") -or (Test-Path "$dest\gopi-desktop.exe") -or (Get-Content "$dest\keep.txt") -ne 'user file') {
    throw 'Uninstall verification failed'
}
if ((Get-ItemPropertyValue "$key\Environment" Path) -ne 'C:\first;C:\second' -or (Test-Path "$key\Classes\Directory\shell\goPi.Desktop")) { throw 'Shell cleanup failed' }
if ($id -match '^[a-f0-9]{32}$') { Remove-Item -LiteralPath $key -Recurse -Force }
"PASS portable, install, reinstall, uninstall, retained user file. Logs: $qa"
