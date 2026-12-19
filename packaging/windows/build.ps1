#Requires -Version 7.2
param([string]$Compiler, [switch]$SkipTests)
$ErrorActionPreference = 'Stop'
$root = (Resolve-Path "$PSScriptRoot\..\..").Path
Push-Location $root
try {
    if (!$Compiler) {
        $Compiler = @("$env:LOCALAPPDATA\Programs\Inno Setup 6\ISCC.exe",
            "$env:ProgramFiles\Inno Setup 6\ISCC.exe",
            ([Environment]::GetFolderPath('ProgramFilesX86') + '\Inno Setup 6\ISCC.exe')) |
            Where-Object { Test-Path -LiteralPath $_ } | Select-Object -First 1
    }
    if (!$Compiler) { throw 'Install Inno Setup 6 or pass -Compiler.' }
    $version = (Select-String -Path desktop/Cargo.toml -Pattern '^version = "(\d+\.\d+\.\d+)"$').Matches[0].Groups[1].Value
    $target = Join-Path $root 'desktop\target'
    $stage = Join-Path $target 'package-stage'
    $out = Join-Path $root 'dist'
    New-Item -ItemType Directory -Force -Path $stage,$out | Out-Null
    $flags = @('--release','--locked','--manifest-path','desktop/Cargo.toml','--target-dir',$target)
    if (!$SkipTests) {
        go test ./...
        if ($LASTEXITCODE) { throw 'Go tests failed' }
        cargo +stable-x86_64-pc-windows-msvc test @flags -- --include-ignored
        if ($LASTEXITCODE) { throw 'Desktop tests failed' }
    }
    cargo +stable-x86_64-pc-windows-msvc build @flags
    if ($LASTEXITCODE) { throw 'Desktop build failed' }
    $desktop = Join-Path $stage 'gopi-desktop.exe'
    $cli = Join-Path $stage 'gopi.exe'
    Copy-Item -LiteralPath "$target\release\gopi-desktop.exe" -Destination $desktop
    go build -trimpath -ldflags '-s -w' -o $cli ./cmd/gopi
    if ($LASTEXITCODE) { throw 'Backend build failed' }
    $zip = Join-Path $out "goPi-Portable-$version-x64.zip"
    $setup = Join-Path $out "goPi-Setup-$version-x64.exe"
    Compress-Archive -LiteralPath $desktop,$cli -DestinationPath $zip -Force
    & $Compiler /Qp "/DVersion=$version" "/DStage=$stage" "/O$out" "$PSScriptRoot\setup.iss"
    if ($LASTEXITCODE) { throw 'Installer build failed' }
    Get-FileHash -LiteralPath $setup,$zip | ForEach-Object {
        '{0}  {1}' -f $_.Hash.ToLowerInvariant(),(Split-Path -Leaf $_.Path)
    } | Set-Content -Encoding ascii "$out\SHA256SUMS.txt"
    Get-Content "$out\SHA256SUMS.txt"
} finally { Pop-Location }
