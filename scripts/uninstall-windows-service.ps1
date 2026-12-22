# Entfernt den Windows-Dienst des Screeno-Servers.
# Daten unter ProgramData bleiben.
#
#   powershell -ExecutionPolicy Bypass -File scripts\uninstall-windows-service.ps1

$ErrorActionPreference = "Stop"
$ServiceName = "Screeno"
$InstallDir = Join-Path ${env:ProgramFiles} "Screeno"

function Test-Admin {
    $id = [Security.Principal.WindowsIdentity]::GetCurrent()
    $p = [Security.Principal.WindowsPrincipal]::new($id)
    return $p.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
}

if (-not (Test-Admin)) {
    $p = Start-Process -FilePath "powershell.exe" -Verb RunAs -ArgumentList "-NoProfile -ExecutionPolicy Bypass -File `"$PSCommandPath`"" -Wait -PassThru
    exit $p.ExitCode
}

$existing = Get-Service -Name $ServiceName -ErrorAction SilentlyContinue
if ($existing) {
    if ($existing.Status -ne "Stopped") {
        Stop-Service -Name $ServiceName -Force
    }
    & sc.exe delete $ServiceName | Out-Null
}

if (Test-Path $InstallDir) {
    Remove-Item -Recurse -Force $InstallDir
}

Write-Host "Der Dienst ist entfernt. Die Daten liegen weiter unter $(Join-Path ${env:ProgramData} 'Screeno')."
