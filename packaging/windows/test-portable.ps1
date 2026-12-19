#Requires -Version 7.2
param([Parameter(Mandatory)][string]$Folder)
$ErrorActionPreference = 'Stop'
$qa = Split-Path -Parent $Folder
$workspace = Join-Path $qa '共享工作区'
$appData = Join-Path $qa 'mock-appdata'
New-Item -ItemType Directory -Path $workspace,"$appData\gopi" | Out-Null
Set-Content -LiteralPath "$appData\gopi\settings.json" -Value 'installed sentinel'
Set-Content -LiteralPath "$workspace\go.mod" -Value 'module demo'

function Invoke-PortableRpc([string]$exe, [string[]]$options, [string[]]$commands) {
    $start = [Diagnostics.ProcessStartInfo]::new($exe)
    $start.WorkingDirectory = $workspace
    $start.Environment['APPDATA'] = $appData
    $start.UseShellExecute = $false
    $start.CreateNoWindow = $true
    $start.RedirectStandardInput = $true
    $start.RedirectStandardOutput = $true
    $start.StandardOutputEncoding = [Text.UTF8Encoding]::new($false)
    foreach ($arg in (@('-rpc','-require-portable','-no-context-files') + $options)) {
        $start.ArgumentList.Add($arg)
    }
    $p = [Diagnostics.Process]::Start($start)
    try {
        foreach ($cmd in $commands) {
            $p.StandardInput.WriteLine($cmd)
            $wanted = ($cmd | ConvertFrom-Json).id
            do {
                $line = $p.StandardOutput.ReadLineAsync().WaitAsync([timespan]::FromSeconds(20)).GetAwaiter().GetResult()
                if (!$line) { throw 'RPC terminated early' }
                $event = $line | ConvertFrom-Json -Depth 100
                if ($event.type -eq 'response' -and $event.id -eq $wanted) {
                    if (!$event.success) { throw "RPC $wanted failed" }
                    $event.data
                    if ($wanted -ne 'run') { break }
                }
            } until ($wanted -eq 'run' -and $event.type -eq 'agent_settled')
        }
        $p.StandardInput.Close()
        if (!$p.WaitForExit(10000) -or $p.ExitCode) { throw 'RPC shutdown failed' }
    } finally {
        if (!$p.HasExited) { $p.Kill($true) }
        $p.Dispose()
    }
}

$exe = Join-Path $Folder 'gopi.exe'
$get = '{"id":"settings","type":"get_settings"}'
$settings = @(Invoke-PortableRpc $exe @() @($get,'{"id":"save","type":"set_approval_mode","mode":"auto_edit"}'))
if ($settings[0].path -ne "$Folder\data\settings.json" -or !(Test-Path "$Folder\data\settings.json")) { throw 'Settings not local' }
$demo = @('-demo','-session-dir','sessions\qa','-yes')
$null = Invoke-PortableRpc $exe $demo @('{"id":"run","type":"prompt","message":"demo"}')
$history = @(Get-ChildItem "$Folder\data\sessions\qa\*.jsonl")
if ($history.Count -ne 1) { throw 'Missing portable history' }
$moved = Join-Path $qa '便携 副本'
Copy-Item -LiteralPath $Folder -Destination $moved -Recurse
$restored = Invoke-PortableRpc "$moved\gopi.exe" ($demo + '-c') @('{"id":"state","type":"get_state"}')
if ($restored.sessionFile -ne "$moved\data\sessions\qa\$($history[0].Name)") { throw 'Failed to restore moved history' }
$settings = Invoke-PortableRpc "$moved\gopi.exe" @() @($get)
if ($settings.path -ne "$moved\data\settings.json" -or $settings.approvalMode -ne 'auto_edit') { throw 'Failed to restore settings' }
if ((Get-ChildItem "$appData\gopi" -Force).Count -ne 1 -or (Get-Content "$appData\gopi\settings.json") -ne 'installed sentinel') { throw 'Changed installed data' }
"PASS portable RPC settings, history, relocation and isolation in $qa"
