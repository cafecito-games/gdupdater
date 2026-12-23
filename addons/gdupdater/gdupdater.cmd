@echo off
rem Copyright (c) 2026 Cafecito Games LLC
rem SPDX-License-Identifier: MIT
setlocal DisableDelayedExpansion
set "tool=%~dp0bin\windows-x86_64\gdupdater.exe"
if not exist "%tool%" (
  echo Reinstall the matching GDUpdater addon and Windows x86-64 host slice. 1>&2
  exit /b 1
)
"%tool%" %*
exit /b %errorlevel%
