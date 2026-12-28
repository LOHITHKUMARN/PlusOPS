<#
.SYNOPSIS
  Installs and configures the PulseOps Monitoring Agent on Windows.
#>
param(
  [Parameter(Mandatory=$true)]
  [string]$Token,
  [string]$ApiUrl = "https://pulseops.local:8080",
  [string]$BinaryPath = ".\bin\pulseops-agent-windows-amd64.exe",
  [int]$IntervalSec = 10,
  [switch]$AllowInsecureHttp
)

$ErrorActionPreference = "Stop"

$InstallDir = "C:\Program Files\PulseOpsAgent"
$StateDir   = "C:\ProgramData\PulseOpsAgent"
$ServiceName = "PulseOpsAgent"

New-Item -ItemType Directory -Force -Path $InstallDir | Out-Null
New-Item -ItemType Directory -Force -Path $StateDir | Out-Null

$TargetExe = Join-Path $InstallDir "pulseops-agent.exe"
Copy-Item -Path $BinaryPath -Destination $TargetExe -Force

$ArgsList = "--api-url `"$ApiUrl`" --token `"$Token`" --state-dir `"$StateDir`" --interval $IntervalSec"
if ($AllowInsecureHttp) {
  $ArgsList += " --allow-insecure-http"
}

$BinCmd = "`"$TargetExe`" $ArgsList"
if (Get-Service -Name $ServiceName -ErrorAction SilentlyContinue) {
  Stop-Service -Name $ServiceName -Force -ErrorAction SilentlyContinue
  sc.exe config $ServiceName binPath= $BinCmd start= auto | Out-Null
} else {
  sc.exe create $ServiceName binPath= $BinCmd start= auto DisplayName= "PulseOps Monitoring Agent" | Out-Null
}

Write-Host "PulseOps Agent installed at $TargetExe (State: $StateDir)"
Write-Host "Start service with: Start-Service $ServiceName"
