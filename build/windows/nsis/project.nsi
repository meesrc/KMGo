Unicode true

####
## The installer of KMGo. Built by "wails3 package" (task windows:create:nsis:installer), or by hand:
## > makensis -DARG_WAILS_AMD64_BINARY=..\..\..\bin\KMGo.exe project.nsi
##
## Names and version come from "wails_tools.nsh", which Wails generates from build/config.yml
## ("wails3 task common:update:build-assets"); this file is not touched by that.
####

# KMGo runs with administrator rights and may install a system service: the installation is always
# for the whole machine.
!define REQUEST_EXECUTION_LEVEL "admin"

!include "wails_tools.nsh"
!include "LogicLib.nsh"

# The system service that the auto start setting installs (internal/prelogin).
!define SERVICE_NAME "KMGoPreLogin"

# The version information for this two must consist of 4 parts
VIProductVersion "${INFO_PRODUCTVERSION}.0"
VIFileVersion    "${INFO_PRODUCTVERSION}.0"

VIAddVersionKey "CompanyName"     "${INFO_COMPANYNAME}"
VIAddVersionKey "FileDescription" "${INFO_PRODUCTNAME} Installer"
VIAddVersionKey "ProductVersion"  "${INFO_PRODUCTVERSION}"
VIAddVersionKey "FileVersion"     "${INFO_PRODUCTVERSION}"
VIAddVersionKey "LegalCopyright"  "${INFO_COPYRIGHT}"
VIAddVersionKey "ProductName"     "${INFO_PRODUCTNAME}"

# Enable HiDPI support. https://nsis.sourceforge.io/Reference/ManifestDPIAware
ManifestDPIAware true

!include "MUI.nsh"

!define MUI_ICON "..\icon.ico"
!define MUI_UNICON "..\icon.ico"
!define MUI_FINISHPAGE_NOAUTOCLOSE
!define MUI_ABORTWARNING

!insertmacro MUI_PAGE_WELCOME
!insertmacro MUI_PAGE_DIRECTORY
!insertmacro MUI_PAGE_INSTFILES
!insertmacro MUI_PAGE_FINISH

!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES

# The first language is the fallback; the one of the system is used when it is listed.
!insertmacro MUI_LANGUAGE "English"
!insertmacro MUI_LANGUAGE "SimpChinese"

Name "${INFO_PRODUCTNAME}"
OutFile "..\..\..\bin\${INFO_PROJECTNAME}-${ARCH}-installer.exe"
# The settings live in the "data" folder beside the program; below Program Files only administrators
# can change them and the program itself, which is what a program with these rights should have.
InstallDir "$PROGRAMFILES64\${INFO_PRODUCTNAME}"
ShowInstDetails show

# Stops everything that runs from the program file: the service with its workers on the login screen
# and in the user's session, and the program itself. The file can't be replaced or removed before.
!macro kmgo.stop
    nsExec::Exec 'sc.exe stop ${SERVICE_NAME}'
    Pop $0
    nsExec::Exec 'taskkill.exe /F /IM "${PRODUCT_EXECUTABLE}"'
    Pop $0
    Sleep 1500
!macroend

Function .onInit
   !insertmacro wails.checkArchitecture
FunctionEnd

Section
    !insertmacro wails.setShellContext

    !insertmacro wails.webview2runtime

    !insertmacro kmgo.stop

    SetOutPath $INSTDIR

    !insertmacro wails.files

    CreateShortcut "$SMPROGRAMS\${INFO_PRODUCTNAME}.lnk" "$INSTDIR\${PRODUCT_EXECUTABLE}"
    CreateShortCut "$DESKTOP\${INFO_PRODUCTNAME}.lnk" "$INSTDIR\${PRODUCT_EXECUTABLE}"

    !insertmacro wails.writeUninstaller

    # An update over a version with auto start on: the service is still registered. It is pointed at
    # this installation and started again, which also brings the program back for the logged-on user.
    nsExec::Exec 'sc.exe query ${SERVICE_NAME}'
    Pop $0
    ${If} $0 == 0
        nsExec::Exec 'sc.exe config ${SERVICE_NAME} binPath= "\"$INSTDIR\${PRODUCT_EXECUTABLE}\" --service"'
        Pop $0
        nsExec::Exec 'sc.exe start ${SERVICE_NAME}'
        Pop $0
    ${EndIf}
SectionEnd

Section "uninstall"
    !insertmacro wails.setShellContext

    !insertmacro kmgo.stop
    nsExec::Exec 'sc.exe delete ${SERVICE_NAME}'
    Pop $0

    RMDir /r "$TEMP\KMGo" # received files and the browser engine's working folder

    RMDir /r $INSTDIR # includes the settings in "data"

    Delete "$SMPROGRAMS\${INFO_PRODUCTNAME}.lnk"
    Delete "$DESKTOP\${INFO_PRODUCTNAME}.lnk"

    !insertmacro wails.deleteUninstaller
SectionEnd
