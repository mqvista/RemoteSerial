; RemoteSerial Agent 安装包（Inno Setup 6）
;
; 编译：ISCC.exe /DAppVersion=0.4.0 deploy\windows\rsagent.iss
; build.ps1 -Installer 会自动调用。
;
; 静默批量部署示例（OAuth client secret 入网 + 计划任务 + 防火墙）：
;   rsagent-setup-0.4.0.exe /VERYSILENT /SUPPRESSMSGBOXES /NORESTART ^
;     /AUTHKEY=tskey-client-xxxx /TAGS=tag:serial-agent /HOSTNAME=rs-site1 /TASKS="autostart,firewall"
; 装为服务：/TASKS="service,firewall"
; 升级时不写 /TASKS，启动方式与防火墙保持原样。
;
; 选项与“设置”页的名称一致，文字在 locales/，程序没有的语言在
; languages.json，由 tools/i18n 生成 messages.gen.iss（R-009）。

#ifndef AppVersion
  #define AppVersion "0.0.0"
#endif
#ifndef SourceExe
  #define SourceExe "..\..\dist\rsagent-windows-amd64.exe"
#endif
#define AppName "RemoteSerial Agent"
#define AppExe "rsagent.exe"
#define ServiceName "RemoteSerialAgent"
#define FirewallRule "RemoteSerial Agent (UDP)"
; 虚拟串口与 USB 设备用的 usbip-win2、usbipd-win，与 internal/deploy 的 usbip_windows.go、internal/usb 的 host_windows.go 相同
#define DriverKey "SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\{199505b0-b93d-4521-a8c7-897818e0205a}_is1"
#define ShareKey "SOFTWARE\usbipd-win"

[Setup]
AppId={{B0C7E1E2-6D0A-4F7C-9E2B-6C0B5A1D2E3F}
AppName={#AppName}
AppVersion={#AppVersion}
AppVerName={#AppName} {#AppVersion}
AppPublisher=mqvista
AppPublisherURL=https://github.com/mqvista/RemoteSerial
AppSupportURL=https://github.com/mqvista/RemoteSerial
DefaultDirName={autopf}\RemoteSerial
DefaultGroupName={#AppName}
DisableProgramGroupPage=yes
OutputDir=..\..\dist
OutputBaseFilename=rsagent-setup-{#AppVersion}
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
PrivilegesRequired=admin
Compression=lzma2
SolidCompression=yes
WizardStyle=modern
SetupIconFile=..\..\internal\shell\icon.ico
UninstallDisplayIcon={app}\{#AppExe}
UninstallDisplayName={#AppName}
; 选项按电脑现在的状态勾选（见 [Code]），不用上次安装时的选择：之后可能在“设置”里改过
UsePreviousTasks=no
MinVersion=10.0
; 运行中的实例由 [Code] 里的 PrepareToInstall 用 rsagent quit / service stop 结束
CloseApplications=no
RestartApplications=no

; [Languages] 与 [CustomMessages]
#include "messages.gen.iss"

[Tasks]
Name: "autostart"; Description: "{cm:deploy_atLogin}"; GroupDescription: "{cm:deploy_startup}:"
Name: "service"; Description: "{cm:deploy_service}"; GroupDescription: "{cm:deploy_startup}:"; Flags: unchecked
Name: "firewall"; Description: "{cm:setup_firewall}"; GroupDescription: "{cm:deploy_components}:"
Name: "desktopicon"; Description: "{cm:CreateDesktopIcon}"; GroupDescription: "{cm:AdditionalIcons}"; Flags: unchecked

[Files]
Source: "{#SourceExe}"; DestDir: "{app}"; DestName: "{#AppExe}"; Flags: ignoreversion

[Icons]
Name: "{group}\{#AppName}"; Filename: "{app}\{#AppExe}"
Name: "{group}\{cm:UninstallProgram,{#AppName}}"; Filename: "{uninstallexe}"
Name: "{autodesktop}\{#AppName}"; Filename: "{app}\{#AppExe}"; Tasks: desktopicon

[Run]
; 命令行给了 /AUTHKEY 时先入网；key 只经过命令行，不落盘
Filename: "{app}\{#AppExe}"; Parameters: "provision --auth-key ""{param:AUTHKEY}"" --tags ""{param:TAGS|tag:serial-agent}""{code:HostnameArg}{code:ControlURLArg}"; Flags: runhidden waituntilterminated; Check: HasAuthKey
; 取消勾选的也要真的去掉
Filename: "{app}\{#AppExe}"; Parameters: "deploy firewall-add"; Flags: runhidden waituntilterminated; Check: Want('firewall')
Filename: "{app}\{#AppExe}"; Parameters: "deploy firewall-remove"; Flags: runhidden waituntilterminated; Check: Drop('firewall')
Filename: "{app}\{#AppExe}"; Parameters: "deploy task-install"; Flags: runhidden waituntilterminated; Check: Want('autostart')
Filename: "{app}\{#AppExe}"; Parameters: "deploy task-remove"; Flags: runhidden waituntilterminated; Check: Drop('autostart')
; 服务用的是程序的副本，升级时重新安装一次才会换成新的
Filename: "{app}\{#AppExe}"; Parameters: "service install"; Flags: runhidden waituntilterminated; Check: Want('service')
Filename: "{app}\{#AppExe}"; Parameters: "service uninstall"; Flags: runhidden waituntilterminated; Check: Drop('service')
Filename: "{app}\{#AppExe}"; Description: "{cm:LaunchProgram,{#AppName}}"; Flags: nowait postinstall skipifsilent runasoriginaluser
Filename: "{app}\{#AppExe}"; Flags: nowait runasoriginaluser; Check: LaunchSilently

[UninstallRun]
Filename: "{app}\{#AppExe}"; Parameters: "quit"; Flags: runhidden waituntilterminated; RunOnceId: "quit"
Filename: "{app}\{#AppExe}"; Parameters: "service uninstall"; Flags: runhidden waituntilterminated; RunOnceId: "service"
Filename: "{app}\{#AppExe}"; Parameters: "deploy task-remove"; Flags: runhidden waituntilterminated; RunOnceId: "task"
Filename: "{app}\{#AppExe}"; Parameters: "deploy firewall-remove"; Flags: runhidden waituntilterminated; RunOnceId: "firewall"

[UninstallDelete]
Type: files; Name: "{app}\{#AppExe}.old"

[Code]
var
  Detected, WasInstalled: Boolean;
  HadAutostart, HadService, HadFirewall: Boolean;

function HasAuthKey(): Boolean;
begin
  Result := ExpandConstant('{param:AUTHKEY}') <> '';
end;

function HostnameArg(Param: String): String;
var
  H: String;
begin
  H := ExpandConstant('{param:HOSTNAME}');
  if H <> '' then
    Result := ' --hostname "' + H + '"'
  else
    Result := '';
end;

function ControlURLArg(Param: String): String;
var
  U: String;
begin
  U := ExpandConstant('{param:CONTROLURL}');
  if U <> '' then
    Result := ' --control-url "' + U + '"'
  else
    Result := '';
end;

function Succeeds(Exe, Params: String): Boolean;
var
  ResultCode: Integer;
begin
  Result := Exec(ExpandConstant('{sys}\') + Exe, Params, '', SW_HIDE, ewWaitUntilTerminated, ResultCode) and (ResultCode = 0);
end;

// 只看退出码：这些命令的输出随系统语言变化。
procedure Detect();
begin
  if Detected then
    exit;
  Detected := True;
  HadAutostart := Succeeds('schtasks.exe', '/Query /TN "{#AppName}"');
  HadService := Succeeds('sc.exe', 'query {#ServiceName}');
  HadFirewall := Succeeds('netsh.exe', 'advfirewall firewall show rule name="{#FirewallRule}"');
end;

function Had(Task: String): Boolean;
begin
  Detect();
  Result := ((Task = 'autostart') and HadAutostart) or ((Task = 'service') and HadService) or ((Task = 'firewall') and HadFirewall);
end;

function Upgrading(): Boolean;
begin
  Result := Had('autostart') or Had('service') or FileExists(ExpandConstant('{app}\{#AppExe}'));
end;

// 静默升级没有写明选项时保持原样，否则按勾选的来。
function Want(Task: String): Boolean;
begin
  if WizardSilent and WasInstalled and (ExpandConstant('{param:TASKS|-}') = '-') and (ExpandConstant('{param:MERGETASKS|-}') = '-') then
    Result := Had(Task)
  else
    Result := WizardIsTaskSelected(Task);
end;

function Drop(Task: String): Boolean;
begin
  Result := Had(Task) and not Want(Task);
end;

function LaunchSilently(): Boolean;
begin
  Result := WizardSilent and not Want('service');
end;

procedure SelectTask(Task: String);
begin
  if Had(Task) then
    WizardSelectTasks(Task)
  else
    WizardSelectTasks('!' + Task);
end;

// 已经装过时，选项显示电脑现在的状态。
procedure CurPageChanged(CurPageID: Integer);
begin
  if (CurPageID <> wpSelectTasks) or WizardSilent or Detected or not Upgrading() then
    exit;
  SelectTask('autostart');
  SelectTask('service');
  SelectTask('firewall');
end;

// 安装前结束正在运行的托盘实例和服务，否则程序文件被占用。
function PrepareToInstall(var NeedsRestart: Boolean): String;
var
  Exe: String;
  ResultCode: Integer;
begin
  Result := '';
  WasInstalled := Upgrading();
  Exe := ExpandConstant('{app}\{#AppExe}');
  if FileExists(Exe) then
  begin
    Exec(Exe, 'quit', '', SW_HIDE, ewWaitUntilTerminated, ResultCode);
    if Had('service') then
      Exec(Exe, 'service stop', '', SW_HIDE, ewWaitUntilTerminated, ResultCode);
    Sleep(1500);
  end;
end;

procedure RemoveOne(Key, Action, Name: String);
var
  ResultCode: Integer;
begin
  if not RegKeyExists(HKLM64, Key) then
    exit;
  if not Exec(ExpandConstant('{app}\{#AppExe}'), 'deploy ' + Action, '', SW_HIDE, ewWaitUntilTerminated, ResultCode) or (ResultCode <> 0) then
    MsgBox(FmtMessage(SetupMessage(msgUninstalledMost), [Name]), mbError, MB_OK);
end;

// 其他程序可能也在用，所以要问，静默卸载时保留。[UninstallRun] 的 Check 在安装时就判断了，不能放在那里。
procedure RemoveDriver();
var
  Exe: String;
  ResultCode: Integer;
begin
  if UninstallSilent or not (RegKeyExists(HKLM64, '{#DriverKey}') or RegKeyExists(HKLM64, '{#ShareKey}')) then
    exit;
  if MsgBox(CustomMessage('setup_removeDriver'), mbConfirmation, MB_YESNO or MB_DEFBUTTON2) <> IDYES then
    exit;
  // 先结束使用它们的实例
  Exe := ExpandConstant('{app}\{#AppExe}');
  Exec(Exe, 'quit', '', SW_HIDE, ewWaitUntilTerminated, ResultCode);
  Exec(Exe, 'service stop', '', SW_HIDE, ewWaitUntilTerminated, ResultCode);
  RemoveOne('{#DriverKey}', 'usbip-remove', 'usbip-win2');
  RemoveOne('{#ShareKey}', 'usbipd-remove', 'usbipd-win');
end;

procedure CurUninstallStepChanged(CurUninstallStep: TUninstallStep);
var
  DataDir: String;
begin
  if CurUninstallStep = usUninstall then
    RemoveDriver();
  if CurUninstallStep = usPostUninstall then
  begin
    DataDir := ExpandConstant('{commonappdata}\RemoteSerial');
    if (not UninstallSilent) and DirExists(DataDir) then
      if MsgBox(CustomMessage('setup_removeData') + #13#10 + DataDir,
                mbConfirmation, MB_YESNO or MB_DEFBUTTON2) = IDYES then
        DelTree(DataDir, True, True, True);
  end;
end;
