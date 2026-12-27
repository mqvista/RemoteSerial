# R-002 Tailscale 后端：内置或本机

> 状态：已接受 ｜ 日期：2026-12-27 ｜ 补充 R-001

## 背景

系统 Tailscale 后端原来只为 OpenWrt 做。Windows、macOS、Linux 桌面上常常已经装了 Tailscale 并登录，再起一个内置节点要重新登录，还多占一个设备。

## 决定

1. 各平台都可以选：**内置**（程序自带的 tsnet 节点）或**本机**（已安装的 Tailscale，经 LocalAPI）。
2. 默认不变：OpenWrt 用本机的，其他平台用内置的。内置节点未登录而本机 Tailscale 在线时，界面提示可以改用本机的。
3. 使用本机的 Tailscale 时，不停止、不登出它；除非用户在 rsagent 中明确操作，不写它的设置。
4. 本机模式直接在网卡的 Tailscale 地址上监听，受系统防火墙约束；Windows 上由防火墙规则一项一并放行。

## 后果

- 两种后端是两个不同的 tailnet 节点，切换后 IP 与节点名会变，切换前要说明。
