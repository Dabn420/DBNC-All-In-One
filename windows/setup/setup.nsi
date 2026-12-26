; The installer for DBNC All In One: only for this Windows user, with no admin rights.
; makensis -DVERSION=1.0.5 -DSTAGE=folder-with-the-files setup.nsi
Unicode true
ManifestDPIAware true
!include MUI2.nsh
!include x64.nsh
!define NAME "DBNC All In One"
!define UNKEY "Software\Microsoft\Windows\CurrentVersion\Uninstall\DBNC All In One"
Name "${NAME}"
OutFile "${STAGE}\..\DBNC-All-In-One-${VERSION}-Windows-Setup.exe"
InstallDir "$LOCALAPPDATA\Programs\${NAME}"
InstallDirRegKey HKCU "Software\Dabns Domain\${NAME}" "Folder"
RequestExecutionLevel user
SetCompressor /SOLID lzma
BrandingText "Dabns Domain"
VIProductVersion "${VERSION}.0"
VIAddVersionKey ProductName "${NAME}"
VIAddVersionKey CompanyName "Dabns Domain"
VIAddVersionKey FileDescription "${NAME} setup"
VIAddVersionKey FileVersion "${VERSION}"
VIAddVersionKey ProductVersion "${VERSION}"
VIAddVersionKey LegalCopyright "MIT License"
!define MUI_ICON "..\icon.ico"
!define MUI_UNICON "..\icon.ico"
!define MUI_HEADERIMAGE
!define MUI_HEADERIMAGE_BITMAP "nsis-header.bmp"
!define MUI_WELCOMEFINISHPAGE_BITMAP "nsis-wizard.bmp"
!define MUI_ABORTWARNING
!define MUI_WELCOMEPAGE_TITLE "DBNC All In One ${VERSION}"
!define MUI_WELCOMEPAGE_TEXT "Your own Dabn Coin node, a wallet, and an optional miner in one program.$\r$\n$\r$\nIt's installed only for you, so Windows doesn't ask for admin rights. No mining program is included: it's downloaded from its makers if you turn mining on.$\r$\n$\r$\nIf DBNC All In One is open now, it's closed first."
!define MUI_FINISHPAGE_RUN "$INSTDIR\${NAME}.exe"
!define MUI_FINISHPAGE_RUN_TEXT "Open DBNC All In One"
!insertmacro MUI_PAGE_WELCOME
!insertmacro MUI_PAGE_DIRECTORY
!insertmacro MUI_PAGE_INSTFILES
!insertmacro MUI_PAGE_FINISH
!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES
!insertmacro MUI_LANGUAGE "English"

Function .onInit
  ${IfNot} ${RunningX64}
    MessageBox MB_OK|MB_ICONSTOP "DBNC All In One needs 64-bit Windows 10 or 11."
    Abort
  ${EndIf}
FunctionEnd

; The program closes itself the clean way: it stops the miner, then the node, and waits for both.
!macro CLOSE
  IfFileExists "$INSTDIR\${NAME}.exe" 0 +3
    DetailPrint "Closing DBNC All In One, when it's open…"
    ExecWait '"$INSTDIR\${NAME}.exe" --quit'
!macroend

Section
  !insertmacro CLOSE
  SetOutPath "$INSTDIR\node"
  File "${STAGE}\node\dabncoind.exe"
  SetOutPath "$INSTDIR"
  File "${STAGE}\${NAME}.exe"
  File "${STAGE}\licenses.txt"
  WriteUninstaller "$INSTDIR\Uninstall.exe"
  CreateShortCut "$SMPROGRAMS\${NAME}.lnk" "$INSTDIR\${NAME}.exe"
  CreateShortCut "$DESKTOP\${NAME}.lnk" "$INSTDIR\${NAME}.exe"
  WriteRegStr HKCU "Software\Dabns Domain\${NAME}" "Folder" "$INSTDIR"
  WriteRegStr HKCU "${UNKEY}" "DisplayName" "${NAME}"
  WriteRegStr HKCU "${UNKEY}" "DisplayVersion" "${VERSION}"
  WriteRegStr HKCU "${UNKEY}" "Publisher" "Dabns Domain"
  WriteRegStr HKCU "${UNKEY}" "URLInfoAbout" "https://dabn420.github.io/Dabn-Coin-DBNC-/"
  WriteRegStr HKCU "${UNKEY}" "DisplayIcon" "$INSTDIR\${NAME}.exe"
  WriteRegStr HKCU "${UNKEY}" "UninstallString" '"$INSTDIR\Uninstall.exe"'
  WriteRegDWORD HKCU "${UNKEY}" "NoModify" 1
  WriteRegDWORD HKCU "${UNKEY}" "NoRepair" 1
SectionEnd

; The wallet, the settings and the block chain stay: only the owner should throw those away.
Section "Uninstall"
  !insertmacro CLOSE
  ExecWait '"$INSTDIR\${NAME}.exe" --uninstall'
  Delete "$INSTDIR\node\dabncoind.exe"
  RMDir "$INSTDIR\node"
  Delete "$INSTDIR\${NAME}.exe"
  Delete "$INSTDIR\licenses.txt"
  Delete "$INSTDIR\Uninstall.exe"
  RMDir "$INSTDIR"
  RMDir /r "$LOCALAPPDATA\${NAME}\miner"
  RMDir /r "$LOCALAPPDATA\${NAME}\window"
  RMDir /r "$LOCALAPPDATA\${NAME}\edge"
  Delete "$SMPROGRAMS\${NAME}.lnk"
  Delete "$DESKTOP\${NAME}.lnk"
  DeleteRegKey HKCU "${UNKEY}"
  DeleteRegKey HKCU "Software\Dabns Domain\${NAME}"
  IfSilent +2
  MessageBox MB_OK "DBNC All In One is gone. Your wallet and settings are still on this PC, so you can install it again later.$\r$\n$\r$\nWallet and block chain: $LOCALAPPDATA\DabnCoin (unless you chose another folder)$\r$\nSettings: $LOCALAPPDATA\${NAME}"
SectionEnd
