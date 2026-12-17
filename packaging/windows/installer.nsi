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

!define ENTRY "Software\Microsoft\Windows\CurrentVersion\Uninstall\UCU"

; A program in use cannot be replaced or deleted, but it can be renamed: agents keep their
; MCP server running, and Chrome the host of the extension. The renamed file goes to the
; user's temporary folder, on the same disk, and is deleted once nothing runs it: here, or
; when the daemon next starts (cmd/ucu/system_windows.go).
!macro MoveAway FILE
  ${If} ${FileExists} "${FILE}"
    GetTempFileName $0
    Delete $0
    Rename "${FILE}" "$0.ucu-old"
  ${EndIf}
!macroend

!macro StopDaemon
  ${If} ${FileExists} "$INSTDIR\bin\ucu.exe"
    nsExec::Exec '"$INSTDIR\bin\ucu.exe" stop'
    Pop $0
  ${EndIf}
!macroend

Section
  !insertmacro StopDaemon
  !insertmacro MoveAway "$INSTDIR\bin\ucu.exe"
  !insertmacro MoveAway "$INSTDIR\UCU.exe"
  Delete "$TEMP\*.ucu-old"
  RMDir /r "$INSTDIR\chrome-extension"
  RMDir /r "$INSTDIR\l10n"
  SetOutPath "$INSTDIR"
  File /r "${SOURCE}/*"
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
SectionEnd

Function .onInstSuccess
  ${IfNot} ${Silent}
    Exec '"$INSTDIR\UCU.exe"'
  ${EndIf}
FunctionEnd

Section "Uninstall"
  !insertmacro StopDaemon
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
  !insertmacro MoveAway "$INSTDIR\bin\ucu.exe"
  !insertmacro MoveAway "$INSTDIR\UCU.exe"
  Delete "$TEMP\*.ucu-old"
  DeleteRegKey HKCU "Software\Google\Chrome\NativeMessagingHosts\${HOST}"
  DeleteRegKey HKCU "Software\Microsoft\Edge\NativeMessagingHosts\${HOST}"
  Delete "$SMPROGRAMS\UCU.lnk"
  DeleteRegKey HKCU "${ENTRY}"
  ; Chrome's extension host is in the folder until it notices, within about 4 s, that its
  ; program is gone (RunHost in internal/browser/host.go).
  StrCpy $1 0
  ${Do}
    ${If} $2 == 1
      RMDir /r "$PROFILE\.ucu"
    ${EndIf}
    RMDir /r "$INSTDIR"
    ${IfNot} ${FileExists} "$INSTDIR"
      ${ExitDo}
    ${EndIf}
    Sleep 200
    IntOp $1 $1 + 1
  ${LoopUntil} $1 >= 40
  Delete "$TEMP\*.ucu-old" ; what was still running above
SectionEnd
