@echo off
rem Screeno-Server. Hoert auf allen Schnittstellen, Port 8090. Datenbank und Bilder unter server\data.
cd /d "%~dp0..\server"
if not defined SCREEN_ADDR set "SCREEN_ADDR=:8090"
echo Screeno-Server  http://%SCREEN_ADDR%/
go run ./cmd/screeno
if errorlevel 1 pause
