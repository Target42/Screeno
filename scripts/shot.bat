@echo off
rem Macht aus einer Webseite ein Quer- und ein Hochkantbild.
rem Aufruf: scripts\shot.bat https://example.com
cd /d "%~dp0..\server"
if "%~1"=="" (
  echo Aufruf: scripts\shot.bat URL
  exit /b 2
)
go run ./cmd/shot -out "%CD%\data\shots" %*
if errorlevel 1 pause
