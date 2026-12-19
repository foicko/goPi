#Requires -Version 7.2
param(
    [string]$Compiler,
    [switch]$SkipTests,
    [ValidatePattern('^$|^[A-Za-z0-9_-]+/[A-Za-z0-9_.-]+$')]
    [string]$Repository = '',
    [ValidatePattern('^$|^[A-Fa-f0-9]{40}$')]
    [string]$SignThumbprint = ''
)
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
    if ($env:GITHUB_REF_TYPE -eq 'tag' -and $env:GITHUB_REF_NAME -ne "v$version") {
        throw "Git tag must be v$version"
    }
    $signArgs = @()
    if ($SignThumbprint) {
        $tool = Get-ChildItem 'C:\Program Files (x86)\Windows Kits\10\bin\*\x64\signtool.exe' |
            Sort-Object FullName -Descending | Select-Object -First 1 -ExpandProperty FullName
        if (!$tool -or !(Test-Path "Cert:\CurrentUser\My\$SignThumbprint")) { throw 'Signing tool or certificate unavailable' }
        $signArgs = @('/DSigned',('/Srelease=$q' + $tool + '$q sign /sha1 ' + $SignThumbprint + ' /fd SHA256 /tr http://timestamp.digicert.com /td SHA256 $f'))
    }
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
    $ldflags = "-s -w -X main.releaseVersion=$version -X main.releaseRepo=$Repository -X main.releaseSigner=$SignThumbprint"
    go build -trimpath -ldflags $ldflags -o $cli ./cmd/gopi
    if ($LASTEXITCODE) { throw 'Backend build failed' }
    if ($SignThumbprint) {
        foreach ($file in $desktop,$cli) {
            & $tool sign /sha1 $SignThumbprint /fd SHA256 /tr http://timestamp.digicert.com /td SHA256 $file
            if ($LASTEXITCODE) { throw "Signing $file failed" }
        }
    }
    $zip = Join-Path $out "goPi-Portable-$version-x64.zip"
    $setup = Join-Path $out "goPi-Setup-$version-x64.exe"
    Compress-Archive -LiteralPath $desktop,$cli -DestinationPath $zip -Force
    & $Compiler /Q @signArgs "/DVersion=$version" "/DStage=$stage" "/O$out" "$PSScriptRoot\setup.iss"
    if ($LASTEXITCODE) { throw 'Installer build failed' }
    if ($SignThumbprint) {
        foreach ($file in $desktop,$cli,$setup) {
            $sig = Get-AuthenticodeSignature -LiteralPath $file
            if ($sig.Status -ne 'Valid' -or $sig.SignerCertificate.Thumbprint -ne $SignThumbprint) {
                throw "Signature verification failed for $file"
            }
        }
    }
    Get-FileHash -LiteralPath $setup,$zip | ForEach-Object {
        '{0}  {1}' -f $_.Hash.ToLowerInvariant(),(Split-Path -Leaf $_.Path)
    } | Set-Content -Encoding ascii "$out\SHA256SUMS.txt"
    Get-Content "$out\SHA256SUMS.txt"
} finally { Pop-Location }
