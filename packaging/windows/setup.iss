[Setup]
#ifdef Smoke
AppId=goPi.QA.{#Smoke}
#else
AppId=goPi.Desktop
#endif
#ifdef Signed
SignTool=release
SignedUninstaller=yes
#endif
AppName=goPi
AppVersion={#Version}
VersionInfoVersion={#Version}.0
AppPublisher=goPi
DefaultDirName={localappdata}\Programs\goPi
DefaultGroupName=goPi
DisableProgramGroupPage=yes
DisableDirPage=no
PrivilegesRequired=lowest
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
OutputBaseFilename=goPi-Setup-{#Version}-x64
SetupIconFile=..\..\desktop\assets\gopi.ico
UninstallDisplayIcon={app}\gopi-desktop.exe
Compression=lzma2/fast
SolidCompression=yes
WizardStyle=modern
CloseApplications=yes
RestartApplications=no
ChangesAssociations=yes
ChangesEnvironment=yes
DisableWelcomePage=no
WizardSizePercent=115
WizardImageBackColor=$F8F8F7

[Files]
Source: "{#Stage}\gopi-desktop.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#Stage}\gopi.exe"; DestDir: "{app}"; Flags: ignoreversion

#ifndef Smoke
[Icons]
Name: "{userprograms}\goPi"; Filename: "{app}\gopi-desktop.exe"; WorkingDir: "{app}"
Name: "{userdesktop}\goPi (安装版)"; Tasks: desktopicon; Filename: "{app}\gopi-desktop.exe"; WorkingDir: "{app}"

[Run]
Filename: "{app}\gopi-desktop.exe"; Description: "启动 goPi"; Flags: nowait postinstall skipifsilent
#endif

#include "zh.iss"
#include "integration.iss"
