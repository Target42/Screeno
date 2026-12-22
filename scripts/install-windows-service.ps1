# Installiert den Screeno-Server als Windows-Dienst.
# Aufruf als Administrator, im Projektverzeichnis oder mit -Binary.
#
#   powershell -ExecutionPolicy Bypass -File scripts\install-windows-service.ps1

param(
    [string]$Binary = ""
)

$ErrorActionPreference = "Stop"
$ServiceName = "Screeno"
$InstallDir = Join-Path ${env:ProgramFiles} "Screeno"
$DataDir = Join-Path ${env:ProgramData} "Screeno"
$Root = Split-Path -Parent $PSScriptRoot

function Test-Admin {
    $id = [Security.Principal.WindowsIdentity]::GetCurrent()
    $p = [Security.Principal.WindowsPrincipal]::new($id)
    return $p.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
}

if (-not (Test-Admin)) {
    $arg = "-NoProfile -ExecutionPolicy Bypass -File `"$PSCommandPath`""
    if ($Binary) { $arg += " -Binary `"$Binary`"" }
    $p = Start-Process -FilePath "powershell.exe" -Verb RunAs -ArgumentList $arg -Wait -PassThru
    exit $p.ExitCode
}

function Resolve-Tool([string]$Name) {
    $cmd = Get-Command $Name -ErrorAction SilentlyContinue
    if (-not $cmd) { return $null }
    $path = $cmd.Source
    $item = Get-Item $path
    if ($item.LinkType -and $item.Target) {
        $target = $item.Target
        if ($target -is [array]) { $target = $target[0] }
        if (Test-Path $target) { return $target }
    }
    return $path
}

if (-not $Binary) {
    $built = Join-Path $Root "dist\screeno.exe"
    Write-Host "Baue screeno.exe"
    New-Item -ItemType Directory -Force -Path (Join-Path $Root "dist") | Out-Null
    Push-Location (Join-Path $Root "server")
    try {
        & go build -trimpath -ldflags "-s -w" -o $built ./cmd/screeno
        if ($LASTEXITCODE -ne 0) { throw "go build ist fehlgeschlagen" }
    } finally {
        Pop-Location
    }
    $Binary = $built
}
if (-not (Test-Path $Binary)) {
    throw "Die Programmdatei fehlt: $Binary"
}

New-Item -ItemType Directory -Force -Path $InstallDir | Out-Null
New-Item -ItemType Directory -Force -Path $DataDir | Out-Null

$existing = Get-Service -Name $ServiceName -ErrorAction SilentlyContinue
if ($existing -and $existing.Status -ne "Stopped") {
    Stop-Service -Name $ServiceName -Force
}

Copy-Item -Force $Binary (Join-Path $InstallDir "screeno.exe")

$ffmpeg = Resolve-Tool "ffmpeg"
$ffprobe = Resolve-Tool "ffprobe"
if ($ffmpeg -and $ffprobe) {
    Copy-Item -Force $ffmpeg (Join-Path $InstallDir "ffmpeg.exe")
    Copy-Item -Force $ffprobe (Join-Path $InstallDir "ffprobe.exe")
} else {
    Write-Warning "ffmpeg fehlt. Ohne ffmpeg lehnt der Server Videos ab."
}

$envFile = Join-Path $DataDir "server.env"
if (-not (Test-Path $envFile)) {
    Copy-Item (Join-Path $Root "deploy\server.windows.env") $envFile
}

$exe = Join-Path $InstallDir "screeno.exe"
if ($existing) {
    cmd.exe /c "sc.exe config $ServiceName binPath= `"\`"$exe\`"`" start= auto" | Out-Null
} else {
    cmd.exe /c "sc.exe create $ServiceName binPath= `"\`"$exe\`"`" start= auto DisplayName= `"Screeno Server`"" | Out-Null
}
if ($LASTEXITCODE -ne 0) { throw "Der Dienst ließ sich nicht anlegen." }

& sc.exe description $ServiceName "Screeno-Server für Displays" | Out-Null
& sc.exe sidtype $ServiceName unrestricted | Out-Null
& sc.exe config $ServiceName obj= "NT SERVICE\Screeno" | Out-Null
if ($LASTEXITCODE -ne 0) { throw "Das Dienstkonto ließ sich nicht setzen." }
& sc.exe failure $ServiceName reset= 86400 actions= restart/2000/restart/2000/restart/2000 | Out-Null

& icacls $InstallDir /grant "NT SERVICE\Screeno:(OI)(CI)RX" | Out-Null
& icacls $DataDir /grant "NT SERVICE\Screeno:(OI)(CI)M" | Out-Null

Start-Service -Name $ServiceName
$addr = ":8090"
$envFile = Join-Path $DataDir "server.env"
if (Test-Path $envFile) {
    $line = Select-String -Path $envFile -Pattern '^\s*SCREEN_ADDR=(.*)$' | Select-Object -Last 1
    if ($line) { $addr = $line.Matches[0].Groups[1].Value.Trim() }
}
if ($addr.StartsWith(":")) { $addr = "127.0.0.1$addr" }
Write-Host "Screeno-Server läuft als Dienst. Oberfläche: http://$addr/"
Write-Host "Daten und Einstellungen: $DataDir"
