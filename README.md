<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/images/logo-dark.svg">
    <img src="docs/images/logo.svg" alt="" width="88">
  </picture>
</p>
<h1 align="center">RemoteSerial</h1>
<p align="center">把一台电脑或路由器上的串口与内网端口，安全地送到另一地使用。</p>
<p align="center">
  <a href="../../releases/latest">下载</a>　<a href="docs/使用说明.md">使用说明</a>　<a href="docs/architecture.md">架构</a>　<a href="docs/plan.md">计划</a>
</p>

![总览：本机设备、远端设备与通道](docs/images/overview.png)

串口所在的电脑运行 `rsagent`，它是一个文件，不需要另装运行环境。使用的一侧可以只用浏览器或任何支持 TCP、RFC2217 的串口工具，也可以同样运行 `rsagent`，让远端的串口出现在自己电脑的本机端口或虚拟 COM 口上。

## 功能

- **三种通道，可同时开启**

  | 通道 | 适合 | 对方需要 |
  |---|---|---|
  | Tailscale | 已有 tailnet；内置节点或电脑上已装的 Tailscale 任选 | 在同一 tailnet 中 |
  | Tailcat | 没有账号、没有公网地址；能打洞就直连，否则走中继 | rsagent |
  | 直连 | 局域网或已有端口映射，不需要外网 | rsagent |

- **USB 设备**（Windows、Linux）：把整个 USB 设备接到自己的电脑上，适合调试器、加密狗与专用仪器，见[使用说明](docs/使用说明.md)第 15 节。
- **虚拟串口**（Windows、macOS）：远端的串口成为本机的串口，打开时才占用远端，离线时不消失。Windows 上是 COM 口，可以用 esptool 等工具烧录；macOS 上装有 usbip-macos 时同样如此（首次使用时自动下载安装）；没有时是一个固定的路径，不支持 DTR、RTS。
- **网络串口**：串口服务器、ser2net 等以 RFC2217 或原始 TCP 开放的串口，不需要对方有 rsagent，添加后与本机的串口一样收发、录制与共享，也可以成为本机的 COM 口，见[使用说明](docs/使用说明.md)第 16 节。
- **远程改串口参数**：经 RFC2217 设置波特率、数据格式，控制 DTR/RTS，发送 break；也可以只传原始数据。
- **在浏览器中收发**：监看两个方向、文字与 HEX、时间戳记、终端机、录制；复制时可不带时间；可以旁观而不影响正在使用的人；远端的串口同样在本机的界面中收发、改参数。
- **自动发现**：同一 tailnet 中运行着 rsagent 的设备自动列出，一键连接。
- **逐个授权**：三个通道同一套规则，新设备先授权，也可以只授权一次；按设备与通道分别记，撤销后立即断开。
- **无人值守**：登录后启动或系统服务，断线与拔插后自动恢复，按 USB 识别码认设备，可在界面中更新，也可以从另一台电脑远程升级，失败时自动换回旧版本。
- **端口转发**：把只有远端能访问的地址（PLC、网关、摄像头的网页）经三种通道送到自己的电脑，TCP 与 UDP 都可以。
- **子网共用**：把远端局域网的网段共用给 tailnet。
- **OpenWrt**：提供套件与 LuCI 页面。

![串口页：收发内容、控制线与访问地址](docs/images/serial.png)

## 安装

从[发布页](../../releases/latest)下载：

| 系统 | 文件 |
|---|---|
| Windows | 安装包 `rsagent-setup-<版本>.exe`，或免安装的 `rsagent-windows-amd64.exe` |
| macOS 13 及以上 | `rsagent-macos.dmg` |
| Linux | `.deb`，或用下面的脚本 |
| OpenWrt 24.10、25.x | `.ipk` / `.apk`，或用下面的脚本 |

```sh
curl -fsSL https://raw.githubusercontent.com/mqvista/RemoteSerial/main/deploy/install.sh | sudo sh   # Linux
wget -qO- https://raw.githubusercontent.com/mqvista/RemoteSerial/main/deploy/install.sh | sh          # OpenWrt
```

静默安装、批量部署与 OpenWrt 的细节见[使用说明](docs/使用说明.md)。

## 开始使用

**串口所在的一侧**

1. 打开 rsagent。Linux 上用浏览器打开 `http://127.0.0.1:7890/`。
2. 点“本机设备”旁的加号，选“串口”，选择端口与波特率。
3. 在“网络”下开启一个通道：在 Tailscale、Tailcat 或直连中开启“允许连入”。Tailscale 按提示登录，另两个复制本机位址。首次连来的设备在“授权”页授权。

**使用的一侧**

- 在同一 tailnet 中：浏览器打开 `http://<节点名>/`，或让串口工具连接 `rfc2217://<节点名>:2217`。tailnet 的 ACL 要放行这些端口，模板见 [deploy/acl.example.json](deploy/acl.example.json)。
- 经任一通道：也运行 rsagent，点“远端设备”旁的加号。同一 tailnet 中的设备会自动列出，其余的填入对方给的位址。连上后启用要用的串口，串口工具连接显示的本机端口。

![远端页：启用远端的串口并得到本机端口](docs/images/remote.png)

只认 COM 口的软件，在 Windows 上打开该设备的“虚拟串口”，系统里会多出一个 COM 口，见[使用说明](docs/使用说明.md)第 13 节。它需要另外安装驱动，不装时其他方式照常可用。macOS 上驱动是可选的，不装时得到的是一个设备路径。硬件流控（RTS/CTS）不支持。

## 命令行

```
rsagent              无参数等于 ui（仅 Windows）
rsagent ui           托盘 + 窗口；本机已有 core 时只唤起窗口或只跑壳
rsagent run          前台运行 core，不带界面，适合 Linux 与 systemd
rsagent service      run | install | uninstall | start | stop | restart | status
rsagent deploy       task-install 等部署动作，需要时以管理员身份调用
rsagent channel      status | enable | disable | address | reset-address  三个通道的开关与地址（被控端）
rsagent access       list | approve | reject | block | revoke | disconnect | token | new-devices  谁可以连接（被控端）
rsagent remote       list | add | edit | enable | disable | retry | remove | open | close | update  使用与升级其他电脑（控制端）
rsagent provision    --auth-key <key> --tags tag:x [--hostname 名]  无人值守入网（支持 OAuth client secret）
rsagent tailscale    status | backend <embedded|system>  内置节点或本机已装的 Tailscale；install | start | firewall 仅 OpenWrt
rsagent screen       photonicat <install|remove|status>  Photonicat 2 的小屏幕
rsagent ctl          status | service | bridge | forward | console | token | password | tailscale …  JSON 接口（LuCI 使用）
rsagent update       [--check]  检查、下载并应用更新
rsagent quit         让本机运行中的托盘实例退出
rsagent version
```

每条命令加 `--help` 查看选项，`rsagent completion` 生成 shell 补全。通用选项：`--data-dir`、`--listen`（默认 127.0.0.1:7890）、`--log-level`。

## 构建

需要 Go 1.27 与 Node 20 以上。

```sh
.\build.ps1 -Version 0.7.0     # Windows：前端、windows/amd64 与 linux/arm64，输出到 dist/
make all                       # Linux、macOS
make check                     # 提交前的检查
```

开发、各平台打包与发布见 [docs/building.md](docs/building.md)。
