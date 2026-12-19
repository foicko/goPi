[Tasks]
Name: "desktopicon"; Description: "创建桌面快捷方式"
Name: "contextmenu"; Description: "在文件夹右键菜单添加“使用 goPi 打开”"; Flags: unchecked
Name: "addpath"; Description: "将安装目录添加到当前用户 PATH，支持 gopi ."; Flags: unchecked

#ifdef Smoke
#define RootKey "Software\goPi-QA-" + Smoke
#define ShellKey RootKey + "\Classes"
#define EnvKey RootKey + "\Environment"
#else
#define RootKey "Software\goPi.Desktop"
#define ShellKey "Software\Classes"
#define EnvKey "Environment"
#endif

[Registry]
Root: HKCU; Subkey: "{#ShellKey}\Directory\shell\goPi.Desktop"; ValueType: string; ValueData: "使用 goPi 打开"; Flags: uninsdeletekey; Tasks: contextmenu
Root: HKCU; Subkey: "{#ShellKey}\Directory\shell\goPi.Desktop"; ValueType: string; ValueName: "Icon"; ValueData: """{app}\gopi-desktop.exe"""; Tasks: contextmenu
Root: HKCU; Subkey: "{#ShellKey}\Directory\shell\goPi.Desktop\command"; ValueType: string; ValueData: """{app}\gopi-desktop.exe"" ""%1"""; Tasks: contextmenu
Root: HKCU; Subkey: "{#ShellKey}\Directory\Background\shell\goPi.Desktop"; ValueType: string; ValueData: "使用 goPi 打开"; Flags: uninsdeletekey; Tasks: contextmenu
Root: HKCU; Subkey: "{#ShellKey}\Directory\Background\shell\goPi.Desktop"; ValueType: string; ValueName: "Icon"; ValueData: """{app}\gopi-desktop.exe"""; Tasks: contextmenu
Root: HKCU; Subkey: "{#ShellKey}\Directory\Background\shell\goPi.Desktop\command"; ValueType: string; ValueData: """{app}\gopi-desktop.exe"" ""%V"""; Tasks: contextmenu

[Code]
const
  StateKey = '{#RootKey}';
  EnvKey = '{#EnvKey}';

function LegacyDir: String;
begin
  Result := GetEnv('GOBIN');
  if Result = '' then begin
    Result := GetEnv('GOPATH');
    if Pos(';', Result) > 0 then Result := Copy(Result, 1, Pos(';', Result)-1);
    if Result = '' then Result := GetEnv('USERPROFILE') + '\go';
    Result := AddBackslash(Result) + 'bin';
  end;
end;

procedure BrandPage(Image: TBitmapImage);
var
  Panel: TPanel;
  Mark, Subtitle: TNewStaticText;
begin
  Image.Visible := False;
  Panel := TPanel.Create(WizardForm);
  Panel.Parent := Image.Parent;
  Panel.SetBounds(Image.Left, Image.Top, Image.Width, Image.Height);
  Panel.BevelOuter := bvNone;
  Panel.Color := clWhite;
  Mark := TNewStaticText.Create(Panel);
  Mark.Parent := Panel;
  Mark.Font.Name := 'Georgia';
  Mark.Font.Size := 32;
  Mark.Font.Color := $B64720;
  Mark.Caption := 'goPi';
  Mark.Left := ScaleX(22);
  Mark.Top := ScaleY(40);
  Subtitle := TNewStaticText.Create(Panel);
  Subtitle.Parent := Panel;
  Subtitle.Font.Color := $746054;
  Subtitle.Font.Size := 9;
  Subtitle.Caption := 'DESKTOP   /   {#Version}';
  Subtitle.Left := Mark.Left;
  Subtitle.Top := Mark.Top + Mark.Height + ScaleY(12);
end;

procedure InitializeWizard;
begin
  BrandPage(WizardForm.WizardBitmapImage);
  BrandPage(WizardForm.WizardBitmapImage2);
  if FileExists(AddBackslash(LegacyDir) + 'gopi-desktop.exe') then
    WizardForm.WelcomeLabel2.Caption := WizardForm.WelcomeLabel2.Caption + #13#10#13#10 +
      '检测到 Go bin 开发版。安装版与它共用个人数据，并保留原程序。';
end;

function NextButtonClick(CurPageID: Integer): Boolean;
begin
  Result := True;
  if CurPageID = wpSelectDir then begin
    if (CompareText(RemoveBackslashUnlessRoot(WizardDirValue), LegacyDir) = 0) or
      (Pos(';', WizardDirValue) > 0) then begin
      MsgBox('请选择独立的安装目录，路径中不能包含分号。', mbError, MB_OK);
      Result := False;
    end;
  end;
end;

procedure UpdatePath(Enable: Boolean);
var
  Owned, Value, Part, Updated, Target: String;
  Parts: TArrayOfString;
  I: Integer;
  First, Present: Boolean;
begin
  Owned := '';
  RegQueryStringValue(HKCU, StateKey, 'OwnedPath', Owned);
  if not Enable and (Owned = '') then exit;
  Value := '';
  if RegValueExists(HKCU, EnvKey, 'Path') and
     not RegQueryStringValue(HKCU, EnvKey, 'Path', Value) then exit;
  Target := ExpandConstant('{app}');
  Updated := '';
  Parts := StringSplit(Value, [';'], stAll);
  First := True;
  Present := False;
  for I := 0 to GetArrayLength(Parts)-1 do begin
    Part := Parts[I];
    if (Owned <> '') and (CompareText(Part, Owned) = 0) then
      Owned := ''
    else begin
      if CompareText(RemoveBackslashUnlessRoot(Part), Target) = 0 then Present := True;
      if not First then Updated := Updated + ';';
      First := False;
      Updated := Updated + Part;
    end;
  end;
  if Enable and not Present then begin
    if Updated = '' then Updated := Target else Updated := Target + ';' + Updated;
  end;
  if (Value <> Updated) and not RegWriteExpandStringValue(HKCU, EnvKey, 'Path', Updated) then exit;
  if Enable and not Present then RegWriteStringValue(HKCU, StateKey, 'OwnedPath', Target)
  else RegDeleteValue(HKCU, StateKey, 'OwnedPath');
end;

procedure CurStepChanged(CurStep: TSetupStep);
begin
  if CurStep = ssPostInstall then begin
    UpdatePath(WizardIsTaskSelected('addpath'));
    if not WizardIsTaskSelected('contextmenu') then begin
      RegDeleteKeyIncludingSubkeys(HKCU, '{#ShellKey}\Directory\shell\goPi.Desktop');
      RegDeleteKeyIncludingSubkeys(HKCU, '{#ShellKey}\Directory\Background\shell\goPi.Desktop');
    end;
  end;
end;

procedure CurUninstallStepChanged(CurUninstallStep: TUninstallStep);
begin
  if CurUninstallStep = usUninstall then UpdatePath(False);
end;
