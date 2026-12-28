//go:build darwin

// Package shell 是远端本机的桌面壳：菜单栏图标加 WebKit 窗口，窗口里加载本机管理界面。
//
// 线程模型：AppKit 只能在主线程使用。systray.Run 在主线程跑 [NSApp run]，
// 窗口由 window_darwin.m 通过 dispatch 到主队列创建和显示，所以 Open 可从任意 goroutine 调用。
// 关闭窗口只是回到菜单栏，菜单"退出"或 Cmd+Q 才结束进程。
package shell

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Cocoa -framework WebKit
#include <stdlib.h>
#include <pthread.h>
#include "window_darwin.h"
*/
import "C"

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unsafe"

	"fyne.io/systray"

	"rsagent/internal/deploy"
	"rsagent/internal/i18n"
	"rsagent/internal/msg"
)

//go:embed icon_tray.png
var iconTray []byte

// Options 是壳层参数。
type Options struct {
	Listen     string // core 的本机监听地址
	DataDir    string
	Log        *slog.Logger
	Background bool // 启动时不弹出窗口
}

// Shell 是菜单栏图标加窗口的组合。
type Shell struct {
	o        Options
	baseURL  string
	quitCh   chan struct{}
	quitOnce sync.Once
	ready    chan struct{}

	mu          sync.Mutex
	statusTitle string
	items       *trayItems
	poke        chan struct{} // 语言变化后立即刷新状态行
}

type trayItems struct {
	open, status, browser, data, quit *systray.MenuItem
}

// current 供 Objective-C 回调（Cmd+Q）找到壳层。
var current struct {
	sync.Mutex
	s *Shell
}

// New 创建壳层，不启动。
func New(o Options) *Shell {
	if o.Log == nil {
		o.Log = slog.Default()
	}
	return &Shell{
		o:       o,
		baseURL: "http://" + o.Listen + "/",
		quitCh:  make(chan struct{}),
		ready:   make(chan struct{}),
		poke:    make(chan struct{}, 1),
	}
}

// Open 打开或前置管理窗口，可从任意 goroutine 调用。
func (s *Shell) Open() {
	select {
	case <-s.quitCh:
		return
	default:
	}
	u := C.CString(s.baseURL)
	defer C.free(unsafe.Pointer(u))
	C.rsShowWindow(u)
}

// Visible 在这里不知道窗口是不是开着，重启后按原来的启动参数。
func (*Shell) Visible() (visible, known bool) { return false, false }

// Quit 关闭窗口与菜单栏图标并让 Run 返回。
func (s *Shell) Quit() {
	s.quitOnce.Do(func() {
		close(s.quitCh)
		go func() {
			// 事件循环起来之前调用 systray.Quit 无效，等它就绪再停。
			<-s.ready
			systray.Quit()
		}()
	})
}

// nativeDeployActions 是允许页面经由本机窗口执行的动作：都需要管理员授权，
// 而服务模式下的 core 是后台守护进程，弹不出授权框。
var nativeDeployActions = map[string]bool{
	deploy.ActionServiceInstall: true, deploy.ActionServiceRemove: true,
	deploy.ActionServiceStart: true, deploy.ActionServiceStop: true, deploy.ActionServiceRestart: true,
}

// 卸载不是 deploy 的动作：没有命令行与 HTTP 接口，只有这台 Mac 的窗口能发起。
const (
	uninstallAction     = "uninstall"
	uninstallDataAction = "uninstall-data" // 连同设置与登录状态
)

//export goShellDeploy
func goShellDeploy(id C.int, action *C.char) {
	a := C.GoString(action)
	current.Lock()
	s := current.s
	current.Unlock()
	go func() {
		res := deploy.Result{Action: a, Time: time.Now()}
		uninstall := a == uninstallAction || a == uninstallDataAction
		if s == nil || !uninstall && !nativeDeployActions[a] {
			res.Problem = msg.ProblemOf(msg.RequestUnknownAction())
		} else {
			exe, _ := os.Executable()
			if p, err := filepath.EvalSymlinks(exe); err == nil {
				exe = p
			}
			o := deploy.Options{ExePath: exe, DataDir: s.o.DataDir, Listen: s.o.Listen, Log: s.o.Log}
			if uninstall {
				err := deploy.Uninstall(o, a == uninstallDataAction)
				res.OK, res.Problem = err == nil, msg.ProblemOf(err)
				if err == nil {
					s.Quit()
					return
				}
			} else {
				res = deploy.Execute(o, a)
			}
		}
		data, _ := json.Marshal(res)
		cs := C.CString(string(data))
		defer C.free(unsafe.Pointer(cs))
		C.rsDeployDone(id, cs)
	}()
}

//export goShellQuit
func goShellQuit() {
	current.Lock()
	s := current.s
	current.Unlock()
	if s != nil {
		s.Quit()
	}
}

// Run 必须在主 goroutine 调用（systray 的 init 已把它锁在主线程），阻塞到退出。
func (s *Shell) Run(ctx context.Context) error {
	if C.pthread_main_np() == 0 {
		return errors.New("the desktop shell must run on the main thread")
	}
	current.Lock()
	current.s = s
	current.Unlock()
	setNativeLabels()
	i18n.OnChange(func(i18n.Lang) {
		setNativeLabels()
		s.applyTrayLabels()
	})

	go func() {
		select {
		case <-ctx.Done():
			s.Quit()
		case <-s.quitCh:
		}
	}()
	systray.Run(s.onReady, nil)
	return nil
}

func (s *Shell) onReady() {
	systray.SetTemplateIcon(iconTray, iconTray)
	// 左键打开窗口，右键或按住 Control 点击显示菜单。systray 把右键按下也当作左键报来，在这里分开
	systray.SetOnTapped(func() {
		if C.rsShowMenuIfSecondaryClick() == 0 {
			s.Open()
		}
	})
	it := &trayItems{}
	it.open = systray.AddMenuItem("", "")
	it.status = systray.AddMenuItem("", "")
	it.status.Disable()
	systray.AddSeparator()
	it.browser = systray.AddMenuItem("", "")
	it.data = systray.AddMenuItem("", "")
	systray.AddSeparator()
	it.quit = systray.AddMenuItem("", "")
	s.mu.Lock()
	s.items = it
	s.mu.Unlock()
	s.applyTrayLabels()
	mOpen, mStatus, mBrowser, mData, mQuit := it.open, it.status, it.browser, it.data, it.quit
	close(s.ready)

	u := C.CString(s.baseURL)
	C.rsInstallReopenHandler(u)
	C.free(unsafe.Pointer(u))

	if !s.o.Background {
		s.Open()
	}
	go func() {
		for {
			select {
			case <-mOpen.ClickedCh:
				s.Open()
			case <-mBrowser.ClickedCh:
				_ = exec.Command("open", s.baseURL).Start()
			case <-mData.ClickedCh:
				_ = exec.Command("open", s.o.DataDir).Start()
			case <-mQuit.ClickedCh:
				s.Quit()
				return
			case <-s.quitCh:
				return
			}
		}
	}()
	go s.statusLoop(mStatus)
}

// applyTrayLabels 按当前语言设置菜单文字。
func (s *Shell) applyTrayLabels() {
	s.mu.Lock()
	it := s.items
	s.statusTitle = ""
	s.mu.Unlock()
	if it == nil {
		return
	}
	systray.SetTooltip(appName)
	it.open.SetTitle(i18n.T(msg.TrayOpen()))
	it.open.SetTooltip(i18n.T(msg.TrayOpen()))
	it.status.SetTitle(i18n.T(msg.TrayLoading()))
	it.browser.SetTitle(i18n.T(msg.TrayBrowser()))
	it.browser.SetTooltip(i18n.T(msg.TrayBrowser()))
	it.data.SetTitle(i18n.T(msg.TrayDataDir()))
	it.quit.SetTitle(i18n.T(msg.TrayQuit()))
	it.quit.SetTooltip(i18n.T(msg.TrayQuitTip()))
	select {
	case s.poke <- struct{}{}:
	default:
	}
}

// setNativeLabels 把窗口标题与应用菜单的文字交给 Objective-C 侧，按顺序用 \x1f 分隔。
func setNativeLabels() {
	labels := []string{
		appName,
		i18n.T(msg.MenuHide()), i18n.T(msg.MenuQuit()),
		i18n.T(msg.MenuEdit()), i18n.T(msg.MenuUndo()), i18n.T(msg.MenuRedo()), i18n.T(msg.MenuCut()), i18n.T(msg.MenuCopy()), i18n.T(msg.MenuPaste()), i18n.T(msg.MenuSelectAll()),
		i18n.T(msg.MenuView()), i18n.T(msg.MenuReload()),
		i18n.T(msg.MenuWindow()), i18n.T(msg.MenuMinimize()), i18n.T(msg.MenuClose()),
		i18n.T(msg.MenuOk()), i18n.T(msg.UiCancel()),
	}
	cs := C.CString(strings.Join(labels, "\x1f"))
	defer C.free(unsafe.Pointer(cs))
	C.rsSetLabels(cs)
}

func (s *Shell) statusLoop(item *systray.MenuItem) {
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for {
		title := statusTitle(s.baseURL)
		s.mu.Lock()
		changed := title != s.statusTitle
		s.statusTitle = title
		s.mu.Unlock()
		if changed {
			item.SetTitle(title)
		}
		select {
		case <-s.quitCh:
			return
		case <-tick.C:
		case <-s.poke:
		}
	}
}
