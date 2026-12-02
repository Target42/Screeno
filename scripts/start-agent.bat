@echo off
rem Screeno-Agent. Meldet das Geraet beim Server und schreibt pi\data\playback.json.
cd /d "%~dp0..\pi"
if exist "%USERPROFILE%\.cargo\bin\cargo.exe" set "PATH=%USERPROFILE%\.cargo\bin;%PATH%"
if not defined SCREENO_SERVER set "SCREENO_SERVER=http://127.0.0.1:8090"
if not defined SCREENO_DATA set "SCREENO_DATA=data"
echo Screeno-Agent  %SCREENO_SERVER%  daten %SCREENO_DATA%
cargo run -p screeno-agent
if errorlevel 1 pause
