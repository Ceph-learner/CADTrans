#ifndef Version
#define Version "1.1.9"
#endif
#ifndef Package
#error Package directory not specified
#endif

[Setup]
AppId={{42611425-4DAF-4080-801A-9540B427E85E}
AppName=CADTrans 图纸翻译
AppVersion={#Version}
AppVerName=CADTrans 图纸翻译 {#Version}
AppPublisher=CADTrans
VersionInfoVersion={#Version}.0
VersionInfoProductVersion={#Version}.0
VersionInfoDescription=CADTrans 图纸翻译安装程序
VersionInfoProductName=CADTrans 图纸翻译
VersionInfoCompany=CADTrans
PrivilegesRequired=lowest
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
MinVersion=10.0
DefaultDirName={localappdata}\Programs\CADTrans
DefaultGroupName=CADTrans 图纸翻译
UsePreviousAppDir=yes
UsePreviousTasks=yes
DisableDirPage=auto
AlwaysShowDirOnReadyPage=yes
DisableProgramGroupPage=yes
DisableWelcomePage=no
AllowNoIcons=yes
UninstallDisplayIcon={app}\CADTrans.exe
UninstallDisplayName=CADTrans 图纸翻译
SetupIconFile=..\app.ico
WizardImageFile=..\web\icon.png
WizardSmallImageFile=..\web\icon.png
WizardImageFileDynamicDark=..\web\icon.png
WizardSmallImageFileDynamicDark=..\web\icon.png
WizardStyle=modern dynamic
Compression=lzma2/max
SolidCompression=yes
OutputBaseFilename=CADTrans-Setup-{#Version}-x64
AppMutex=Local\CADTrans.Installed.Session.v1
SetupMutex=Local\CADTrans.Setup.Session.v1
CloseApplications=no
RestartApplications=no
ChangesAssociations=no
SetupLogging=no

[Languages]
Name: "zhcn"; MessagesFile: "compiler:Languages\ChineseSimplified.isl"

[Messages]
WelcomeLabel1=安装 CADTrans 图纸翻译
WelcomeLabel2=首次安装可以选择位置。升级会沿用上次目录，保留设置、词库、校对记录和已生成的图纸。%n%n请先保存校对，再从设置或托盘菜单选择“退出软件”。正在连接的助手也需要退出。%n%n翻译 DWG 需要本机安装带 Core Console 的 AutoCAD。
SetupAppRunningError=图纸翻译或连接它的助手正在运行。%n%n保存校对后，在设置或任务栏托盘中选择“退出软件”，再退出正在连接的助手。点击“确定”重新检查，或点击“取消”稍后安装。
UninstallAppRunningError=请先保存校对并退出图纸翻译和已连接的助手，再继续卸载。个人数据会保留。
ConfirmUninstall=确定卸载 %1 吗？%n%n设置、词库、历史任务和已生成的图纸会保留。
FinishedLabel=安装已完成。设置、词库和历史保存在个人账户。新成果默认放入程序旁的“翻译输出”，上传副本和工作文件在 CADTrans_data。%n%n请给同事发送安装包，避免连同程序目录里的图纸一起发送。

[Tasks]
Name: "desktopicon"; Description: "在桌面创建图纸翻译快捷方式"; GroupDescription: "快捷方式"

[Files]
Source: "{#Package}\CADTrans.exe"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#Package}\CADTrans.Tables.dll"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#Package}\CADTrans.Desktop.dll"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#Package}\WebView2Loader.dll"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#Package}\WebView2-LICENSE.txt"; DestDir: "{app}"; Flags: ignoreversion
Source: "{#Package}\CADTrans.install"; DestDir: "{app}"; Flags: ignoreversion
Source: "快速上手.html"; DestDir: "{app}"; Flags: ignoreversion

[Icons]
Name: "{group}\CADTrans 图纸翻译"; Filename: "{app}\CADTrans.exe"; WorkingDir: "{app}"; AppUserModelID: "CADTrans.Desktop"
Name: "{group}\快速上手"; Filename: "{app}\快速上手.html"
Name: "{userdesktop}\CADTrans 图纸翻译"; Filename: "{app}\CADTrans.exe"; WorkingDir: "{app}"; AppUserModelID: "CADTrans.Desktop"; Tasks: desktopicon

[Run]
Filename: "{app}\CADTrans.exe"; Description: "打开 CADTrans 图纸翻译"; Flags: postinstall nowait skipifsilent
Filename: "{app}\快速上手.html"; Description: "阅读一页快速上手"; Flags: postinstall shellexec unchecked nowait skipifsilent

[Code]
var
  ImportPage: TWizardPage;
  ImportPath: TNewEdit;
  ImportBrowse: TNewButton;
  ImportIntro, ImportLabel: TNewStaticText;
  ImportBox: TNewCheckBox;
  NativeStatus: TNewStaticText;
  HaveData, Imported: Boolean;
  RequestedDir, StatusFile: String;
  Progress: TOutputProgressWizardPage;

function Helper(const Action, Folder: String; var Lines: TArrayOfString): Boolean;
var
  Code: Integer;
begin
  SetArrayLength(Lines, 0);
  DeleteFile(StatusFile);
  Result := Exec(ExpandConstant('{tmp}\CADTrans.exe'), Action + ' "' + StatusFile + '" "' +
    RemoveBackslashUnlessRoot(Folder) + '"', ExpandConstant('{tmp}'), SW_HIDE,
    ewWaitUntilTerminated, Code);
  if FileExists(StatusFile) then
    LoadStringsFromFile(StatusFile, Lines);
  Result := Result and (Code = 0);
end;

procedure ImportPathChanged(Sender: TObject);
begin
  ImportBox.Checked := Trim(ImportPath.Text) <> '';
end;

procedure BrowseImport(Sender: TObject);
var
  Folder: String;
begin
  Folder := Trim(ImportPath.Text);
  if BrowseForFolder('选择旧版程序文件夹或 CADTrans_data', Folder, False) then begin
    ImportPath.Text := Folder;
    ImportBox.Checked := True;
  end;
end;

procedure FitLogo(Image: TBitmapImage);
var
  Side, X, Y: Integer;
begin
  Side := Image.Width * 2 div 3;
  X := (Image.Width - Side) div 2;
  Y := (Image.Height - Side) div 2;
  Image.Align := alNone;
  Image.SetBounds(X, Y, Side, Side);
end;

procedure InitializeWizard;
var
  Lines: TArrayOfString;
  Suggested: String;
  FoundCad: Boolean;
begin
  FitLogo(WizardForm.WizardBitmapImage);
  FitLogo(WizardForm.WizardBitmapImage2);
  StatusFile := ExpandConstant('{tmp}\import-result.txt');
  ExtractTemporaryFile('CADTrans.exe');
  HaveData := False;
  FoundCAD := False;
  Suggested := '';
  RequestedDir := ExpandConstant('{param:IMPORTDIR|}');
  if Helper('find-portable', ExpandConstant('{src}'), Lines) then begin
    if GetArrayLength(Lines) >= 1 then HaveData := Lines[0] = '1';
    if GetArrayLength(Lines) >= 2 then FoundCAD := Lines[1] = '1';
    if GetArrayLength(Lines) >= 3 then Suggested := Lines[2];
  end;
  if RequestedDir <> '' then Suggested := RequestedDir;
  { A TInputDirWizardPage always validates a nonempty directory, even when
    the user has declined migration. A plain optional page accepts a blank. }
  ImportPage := CreateCustomPage(wpSelectDir, '旧版数据（可选）',
    '第一次使用可直接点“下一步”。只有勾选导入时才会复制旧数据。');
  ImportIntro := TNewStaticText.Create(ImportPage);
  ImportIntro.Parent := ImportPage.Surface;
  ImportIntro.AutoSize := False;
  ImportIntro.Width := ImportPage.SurfaceWidth;
  ImportIntro.Height := ScaleY(48);
  ImportIntro.WordWrap := True;
  ImportIntro.Caption := '使用过便携版时，可复制设置、词库、已上传的文件、任务和默认目录下的成果。原件会保留，外部项目目录不移动。请先关闭旧版并预留足够空间。';
  ImportLabel := TNewStaticText.Create(ImportPage);
  ImportLabel.Parent := ImportPage.Surface;
  ImportLabel.Top := ImportIntro.Height + ScaleY(6);
  ImportLabel.Caption := '旧版程序文件夹或 CADTrans_data 文件夹';
  ImportBrowse := TNewButton.Create(ImportPage);
  ImportBrowse.Parent := ImportPage.Surface;
  ImportBrowse.Width := ScaleX(78);
  ImportBrowse.Height := ScaleY(25);
  ImportBrowse.Left := ImportPage.SurfaceWidth - ImportBrowse.Width;
  ImportBrowse.Top := ImportLabel.Top + ScaleY(18);
  ImportBrowse.Caption := '浏览(&R)…';
  ImportBrowse.OnClick := @BrowseImport;
  ImportPath := TNewEdit.Create(ImportPage);
  ImportPath.Parent := ImportPage.Surface;
  ImportPath.Width := ImportBrowse.Left - ScaleX(8);
  ImportPath.Top := ImportBrowse.Top + ScaleY(1);
  ImportPath.Text := Suggested;
  ImportBox := TNewCheckBox.Create(ImportPage);
  ImportBox.Parent := ImportPage.Surface;
  ImportBox.Top := ImportPath.Top + ImportPath.Height + ScaleY(12);
  ImportBox.Width := ImportPage.SurfaceWidth;
  ImportBox.Height := ScaleY(20);
  ImportBox.Caption := '导入以上旧版数据（含保存在本机的服务密钥）';
  ImportBox.Checked := RequestedDir <> '';
  ImportPath.OnChange := @ImportPathChanged;
  NativeStatus := TNewStaticText.Create(ImportPage);
  NativeStatus.Parent := ImportPage.Surface;
  NativeStatus.AutoSize := False;
  NativeStatus.WordWrap := True;
  NativeStatus.Width := ImportPage.SurfaceWidth;
  NativeStatus.Top := ImportBox.Top + ImportBox.Height + ScaleY(20);
  NativeStatus.Height := ScaleY(62);
  if FoundCad then
    NativeStatus.Caption := '已找到 AutoCAD 控制台。安装完成后可在软件设置里核对路径。'
  else
    NativeStatus.Caption := '未自动找到 AutoCAD。安装后请在设置中指定 accoreconsole.exe。';
  Progress := CreateOutputProgressPage('正在导入旧版数据', '正在逐个复制和校验，原文件会保留。');
end;

function ShouldSkipPage(PageID: Integer): Boolean;
begin
  Result := (PageID = ImportPage.ID) and HaveData and (RequestedDir = '');
end;

function ErrorFrom(const Lines: TArrayOfString): String;
begin
  Result := '未能完成旧版导入，请检查来源目录和磁盘空间。也可以取消勾选后安装。';
  if GetArrayLength(Lines) > 0 then Result := Lines[0];
end;

function NextButtonClick(CurPageID: Integer): Boolean;
var
  Lines: TArrayOfString;
begin
  Result := True;
  if (CurPageID = ImportPage.ID) and ImportBox.Checked then begin
    if Trim(ImportPath.Text) = '' then begin
      SuppressibleMsgBox('请选择旧版文件夹，或取消勾选导入。', mbError, MB_OK, IDOK);
      Result := False;
      Exit;
    end;
    if not Helper('setup-check', Trim(ImportPath.Text), Lines) then begin
      SuppressibleMsgBox(ErrorFrom(Lines), mbError, MB_OK, IDOK);
      Result := False;
    end;
  end;
end;

{ The extracted helper shares the runtime cache rules. It only reads the
  selected directory, without opening a user profile or starting the GUI. }
function PrepareToInstall(var NeedsRestart: Boolean): String;
var
  Lines: TArrayOfString;
  OldVersion, PackageVersion: Int64;
  Target: String;
begin
  Result := '';
  Target := AddBackslash(WizardDirValue);
  if not Helper('setup-destination', Target, Lines) then begin
    Result := '无法核对安装目录，已停止覆盖。请检查权限和可用空间，或另选位置。';
    if GetArrayLength(Lines) > 0 then Result := Lines[0];
    Exit;
  end;
  { 1.1.0 did not ship any desktop component. If its executable remains,
    reject unrelated native libraries even with a conflicting marker. }
  if (FileExists(Target + 'CADTrans.Desktop.dll') or
      FileExists(Target + 'WebView2Loader.dll') or FileExists(Target + 'WebView2-LICENSE.txt')) and
     GetPackedVersion(Target + 'CADTrans.exe', OldVersion) and
     (OldVersion < PackVersionComponents(1, 1, 1, 0)) then begin
    Result := '安装目录里有其他来源的同名桌面组件。请核对原安装目录，已停止覆盖。';
    Exit;
  end;
  if GetPackedVersion(Target + 'CADTrans.exe', OldVersion) and
     GetPackedVersion(ExpandConstant('{tmp}\CADTrans.exe'), PackageVersion) and
     (OldVersion > PackageVersion) then begin
    Result := '本机程序版本更新，已停止安装。请使用相同或更高版本。';
    Exit;
  end;
  if ImportBox.Checked and not Imported then begin
    if Trim(ImportPath.Text) = '' then begin
      Result := '请选择旧版文件夹，或取消勾选导入。';
      Exit;
    end;
    Progress.Show;
    try
      Progress.SetProgress(1, 3);
      if Helper('import-portable', Trim(ImportPath.Text), Lines) then begin
        Imported := True;
        Progress.SetProgress(3, 3);
      end else
        Result := ErrorFrom(Lines);
    finally
      Progress.Hide;
    end;
  end;
end;
