# Stand-ins for what Windows has and a test machine doesn't: pctools_test.go runs the scripts
# the PC tools page makes with these. Each says how it was called. The registry is a table,
# kept between runs in the file $env:S71_STATE.
param([string]$Script, [string]$Answer)

$global:state = @{ Reg = @{ 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Explorer\Advanced' = @{ HideFileExt = 1; Hidden = 7 } }; Zone = 'Pacific Standard Time'; Git = @{} }
if (Test-Path -LiteralPath $env:S71_STATE) { $global:state = Get-Content -LiteralPath $env:S71_STATE -Raw | ConvertFrom-Json -AsHashtable }
function global:Say([string]$Name, $Values) { [Console]::Out.WriteLine("CALL $Name " + (($Values | ForEach-Object { "[$_]" }) -join ' ')) }

function global:Read-Host { $Answer }
function global:winget {
  $id = $args[[array]::IndexOf($args, '--id') + 1]
  if ($args[0] -eq 'list') { $global:LASTEXITCODE = if ($id -eq 'VideoLAN.VLC') { 0 } else { -1978335212 }; 'a table'; return }
  Say 'winget' $args
  $global:LASTEXITCODE = switch ($id) { 'Broken.App' { -1978332775 } 'Spotify.Spotify' { -1978335146 } default { 0 } }
}
function global:powershell.exe { Say 'powershell' $args; $global:LASTEXITCODE = 0 }
function global:reg.exe { Say 'reg' $args; $global:LASTEXITCODE = 0 }
function global:powercfg.exe {
  $global:LASTEXITCODE = 0
  switch ($args[0]) {
    '/getactivescheme' { 'Power Scheme GUID: 381b4222-f694-41f0-9685-ff5bb260df2e  (Balanced)' }
    '/query' { "    Minimum Possible Setting: 0x00000000`n    Current AC Power Setting Index: 0x00000a8c`n    Current DC Power Setting Index: 0x0000012c" }
    default { Say 'powercfg' $args }
  }
}
function global:git {
  $global:LASTEXITCODE = 0
  if ($args -contains '--get') { $v = $global:state.Git[$args[-1]]; if ($v) { $v } else { $global:LASTEXITCODE = 1 }; return }
  Say 'git' $args
  if ($args -contains '--unset') { $global:state.Git.Remove($args[-1]) } else { $global:state.Git[$args[2]] = $args[3] }
}
function global:Get-TimeZone { [pscustomobject]@{ Id = $global:state.Zone } }
function global:Set-TimeZone([string]$Id) { [Console]::Out.WriteLine("CALL Set-TimeZone $Id"); $global:state.Zone = $Id }
function global:Get-AppxPackage([string]$Name, [switch]$AllUsers) { if (-not $AllUsers) { [pscustomobject]@{ Name = $Name } } }
function global:Remove-AppxPackage { param([Parameter(ValueFromPipeline)]$Package) process { [Console]::Out.WriteLine("CALL Remove-AppxPackage $($Package.Name)") } }
function global:Import-Module { }
function global:Stop-Process { [Console]::Out.WriteLine('CALL Stop-Process') }

function global:Test-Path([string]$LiteralPath) {
  if ($LiteralPath -like 'HK*') { return $global:state.Reg.ContainsKey($LiteralPath) }
  Microsoft.PowerShell.Management\Test-Path -LiteralPath $LiteralPath
}
function global:New-Item([string]$Path, [string]$ItemType, [switch]$Force) {
  if ($Path -like 'HK*') { $global:state.Reg[$Path] = @{}; return }
  Microsoft.PowerShell.Management\New-Item -Path $Path -ItemType $ItemType -Force
}
function global:Get-Item([string]$LiteralPath) {
  $o = [pscustomobject]@{ Values = $global:state.Reg[$LiteralPath] }
  $o | Add-Member -MemberType ScriptMethod -Name GetValue -Value { param($n) $this.Values[$n] } -PassThru
}
function global:New-ItemProperty([string]$LiteralPath, [string]$Name, $Value, [string]$PropertyType, [switch]$Force) {
  if (-not $global:state.Reg.ContainsKey($LiteralPath)) { throw "no key $LiteralPath" }
  $global:state.Reg[$LiteralPath][$Name] = $Value
  [Console]::Out.WriteLine("REG $LiteralPath $Name = $Value")
}
function global:Remove-ItemProperty([string]$LiteralPath, [string]$Name) {
  $global:state.Reg[$LiteralPath].Remove($Name)
  [Console]::Out.WriteLine("REG removed $LiteralPath $Name")
}

# as the one-time link's command does it: irm … | iex
Get-Content -LiteralPath $Script -Raw | Invoke-Expression
$global:state | ConvertTo-Json -Depth 6 | Set-Content -LiteralPath $env:S71_STATE
exit 0
