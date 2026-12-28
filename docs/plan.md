# 计划

一页：进行中、待做、待定、已知问题。做完的删掉，过程在 git 提交信息里；定下来的事写进 [decisions/](decisions/README.md)。

## 进行中

没有。

## 待做

- 虚拟串口：Linux 用 `vhci_hcd`（R-011）。
- USB 透传：走 USB/IP。使用端与虚拟串口同一个驱动（R-011）；共享端 Linux 用内核自带的，Windows 可用 usbipd-win，签名与授权条款待核对。
- LuCI 页面显示新通道的状态与端口转发，文字改用 `locales/`，之后去掉接口里给它的现成文字。

## 待定

- 每个串口在空闲时 DTR、RTS 开着还是关着：直接连网络端口（RFC2217）的软件先关 DTR 再关 RTS 时，ESP32 等开发板会重启；经虚拟串口没有这个问题。
- 自定义虚拟串口的 USB 编号，默认沿用现在的。

## 已知问题

- 硬件流控（RTS/CTS）不支持，串口库的限制。

还没有实测的：

- **虚拟串口**：断线重连、睡眠唤醒、高负载下长时间收发；Windows 上驱动的安装与卸载按钮。macOS 上以系统服务运行时使用 usbip-macos、与真实的远端相连、烧录 ESP32、常用串口软件。
- **授权**：单次授权、经 Tailcat 与直连的授权、待授权的浏览器页面，在两台真实电脑之间。
- **端口转发**：在两台真实电脑之间，经 Tailcat 与本机 Tailscale；拔网线、断电后一分钟内断开；长时间连着 PLC。
- **网络**：Tailcat 跨 NAT，直连经端口映射，Headscale。
- **升级**：从 0.6 升级；远程升级在 Windows 系统服务、macOS 与 OpenWrt 上；升级时的进度条。
- **Windows**：安装系统服务后界面自动恢复；防火墙的修复与移除按钮；以系统服务运行时使用本机 Tailscale；安装包的实际安装。
- **macOS**：这一版的全部改动，包括菜单栏图标的左右键与使用本机 Tailscale。
- **Linux 与 OpenWrt**：deb 与套件的实际安装。Photonicat 2 的待实机确认项见 [photonicat.md](photonicat.md)。
- **第三方工具**：hub4com 映射。
