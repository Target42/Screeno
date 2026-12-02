@echo off
rem Screeno-Player als Fenster auf diesem Rechner. Liest dieselbe pi\data wie der Agent.
cd /d "%~dp0..\pi"
if exist "%USERPROFILE%\.cargo\bin\cargo.exe" set "PATH=%USERPROFILE%\.cargo\bin;%PATH%"
if not defined SCREENO_DATA set "SCREENO_DATA=data"
if not defined SCREENO_PRESENT set "SCREENO_PRESENT=window"
echo Screeno-Player  ausgabe %SCREENO_PRESENT%  daten %SCREENO_DATA%
cargo run -p screeno-player
if errorlevel 1 pause
