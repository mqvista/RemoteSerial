# R-002 Tailscale 后端：内置或本机

> 状态：已接受 ｜ 日期：2026-12-27 ｜ 补充 R-001

## 背景

系统 Tailscale 后端原来只为 OpenWrt 做。Windows、macOS、Linux 桌面上常常已经装了 Tailscale 并登录，再起一个内置节点要重新登录，还多占一个设备。

## 决定

1. 各平台都可以选：**内置**（程序自带的 tsnet 节点）或**本机**（已安装的 Tailscale，经 LocalAPI）。
2. 默认不变：OpenWrt 用本机的，其他平台用内置的。内置节点未登录而本机 Tailscale 在线时，界面提示可以改用本机的。
3. 使用本机的 Tailscale 时，不停止、不登出它；除非用户在 rsagent 中明确操作，不写它的设置。
4. 本机模式直接在网卡的 Tailscale 地址上监听，受系统防火墙约束。Windows 上 Tailscale 自己会放行；防火墙规则一项另为 rsagent 加一条只对 Tailscale 地址段的允许规则，避免首次监听时的弹窗留下拒绝规则。

## 后果

- 两种后端是两个不同的 tailnet 节点，切换后 IP 与节点名会变，切换前要说明。
- Windows 上 Tailscale 同一时刻只供一个用户使用，以先连上的为准；以系统服务运行的 rsagent 不受限。rsagent 以某个用户的身份运行时，同一台电脑的其他用户无法打开 Tailscale。
- Tailscale 没有打开「Run unattended」时，开机后没有人登录就不会上线，rsagent 也随之离线。无人值守的站点仍以内置节点为宜。
