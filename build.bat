@echo off
setlocal
REM UniMap v2: native Web + CLI by default; pass -All to cross-compile.
where pwsh >nul 2>nul
if errorlevel 1 (
    powershell -NoProfile -ExecutionPolicy Bypass -File "%~dp0scripts\build.ps1" %*
) else (
    pwsh -NoProfile -File "%~dp0scripts\build.ps1" %*
)
exit /b %errorlevel%
