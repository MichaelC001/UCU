; The Windows installer: opening it puts UCU in the user's own programs folder, adds it to
; the Start menu and to Settings > Apps, and opens it. No pages and no administrator rights.
; make windows-installer compiles it with VERSION, SOURCE (the folder to install), OUT and
; HOST (the browsers' native messaging host) defined. See docs/windows.md.
Unicode true
ManifestDPIAware true
SetCompressor /SOLID lzma
SetCompressorDictSize 64 ; MB: the two programs are nearly the same, so the second one costs nothing
Name "UCU"
OutFile "${OUT}"
InstallDir "$LOCALAPPDATA\Programs\UCU"
RequestExecutionLevel user
BrandingText " "
Icon "icon.ico"
UninstallIcon "icon.ico"
ShowInstDetails nevershow
ShowUninstDetails nevershow
AutoCloseWindow true
VIProductVersion "${VERSION}.0"
VIAddVersionKey "ProductName" "UCU"
VIAddVersionKey "FileDescription" "UCU"
VIAddVersionKey "ProductVersion" "${VERSION}"
VIAddVersionKey "FileVersion" "${VERSION}"
VIAddVersionKey "CompanyName" "UCU contributors"
VIAddVersionKey "LegalCopyright" "UCU contributors"

!include "LogicLib.nsh"

Page instfiles
UninstPage uninstConfirm
UninstPage instfiles

LoadLanguageFile "${NSISDIR}\Contrib/Language files/English.nlf"
LoadLanguageFile "${NSISDIR}\Contrib/Language files/SimpChinese.nlf"

LangString CodexRestoreFailed ${LANG_ENGLISH} "Could not restore Codex settings. UCU will be uninstalled but your data will be kept. Reinstall UCU to retry.$\r$\n$\r$\n$1"
LangString CodexRestoreFailed ${LANG_SIMPCHINESE} "无法恢复 Codex 设置。卸载后会保留数据，重新安装 UCU 后可重试。$\r$\n$\r$\n$1"
LangString FileInUse ${LANG_ENGLISH} "UCU is still in use and cannot be replaced. Close any agents using UCU and run the installer again."
LangString FileInUse ${LANG_SIMPCHINESE} "UCU 仍在使用中，无法替换。请关闭正在使用 UCU 的智能体后重新运行安装程序。"
LangString InstallFailed ${LANG_ENGLISH} "Could not write the new UCU files. Your previous version was kept."
LangString InstallFailed ${LANG_SIMPCHINESE} "无法写入新版 UCU 文件，已保留原来的版本。"
LangString ReplaceFailed ${LANG_ENGLISH} "Could not replace UCU files cleanly. Reinstall UCU if it does not start."
LangString ReplaceFailed ${LANG_SIMPCHINESE} "替换 UCU 文件时出错。如果 UCU 无法启动，请重新运行安装程序。"
LangString UninstallIncomplete ${LANG_ENGLISH} "Some UCU files could not be removed because they are still in use. Close any agents using UCU and delete the remaining folder(s):$\r$\n$\r$\n$3"
LangString UninstallIncomplete ${LANG_SIMPCHINESE} "部分 UCU 文件仍在使用中，未能删除。请关闭正在使用 UCU 的智能体后手动删除以下文件夹：$\r$\n$\r$\n$3"

!define ENTRY "Software\Microsoft\Windows\CurrentVersion\Uninstall\UCU"

; Pick an unused installer-prefixed backup filename inside DIR into OUTVAR.
!macro PickBackupPath DIR OUTVAR
  StrCpy $1 1
  ${Do}
    StrCpy ${OUTVAR} "${DIR}\ucu-replaced-$1.ucu-old"
    ${IfNot} ${FileExists} "${OUTVAR}"
      ${ExitDo}
    ${EndIf}
    IntOp $1 $1 + 1
  ${LoopUntil} $1 > 200
!macroend

; A program in use cannot be replaced or deleted, but it can be renamed on the same volume:
; agents keep their MCP server running, and Chrome the host of the extension. During install
; the renamed file stays in $INSTDIR (guaranteed same drive) under the ucu-replaced- prefix
; and is deleted once nothing runs it: here, or when the daemon next starts (cmd/ucu/replaced.go).
; If a later rename fails, the previously moved file is renamed back before aborting.
!macro MoveAwayInstall FILE BACKUP_VAR ROLLBACK_ORIG ROLLBACK_BACKUP
  StrCpy ${BACKUP_VAR} ""
  ${If} ${FileExists} "${FILE}"
    !insertmacro PickBackupPath "$INSTDIR" ${BACKUP_VAR}
    ClearErrors
    Rename "${FILE}" "${BACKUP_VAR}"
    ${If} ${Errors}
      StrCpy ${BACKUP_VAR} ""
      ${If} "${ROLLBACK_ORIG}" != ""
        ${If} "${ROLLBACK_BACKUP}" != ""
          Rename "${ROLLBACK_BACKUP}" "${ROLLBACK_ORIG}"
        ${EndIf}
      ${EndIf}
      SetOutPath "$INSTDIR"
      RMDir /r "$INSTDIR\.new"
      Delete "$INSTDIR\.updating"
      ${IfNot} ${Silent}
        MessageBox MB_OK|MB_ICONEXCLAMATION "$(FileInUse)"
      ${EndIf}
      Abort
    ${EndIf}
  ${EndIf}
!macroend

!macro MoveAwayUninstall FILE
  ${If} ${FileExists} "${FILE}"
    !insertmacro PickBackupPath "$TEMP" $0
    ClearErrors
    Rename "${FILE}" "$0"
    ${If} ${Errors}
      !insertmacro PickBackupPath "$INSTDIR" $0
      ClearErrors
      Rename "${FILE}" "$0"
    ${EndIf}
  ${EndIf}
!macroend

!macro StopDaemon EXE
  StrCpy $0 "0"
  ${If} ${FileExists} "${EXE}"
    nsExec::Exec '"${EXE}" stop'
    Pop $0
  ${EndIf}
!macroend

Function .onInit
  ; Keep two installer instances from clobbering each other's staging and backup folders.
  System::Call 'kernel32::CreateMutex(p 0, i 0, t "Local\UCU-Installer") p .r0 ?e'
  Pop $1
  ${If} $1 == 183 ; ERROR_ALREADY_EXISTS
    Abort
  ${EndIf}
FunctionEnd

Section
  ; Stage the complete new release into a sibling subfolder on the same volume first. If
  ; extraction fails (e.g. disk full), nothing in the working installation has been touched.
  CreateDirectory "$INSTDIR"
  RMDir /r "$INSTDIR\.new"
  SetOutPath "$INSTDIR\.new"
  ClearErrors
  File /r "${SOURCE}/*"
  ${If} ${Errors}
    SetOutPath "$INSTDIR"
    RMDir /r "$INSTDIR\.new"
    ${IfNot} ${Silent}
      MessageBox MB_OK|MB_ICONEXCLAMATION "$(InstallFailed)"
    ${EndIf}
    Abort
  ${EndIf}

  ; Mark installation in progress so reconnecting MCP clients wait instead of respawning the
  ; old daemon while binaries and resources are swapped on the same volume.
  ClearErrors
  FileOpen $0 "$INSTDIR\.updating" w
  ${If} ${Errors}
    SetOutPath "$INSTDIR"
    RMDir /r "$INSTDIR\.new"
    ${IfNot} ${Silent}
      MessageBox MB_OK|MB_ICONEXCLAMATION "$(InstallFailed)"
    ${EndIf}
    Abort
  ${EndIf}
  FileClose $0

  ; Use the newly staged ucu.exe to stop any running daemon: older 0.4.1 binaries did not
  ; check ucu.lock or fail on timeout.
  !insertmacro StopDaemon "$INSTDIR\.new\bin\ucu.exe"
  ${If} $0 != "0"
    SetOutPath "$INSTDIR"
    RMDir /r "$INSTDIR\.new"
    Delete "$INSTDIR\.updating"
    ${IfNot} ${Silent}
      MessageBox MB_OK|MB_ICONEXCLAMATION "$(FileInUse)"
    ${EndIf}
    Abort
  ${EndIf}
  !insertmacro MoveAwayInstall "$INSTDIR\bin\ucu.exe" $R0 "" ""
  !insertmacro MoveAwayInstall "$INSTDIR\UCU.exe" $R1 "$INSTDIR\bin\ucu.exe" "$R0"

  ; Swap directories and executables on the same volume. Every Rename checks IfErrors
  ; immediately and jumps to swap_rollback so an earlier failure can never be cleared by a
  ; later check and fall through to cleanup.
  RMDir /r "$INSTDIR\.old-ext"
  RMDir /r "$INSTDIR\.old-l10n"
  StrCpy $R2 ""
  StrCpy $R3 ""
  ${If} ${FileExists} "$INSTDIR\chrome-extension\*.*"
    ClearErrors
    Rename "$INSTDIR\chrome-extension" "$INSTDIR\.old-ext"
    IfErrors swap_rollback
    StrCpy $R2 "$INSTDIR\.old-ext"
  ${EndIf}
  ${If} ${FileExists} "$INSTDIR\l10n\*.*"
    ClearErrors
    Rename "$INSTDIR\l10n" "$INSTDIR\.old-l10n"
    IfErrors swap_rollback
    StrCpy $R3 "$INSTDIR\.old-l10n"
  ${EndIf}

  CreateDirectory "$INSTDIR\bin"
  ClearErrors
  Rename "$INSTDIR\.new\UCU.exe" "$INSTDIR\UCU.exe"
  IfErrors swap_rollback
  Rename "$INSTDIR\.new\bin\ucu.exe" "$INSTDIR\bin\ucu.exe"
  IfErrors swap_rollback
  Rename "$INSTDIR\.new\chrome-extension" "$INSTDIR\chrome-extension"
  IfErrors swap_rollback
  Rename "$INSTDIR\.new\l10n" "$INSTDIR\l10n"
  IfErrors swap_rollback
  Goto swap_ok

swap_rollback:
  StrCpy $R4 1
  ${If} $R0 != ""
    Delete "$INSTDIR\bin\ucu.exe"
    ClearErrors
    Rename "$R0" "$INSTDIR\bin\ucu.exe"
    ${If} ${Errors}
      StrCpy $R4 0
    ${EndIf}
  ${EndIf}
  ${If} $R1 != ""
    Delete "$INSTDIR\UCU.exe"
    ClearErrors
    Rename "$R1" "$INSTDIR\UCU.exe"
    ${If} ${Errors}
      StrCpy $R4 0
    ${EndIf}
  ${EndIf}
  ${If} $R2 != ""
    RMDir /r "$INSTDIR\chrome-extension"
    ClearErrors
    Rename "$R2" "$INSTDIR\chrome-extension"
    ${If} ${Errors}
      StrCpy $R4 0
    ${EndIf}
  ${EndIf}
  ${If} $R3 != ""
    RMDir /r "$INSTDIR\l10n"
    ClearErrors
    Rename "$R3" "$INSTDIR\l10n"
    ${If} ${Errors}
      StrCpy $R4 0
    ${EndIf}
  ${EndIf}
  SetOutPath "$INSTDIR"
  RMDir /r "$INSTDIR\.new"
  Delete "$INSTDIR\.updating"
  ${IfNot} ${Silent}
    ${If} $R4 == 1
      MessageBox MB_OK|MB_ICONEXCLAMATION "$(InstallFailed)"
    ${Else}
      MessageBox MB_OK|MB_ICONEXCLAMATION "$(ReplaceFailed)"
    ${EndIf}
  ${EndIf}
  Abort

swap_ok:
  ; All new files are in place; remove staging and old backup copies.
  SetOutPath "$INSTDIR"
  RMDir /r "$INSTDIR\.new"
  RMDir /r "$INSTDIR\.old-ext"
  RMDir /r "$INSTDIR\.old-l10n"
  Delete "$INSTDIR\ucu-replaced-*.ucu-old"
  Delete "$TEMP\ucu-replaced-*.ucu-old"
  Delete "$TEMP\ns*.tmp.ucu-old"
  WriteUninstaller "$INSTDIR\Uninstall.exe"
  CreateShortcut "$SMPROGRAMS\UCU.lnk" "$INSTDIR\UCU.exe"
  WriteRegStr HKCU "${ENTRY}" "DisplayName" "UCU"
  WriteRegStr HKCU "${ENTRY}" "DisplayVersion" "${VERSION}"
  WriteRegStr HKCU "${ENTRY}" "DisplayIcon" "$INSTDIR\UCU.exe"
  WriteRegStr HKCU "${ENTRY}" "Publisher" "UCU contributors"
  WriteRegStr HKCU "${ENTRY}" "InstallLocation" "$INSTDIR"
  WriteRegStr HKCU "${ENTRY}" "UninstallString" '"$INSTDIR\Uninstall.exe"'
  WriteRegStr HKCU "${ENTRY}" "QuietUninstallString" '"$INSTDIR\Uninstall.exe" /S'
  WriteRegDWORD HKCU "${ENTRY}" "NoModify" 1
  WriteRegDWORD HKCU "${ENTRY}" "NoRepair" 1
  SectionGetSize 0 $0
  WriteRegDWORD HKCU "${ENTRY}" "EstimatedSize" $0
  Delete "$INSTDIR\.updating"
SectionEnd

Function .onInstSuccess
  ${IfNot} ${Silent}
    Exec '"$INSTDIR\UCU.exe"'
  ${EndIf}
FunctionEnd

Section "Uninstall"
  !insertmacro StopDaemon "$INSTDIR\bin\ucu.exe"
  StrCpy $2 0
  StrCpy $1 ""
  ${If} ${FileExists} "$INSTDIR\bin\ucu.exe"
    nsExec::ExecToStack '"$INSTDIR\bin\ucu.exe" restore-codex-for-uninstall'
    Pop $0
    Pop $1
    ${If} $0 == "0"
      StrCpy $2 1
    ${EndIf}
  ${ElseIfNot} ${FileExists} "$PROFILE\.ucu\codex-integration.json"
    StrCpy $2 1
  ${EndIf}
  ${If} $2 == 0
    IfSilent +2
      MessageBox MB_OK|MB_ICONEXCLAMATION "$(CodexRestoreFailed)"
  ${EndIf}
  !insertmacro MoveAwayUninstall "$INSTDIR\bin\ucu.exe"
  !insertmacro MoveAwayUninstall "$INSTDIR\UCU.exe"
  Delete "$INSTDIR\ucu-replaced-*.ucu-old"
  Delete "$TEMP\ucu-replaced-*.ucu-old"
  Delete "$TEMP\ns*.tmp.ucu-old"
  DeleteRegKey HKCU "Software\Google\Chrome\NativeMessagingHosts\${HOST}"
  DeleteRegKey HKCU "Software\Microsoft\Edge\NativeMessagingHosts\${HOST}"
  Delete "$SMPROGRAMS\UCU.lnk"
  DeleteRegKey HKCU "${ENTRY}"
  ; Chrome's extension host is in the folder until it notices, within about 4 s, that its
  ; program is gone (RunHost in internal/browser/host.go). Retry until both folders are gone.
  StrCpy $1 0
  ${Do}
    ${If} $2 == 1
      RMDir /r "$PROFILE\.ucu"
    ${EndIf}
    RMDir /r "$INSTDIR"
    ${IfNot} ${FileExists} "$INSTDIR"
      ${If} $2 != 1
        ${ExitDo}
      ${EndIf}
      ${IfNot} ${FileExists} "$PROFILE\.ucu"
        ${ExitDo}
      ${EndIf}
    ${EndIf}
    Sleep 200
    IntOp $1 $1 + 1
  ${LoopUntil} $1 >= 40
  Delete "$TEMP\ucu-replaced-*.ucu-old" ; what was still running above
  Delete "$TEMP\ns*.tmp.ucu-old"
  StrCpy $3 ""
  ${If} ${FileExists} "$INSTDIR"
    StrCpy $3 "$INSTDIR"
  ${EndIf}
  ${If} $2 == 1
    ${If} ${FileExists} "$PROFILE\.ucu"
      ${If} $3 != ""
        StrCpy $3 "$3$\r$\n$PROFILE\.ucu"
      ${Else}
        StrCpy $3 "$PROFILE\.ucu"
      ${EndIf}
    ${EndIf}
  ${EndIf}
  ${If} $3 != ""
    SetErrorLevel 1
    IfSilent +2
      MessageBox MB_OK|MB_ICONEXCLAMATION "$(UninstallIncomplete)"
  ${EndIf}
SectionEnd
