# Build targets for rsagent (Linux/macOS host). Windows hosts use build.ps1.
VERSION ?= dev
COMMIT  := $(shell git rev-parse --short HEAD 2>/dev/null || echo none)
DATE    := $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
# 检查 Tailscale 与 Tailcat 的新版本并给出要注入的版本号，用到时才运行，一次 make 只查一次
DEPS_FLAGS = $(eval DEPS_FLAGS := $(shell go run ./tools/deps))$(DEPS_FLAGS)
LDFLAGS = -s -w $(DEPS_FLAGS) \
	-X rsagent/internal/buildinfo.Version=$(VERSION) \
	-X rsagent/internal/buildinfo.Commit=$(COMMIT) \
	-X rsagent/internal/buildinfo.Date=$(DATE)

.PHONY: all check deps-release web windows linux-arm64 linux-amd64 darwin darwin-arm64 darwin-amd64 macapp dmg deb openwrt openwrt-pkg router luci luci-pot manifest release run test clean

all: web windows linux-arm64

# deb 包，需要 nfpm（https://nfpm.goreleaser.com）：make deb VERSION=0.4.0 ARCH=arm64
ARCH ?= arm64
deb: linux-$(ARCH)
	mkdir -p build/nfpm && cp dist/rsagent-linux-$(ARCH) build/nfpm/rsagent
	ARCH=$(ARCH) VERSION=$(VERSION) nfpm package -f deploy/linux/nfpm.yaml -p deb -t dist/
	rm -rf build/nfpm

# 自更新清单与校验和：make manifest VERSION=0.4.0 [BASE_URL=https://...]
BASE_URL ?= https://github.com/mqvista/RemoteSerial/releases/download/v$(VERSION)
# LuCI 页面（luci-app-rsagent）的文件树，按安装后的路径排好，与架构无关：
# htdocs → /www，root → /，翻译编译成 /usr/lib/lua/luci/i18n/rsagent.<lang>.lmo。
LUCI := deploy/openwrt/luci-app-rsagent
# 包内文件归 root：Linux 的 GNU tar 与 macOS 的 bsdtar 参数不同
TAR_ROOT = $(if $(findstring GNU,$(shell tar --version)),--owner=root:0 --group=root:0,--uid 0 --gid 0 --uname root --gname root)
luci:
	rm -rf build/luci && mkdir -p build/luci/www build/luci/usr/lib/lua/luci/i18n
	cp -R $(LUCI)/htdocs/. build/luci/www/
	cp -R $(LUCI)/root/. build/luci/
	go run ./tools/luci-i18n lmo $(LUCI)/po/zh_Hant/rsagent.po build/luci/usr/lib/lua/luci/i18n/rsagent.zh-tw.lmo
	COPYFILE_DISABLE=1 tar $(TAR_ROOT) -C build -czf dist/luci-app-rsagent.tar.gz luci
	@echo dist/luci-app-rsagent.tar.gz

# 修改页面文字后重新生成翻译模板，再把新条目补进 po/zh_Hant/rsagent.po
luci-pot:
	go run ./tools/luci-i18n pot $(LUCI)/po/templates/rsagent.pot $(LUCI)/root/usr/share/luci/menu.d/luci-app-rsagent.json $(LUCI)/htdocs/luci-static/resources/view/rsagent/overview.js

# OpenWrt 离线安装包：与 Linux 同一个程序，加上安装脚本与 LuCI 页面。解压后执行 sh rsagent-openwrt/install.sh。
# 目录名不用 rsagent：常有人解压到 /tmp，会与运行时目录 /tmp/rsagent 混在一起。
openwrt: linux-amd64 linux-arm64 luci
	@for a in amd64 arm64; do \
		rm -rf build/openwrt-$$a && mkdir -p build/openwrt-$$a/rsagent-openwrt && \
		cp dist/rsagent-linux-$$a build/openwrt-$$a/rsagent-openwrt/rsagent && \
		cp deploy/install.sh build/openwrt-$$a/rsagent-openwrt/install.sh && \
		cp -R build/luci build/openwrt-$$a/rsagent-openwrt/luci && \
		chmod 755 build/openwrt-$$a/rsagent-openwrt/rsagent build/openwrt-$$a/rsagent-openwrt/install.sh && \
		COPYFILE_DISABLE=1 tar $(TAR_ROOT) -C build/openwrt-$$a -czf dist/rsagent-openwrt-$$a.tar.gz rsagent-openwrt && \
		rm -rf build/openwrt-$$a && echo "dist/rsagent-openwrt-$$a.tar.gz"; \
	done

# OpenWrt 套件：dist/ 下 rsagent 与 luci-app-rsagent 的 .ipk（24.10）与 .apk（25.x）。
# 不需要 OpenWrt SDK；.apk 用 Alpine 3.23 容器里的 apk mkpkg 生成，需要 docker（make openwrt-pkg NO_APK=1 只出 .ipk）。
openwrt-pkg: linux-amd64 linux-arm64 luci
	rm -f dist/*.ipk dist/*.apk
	go run ./tools/owpkg -version $(VERSION) -luci build/luci $(if $(NO_APK),-no-apk)

# 开发用：编译测试套件，传到路由器并安装：make router ROUTER=root@192.168.100.1
router:
	@test -n "$(ROUTER)" || { echo "usage: make router ROUTER=root@<router>"; exit 2; }
	sh tools/router-update.sh $(ROUTER)

manifest:
	go run ./tools/mkmanifest -version $(VERSION) -dir dist -base $(BASE_URL) $(if $(NOTES),-notes-file $(NOTES))

web:
	cd web && (test -f package-lock.json && npm ci || npm install)
	rm -rf internal/web/dist/assets
	cd web && npm run build

# Windows 用 GUI 子系统，双击不弹控制台；非 ui 子命令在终端里会接回父进程的控制台
windows:
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS) -H windowsgui" -o dist/rsagent-windows-amd64.exe ./cmd/rsagent

linux-arm64:
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags "$(LDFLAGS)" -o dist/rsagent-linux-arm64 ./cmd/rsagent

linux-amd64:
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "$(LDFLAGS)" -o dist/rsagent-linux-amd64 ./cmd/rsagent

# macOS 需要 CGO：go.bug.st/serial 的串口枚举调用 IOKit，只能在 macOS 主机上编译。
# 必须显式指定最低系统版本，否则 clang 默认用编译机的系统版本，旧系统会提示“无法在此版本的 macOS 上使用”。
# 与 deploy/macos/Info.plist 的 LSMinimumSystemVersion 保持一致；Go 1.27 本身最低支持 macOS 13。
MACOS_MIN := 13.0
darwin: darwin-arm64 darwin-amd64

darwin-arm64:
	MACOSX_DEPLOYMENT_TARGET=$(MACOS_MIN) CGO_ENABLED=1 GOOS=darwin GOARCH=arm64 CGO_CFLAGS="-arch arm64 -mmacosx-version-min=$(MACOS_MIN)" CGO_LDFLAGS="-arch arm64 -mmacosx-version-min=$(MACOS_MIN)" go build -trimpath -ldflags "$(LDFLAGS)" -o dist/rsagent-darwin-arm64 ./cmd/rsagent

darwin-amd64:
	MACOSX_DEPLOYMENT_TARGET=$(MACOS_MIN) CGO_ENABLED=1 GOOS=darwin GOARCH=amd64 CGO_CFLAGS="-arch x86_64 -mmacosx-version-min=$(MACOS_MIN)" CGO_LDFLAGS="-arch x86_64 -mmacosx-version-min=$(MACOS_MIN)" go build -trimpath -ldflags "$(LDFLAGS)" -o dist/rsagent-darwin-amd64 ./cmd/rsagent

# macOS .app 包（arm64 + x86_64 通用二进制，ad-hoc 签名）：make macapp VERSION=0.4.0
# 在本机临时目录组装与签名再拷回 dist/，避免仓库位于 SMB/NAS 时 codesign 因 AppleDouble/xattr 失败。
# 产物 dist/RemoteSerial Agent.app 以及 dist/rsagent-macos.zip
APP := dist/RemoteSerial Agent.app
APP_VERSION := $(patsubst v%,%,$(VERSION))
macapp: darwin
	@TMP=$$(mktemp -d) && trap 'rm -rf "$$TMP"' EXIT && \
	APP_TMP="$$TMP/RemoteSerial Agent.app" && \
	mkdir -p "$$APP_TMP/Contents/MacOS" "$$APP_TMP/Contents/Resources" && \
	lipo -create -output "$$APP_TMP/Contents/MacOS/rsagent" dist/rsagent-darwin-arm64 dist/rsagent-darwin-amd64 && \
	sed 's/@VERSION@/$(if $(filter dev,$(APP_VERSION)),0.0.0,$(APP_VERSION))/g' deploy/macos/Info.plist > "$$APP_TMP/Contents/Info.plist" && \
	cp deploy/macos/rsagent.icns "$$APP_TMP/Contents/Resources/rsagent.icns" && \
	xattr -cr "$$APP_TMP" && \
	codesign --force --sign - "$$APP_TMP" && \
	ditto -c -k --keepParent "$$APP_TMP" "$$TMP/rsagent-macos.zip" && \
	rm -rf "$(APP)" dist/rsagent-macos.zip && \
	cp "$$TMP/rsagent-macos.zip" dist/rsagent-macos.zip && \
	ditto --norsrc "$$APP_TMP" "$(APP)"

# 拖放安装用的磁盘映像：.app 加一个指向 /Applications 的快捷方式。自更新仍使用 zip。
DMG := dist/rsagent-macos.dmg
dmg: macapp
	@TMP=$$(mktemp -d) && trap 'rm -rf "$$TMP"' EXIT && \
	mkdir -p "$$TMP/dmg" && \
	ditto -x -k dist/rsagent-macos.zip "$$TMP/dmg" && \
	ln -s /Applications "$$TMP/dmg/Applications" && \
	hdiutil create -volname "RemoteSerial Agent" -srcfolder "$$TMP/dmg" -ov -format UDZO "$$TMP/rsagent-macos.dmg" && \
	cp "$$TMP/rsagent-macos.dmg" "$(DMG)"

# 发布前的依赖检查：落后就停下。要留在现在的版本时逐个点名：KEEP="tailscale.com@v1.2.3"
deps-release:
	go run ./tools/deps -release $(addprefix -keep ,$(KEEP)) > /dev/null

# 一键构建全部发布产物（macOS 主机）：make release VERSION=0.6.8 [KEEP="模块@新版本 …"]
release:
	@test "$(VERSION)" != "dev" || { echo "usage: make release VERSION=x.y.z"; exit 2; }
	$(MAKE) deps-release
	rm -rf dist
	$(MAKE) web windows linux-arm64 linux-amd64 VERSION=$(VERSION)
	$(MAKE) deb VERSION=$(VERSION) ARCH=arm64
	$(MAKE) deb VERSION=$(VERSION) ARCH=amd64
	$(MAKE) dmg openwrt openwrt-pkg VERSION=$(VERSION)
	rm -rf "dist/RemoteSerial Agent.app" dist/rsagent-darwin-*
	$(MAKE) manifest VERSION=$(VERSION) NOTES=docs/release-notes.md

run:
	go run ./cmd/rsagent run --console

test:
	go test ./...

# 提交前的全部检查：Go 静态检查与测试、前端类型检查
check:
	go vet ./...
	go test ./...
	cd web && npm run check

clean:
	rm -rf dist internal/web/dist/assets internal/web/dist/index.html
