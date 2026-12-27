# 开发、打包与发布

## 本地运行

```powershell
# 前端开发服务器（代理 /api 和 /ws 到 core）
cd web; npm install; npm run dev

# core，数据目录指到仓库外避免污染 ProgramData
go run ./cmd/rsagent run --console --data-dir $env:TEMP\rsagent-dev
```

浏览器打开 `http://127.0.0.1:7890/`。未构建前端时显示提示页，API 仍可用。

只看界面：`cd web; npm run build; node tests/mock.mjs`，用模拟的后端打开构建好的页面。

- **文字**：写在 `locales/`，改完运行 `go run ./tools/i18n`（R-009）。
- **布局检查**（需要时才跑，用本机的 Chrome）：先 `npm run build`，再 `npm run layout`；加 `-- --shots <目录>` 同时截图，加 `-- --readme` 重取 README 的配图。
- **依赖版本**：每次编译都会检查 Tailscale 与 Tailcat 有没有新版本并打印出来（`tools/deps`），日常编译只提示，发布时落后就停下（R-006）。编入的版本见 `rsagent version` 与“关于”页。

## 联调工具 tsprobe

用一个临时 tsnet 节点从 tailnet 侧访问 agent，不依赖本机官方客户端：

```powershell
go build -o dist/tsprobe.exe ./cmd/tsprobe
.\dist\tsprobe.exe -authkey <key> -get http://100.x.y.z/api/status
.\dist\tsprobe.exe -authkey <key> -tcp 100.x.y.z:2217 -send "hello\r\n" -wait 5s
```

它会先做 disco 和 TSMP ping 并打印对端在 netmap 中的状态，便于区分"没有路径"和"ACL 拦截"。

## 打包

```powershell
# Windows
.\build.ps1 -Version 0.7.0  # 前端 + windows/amd64（GUI 子系统）+ linux/arm64，输出到 dist/
.\build.ps1 -SkipWeb        # 跳过前端
.\build.ps1 -Version 0.7.0 -Installer -Manifest   # 另外生成安装包（需 Inno Setup 6）和 manifest.json
```

```sh
# Linux / macOS
make all
make deb VERSION=0.7.0 ARCH=arm64    # 需要 nfpm
make manifest VERSION=0.7.0

# 仅 macOS 主机（需要 Xcode 命令行工具，串口枚举与窗口依赖 CGO）
make darwin                          # dist/rsagent-darwin-{arm64,amd64}
make macapp VERSION=0.7.0            # 通用二进制的 dist/RemoteSerial Agent.app 及 rsagent-macos.zip，ad-hoc 签名
make dmg VERSION=0.7.0               # 另外生成拖放安装用的 dist/rsagent-macos.dmg（zip 仍用于自更新）
make openwrt VERSION=0.7.0           # OpenWrt 离线安装包 dist/rsagent-openwrt-{amd64,arm64}.tar.gz（含 LuCI 页面）与 dist/luci-app-rsagent.tar.gz
make openwrt-pkg VERSION=0.7.0       # OpenWrt 套件 dist/rsagent_*.ipk、rsagent-*.apk，以及 luci-app-rsagent、rsagent-photonicat 的 .ipk/.apk（.apk 需要 docker）
make luci-pot                        # 修改 LuCI 页面文字后重新生成翻译模板，再补 po/zh_Hant/rsagent.po
```

macOS 需要 macOS 13 Ventura 或更新版本（Go 1.27 的最低要求；`make darwin` 用 `MACOS_MIN` 指定，不要依赖编译机的系统版本）。双击 `.app` 进入菜单栏图标加窗口的模式，窗口为系统 WebKit，数据目录为 `~/Library/Application Support/RemoteSerial`。

macOS 的系统服务注册为 launchd 守护进程（`/Library/LaunchDaemons/RemoteSerialAgent.plist`），开机即运行，但以数据目录属主（安装者本人）身份执行，日志写到数据目录的 `logs/`。安装、启停、卸载会弹出系统的管理员授权框；core 以服务运行时，这些操作须在本机的 RemoteSerial Agent 窗口中进行（服务进程本身弹不出授权框）。自更新下载 `rsagent-macos.zip` 并替换整个 `.app`，服务使用的程序副本一并替换后原地重启。

## 发布

先更新 `docs/release-notes.md`，它是 Release 页与程序内“更新内容”的文字。

**在 GitHub 上编译**：在 Actions 页面手动运行 `.github/workflows/release.yml`，填版本号，它编译全部平台并创建 tag 与 Release。

**在 macOS 上本地编译并上传**（Windows 安装包需在 Windows 上用 Inno Setup 打包）：

```sh
V=0.7.0
git tag -a v$V -m v$V && git push origin v$V
make deps-release                   # Tailscale 或 Tailcat 有新版本就停下；确定不升级时 KEEP="模块@新版本"
rm -rf dist && make web windows linux-arm64 linux-amd64 VERSION=$V
make deb VERSION=$V ARCH=arm64 && make deb VERSION=$V ARCH=amd64   # 需要 nfpm
make dmg openwrt openwrt-pkg VERSION=$V   # openwrt-pkg 需要 docker（OrbStack 即可）
rm -f dist/rsagent-darwin-*        # 裸程序不发布，macOS 自更新走 rsagent-macos.zip
make manifest VERSION=$V NOTES=docs/release-notes.md
gh release create v$V --verify-tag --notes-file docs/release-notes.md dist/rsagent-* dist/rsagent_* dist/luci-app-rsagent* dist/*.deb dist/manifest.json dist/SHA256SUMS
```

程序内自更新默认读取最新 Release 的 `manifest.json`，仓库需为公开，或在设置中把清单地址改为自建服务器。
