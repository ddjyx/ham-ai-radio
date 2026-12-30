@echo off
setlocal DisableDelayedExpansion
cd /d "%~dp0" || exit /b 1
if not exist ".\hamai.exe" (
  echo Please put Start-HAM-AI.cmd and hamai.exe in the same folder.
  pause
  exit /b 1
)
".\hamai.exe" cmd
exit /b %errorlevel%
