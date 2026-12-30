# 架构

一页：这是什么、组成、代码地图、数据存在哪、跨部分的约定。每个部分怎么做的，写在代码文件开头的注释里。进度见 [plan.md](plan.md)。

## 这是什么

rsagent 是单文件程序，把一台电脑或路由器上的串口，以及它能访问的网络端口，送到异地使用。同一个程序既是**被控端**（串口所在的一侧），也可以是**控制端**（连接远端、在本机给出端口的一侧）。

```mermaid
flowchart LR
  subgraph client[使用串口的一侧]
    tool[pyserial / esptool / 串口工具]
    browser[浏览器]
    ctl["rsagent 控制端<br/>本机端口或虚拟串口"]
  end
  subgraph net[通道]
    ts[Tailscale<br/>内置节点或本机已装的]
    tc["Tailcat<br/>免账号，打洞或中继"]
    di["直连 TLS<br/>局域网或端口映射"]
  end
  subgraph host[rsagent 被控端]
    gate[身份与授权]
    web[管理界面与 API]
    bridge[串口桥接]
    fwd[端口转发]
  end
  dev[(串口设备)]
  lan[(内网设备)]
  tool --> ts
  browser --> ts
  tool --> ctl
  browser --> ctl
  ctl --> ts & tc & di
  ts & tc & di --> gate
  gate --> web & bridge & fwd
  bridge --> dev
  fwd --> lan
```

## 设备、使用方式、通道

三者互相独立（R-010）：任何设备可以用它支持的任一方式、经任一可用的通道使用。

| 设备 | 网络端口 | 本机端口 | 虚拟串口 | 虚拟 USB |
|---|---|---|---|---|
| 串口 | 裸 TCP、RFC2217 | ✓ | ✓ | — |
| 端口转发 | TCP、UDP（R-014） | ✓ | — | — |
| 局域网段 | 子网路由（只走 Tailscale） | — | — | — |
| USB 设备（R-015） | — | — | — | ✓ |

网络端口不要求使用者装 rsagent；其余三种要求双方都有。

串口可以在本机，也可以是网络串口：没有 rsagent 的设备以 RFC2217 或原始 TCP 开放的。使用的人就在这台电脑上时，网络串口也能直接给出虚拟串口，不需要对方有 rsagent（R-017）。

## 三个通道

| 通道 | 适合 | 对端是谁由什么认定 | 控制端需要 rsagent 吗 |
|---|---|---|---|
| Tailscale | 长期固定站点、已有 tailnet | WhoIs 认定的节点 | 不需要，任何 tailnet 设备直接用端口；装了的可以用本机端口 |
| Tailcat | 临时接入、没有账号 | WireGuard 公钥 | 需要 |
| 直连 | 无外网的局域网、已有端口映射 | 控制端自己的证书，或令牌；被控端由指纹固定 | 需要 |

各通道独立开关，可以同时开启。Tailscale 有两种后端：程序内置的节点，或本机已安装的 Tailscale（R-002，各平台都可选）。

## 组成

- **core**：节点、桥接、通道、HTTP API。前台运行（`run`）、系统服务（`service run`），或与 shell 同进程。
- **shell**：Windows 与 macOS 的托盘 / 菜单栏图标和窗口。只经本机 HTTP API 与 core 通信，所以单进程与服务两种模式共用全部界面。
- **前端**：`web/`，构建后嵌入程序。
- **LuCI 页面**：`deploy/openwrt/`，经 `rsagent ctl` 调用本机 API 的薄客户端。

## 代码地图

| 目录 | 内容 |
|---|---|
| `cmd/rsagent` | 入口与子命令（cobra），每组一个文件 |
| `cmd/tsprobe` | 联调用的临时 tailnet 节点 |
| `internal/app` | 装配：core 的启动与退出、管理界面的监听、代理、状态文件、桌面模式 |
| `internal/bridge` | 串口桥接，串口在本机或网络上；`Manager` 按配置与网络状态启停各桥接 |
| `internal/forward` | 端口转发：连到目标、限制条数、随配置与网络启停（R-014） |
| `internal/rfc2217` | RFC2217 的服务端与客户端 |
| `internal/tsnode` | Tailscale 节点：内置 tsnet，或经 LocalAPI 使用本机的 tailscaled |
| `internal/systs` | 本机 Tailscale 的检测（各平台）；OpenWrt 上的安装、启动与防火墙 |
| `internal/link` | 三个通道共用的握手协议、设备清单的推送、远端地址的写法；TCP 与 UDP 的双向转发 |
| `internal/secret` | 密钥与令牌的加密保存 |
| `internal/access` | 被控端：Tailcat 与直连的监听；三个通道共用的授权（信任名单、待授权、单次授权、令牌）与全部连接的登记 |
| `internal/fsutil` | 小文件的原子保存 |
| `internal/remote` | 控制端：已保存的远端、tailnet 中的自动发现、拨号、重连、本机端口、虚拟串口、远程升级；把界面对远端串口的请求转给远端（R-016） |
| `internal/usb` | USB 设备：接管本机的设备供远端使用，把远端的设备交给系统（R-015） |
| `internal/vserial` | 虚拟串口：模拟 USB 串口设备，经 USB/IP 交给系统的驱动（R-011） |
| `internal/web` | HTTP API、来源识别与登录、事件推送、网页终端、嵌入的前端 |
| `internal/config` | 配置文件与数据目录布局 |
| `internal/deploy` | 开机启动、系统服务、防火墙、WebView2、提权子进程 |
| `internal/update` | 自更新；远程升级的接收、试运行与换回（R-012） |
| `internal/shell` | 托盘与窗口 |
| `internal/netproxy` | 前置代理 |
| `internal/photonicat` | Photonicat 2 小屏幕页 |
| `locales/` | 全部界面文字的唯一来源，每种语言一个文件（R-009） |
| `internal/msg` | 发给界面的消息：代码、参数、原始报错；构造函数由 `tools/i18n` 生成 |
| `internal/i18n` | 本机显示的语言：托盘、小屏幕与给 LuCI 的现成文字 |
| `internal/buildinfo` | 程序与依赖的版本信息 |
| `tools/` | 图标、发布清单、OpenWrt 套件、LuCI 翻译、依赖版本检查（R-006） |
| `web/src` | Vue 3 前端：`pages` 与路由一一对应，`serial`、`tailscale`、`settings` 是页面的组成部分，`ui` 是通用控件，另有 `api`、`stores`、`i18n`、`layout`、`utils`；`web/tests` 是布局检查与模拟后端 |
| `deploy/` | 安装脚本、ACL 模板，以及 `linux`、`macos`、`windows`、`openwrt`（含 LuCI 页面）各平台的打包 |

## 数据位置

数据目录默认值见 `internal/config/paths.go`。单进程与服务模式共用同一目录，切换模式不迁移。

| 数据 | 位置 |
|---|---|
| 配置（不含任何密钥） | `config.json` |
| 内置 Tailscale 节点的状态，含私钥 | `tsstate/` |
| Tailcat 密钥、直连证书、信任名单；控制端的身份与已保存的远端 | `remote/`，经 `internal/secret` 保存 |
| 日志与串口录制 | `logs/`（OpenWrt 在内存盘 `/tmp/rsagent/logs`） |
| 下载的更新 | `update/` |

## 跨部分的约定

- **桥接与网络解耦**：启用的桥接在任一通道可用、或自己设有本机端口时运行，网络串口一直运行；某个通道断开只影响经它来的客户端。
- **来源决定权限**：请求来自本机、局域网、tailnet 还是其他通道，由监听它的一侧标注，不按端口推断。局域网要登录，三个通道的设备都先经 `internal/access` 授权（R-013）。
- **拒绝别的网站**：浏览器里任何网页都能访问本机与 tailnet 的管理界面，所以每个来源都拒绝跨站的写请求与 WebSocket；本机与 tailnet 来源还要求以这台机器的名字访问（tailnet 侧为 IP、节点名、`*.ts.net` 与设置中登记的域名），别的网站把域名解析到这里也进不来。
- **不能绕回自己**：端口转发与网络串口在解析出地址之后，拦下通往本程序管理端口的连接。
- **不能切断自己**：经某个通道来的请求，不能关闭这个通道或吊销自己；收紧设置时先授权自己。
- **不改用户的 Tailscale**：使用本机 Tailscale 时，只在用户明确操作（登录、保存子网路由）时写它的设置。
- **配置只有一处**：`config.json` 与 API 是唯一来源，LuCI 与命令行都经 API。改动走 `Config.Modify`，校验并落盘成功后才生效。
- **密钥不外露**：不写入配置与日志，不放在命令行参数里；被控端只存令牌的哈希。
- **拒绝用原因码**：两端按 `link.Code` 判断，不按文字匹配；第三方的报错原样显示。
- **文字**：后端只返回代码与参数（`internal/msg`、`link.Code`），由显示的一端生成文字；日志与命令行用英文。LuCI 还不认代码，所以带代码的字段旁另有一份现成文字（`error`、`message` 等），只供它使用。

## 其他文档

| 文档 | 内容 |
|---|---|
| [building.md](building.md) | 开发、打包与发布 |
| [plan.md](plan.md) | 进行中、待做、待定、已知问题 |
| [decisions/](decisions/README.md) | 决定及理由 |
| [使用说明.md](使用说明.md) | 安装、接入与排错 |
| [release-notes.md](release-notes.md) | 下一次发布的说明，写进 Release 页与更新清单 |
| [photonicat.md](photonicat.md) | Photonicat 2 屏幕程序的外部事实 |