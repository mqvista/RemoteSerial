//go:build windows

// Package shell 是远端本机的桌面壳：托盘图标加 webview 窗口，窗口里加载本机管理界面。
//
// 线程模型：webview 窗口必须在创建它的线程上跑消息循环，所以 Run 占用调用它的
// goroutine 并锁定 OS 线程；托盘在另一条锁定的线程上跑自己的消息循环。
// 关闭窗口只是回到托盘，托盘菜单"退出"才结束进程。
package shell

import (
	"context"
	_ "embed"
	"encoding/binary"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"sync"
	"time"
	"unsafe"

	"fyne.io/systray"
	webview2 "github.com/jchv/go-webview2"
	"github.com/jchv/go-webview2/pkg/edge"
	"golang.org/x/sys/windows"

	"rsagent/internal/i18n"
	"rsagent/internal/msg"
)

//go:embed icon.ico
var iconICO []byte

// 托盘图标是两倍大小的专用图，原因见 tools/mkicon。
//
//go:embed icon_tray.ico
var iconTrayICO []byte

// Options 是壳层参数。
type Options struct {
	Listen     string // core 的本机监听地址
	DataDir    string
	Log        *slog.Logger
	Background bool // 启动时不弹出窗口
}

// Shell 是托盘加窗口的组合。
type Shell struct {
	o        Options
	openCh   chan struct{}
	quitCh   chan struct{}
	quitOnce sync.Once

	mu          sync.Mutex
	wv          webview2.WebView
	noWebView2  bool
	statusTitle string
	items       *trayItems
	poke        chan struct{} // 语言变化后立即刷新状态行
}

type trayItems struct {
	open, status, browser, data, quit *systray.MenuItem
}

// New 创建壳层，不启动。
func New(o Options) *Shell {
	if o.Log == nil {
		o.Log = slog.Default()
	}
	return &Shell{o: o, openCh: make(chan struct{}, 1), quitCh: make(chan struct{}), poke: make(chan struct{}, 1)}
}

// Open 打开或前置管理窗口，可从任意 goroutine 调用。
func (s *Shell) Open() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.wv != nil {
		hwnd := uintptr(s.wv.Window())
		// 刚关闭的窗口先隐藏，过一会儿才销毁，这期间 wv 仍在；按没有窗口处理，否则这次点击会丢。
		// 最小化的窗口仍算可见
		if visible, _, _ := procIsWindowVisible.Call(hwnd); visible != 0 {
			bringToFront(hwnd)
			return
		}
	}
	select {
	case s.openCh <- struct{}{}:
	default:
	}
}

// Visible 返回窗口是不是开着，更新后的重启据此决定要不要再打开它。
func (s *Shell) Visible() (visible, known bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.wv == nil {
		return false, true
	}
	v, _, _ := procIsWindowVisible.Call(uintptr(s.wv.Window()))
	return v != 0, true
}

// Quit 关闭窗口与托盘并让 Run 返回。
func (s *Shell) Quit() {
	s.quitOnce.Do(func() {
		close(s.quitCh)
		s.mu.Lock()
		wv := s.wv
		s.mu.Unlock()
		if wv != nil {
			wv.Destroy()
		}
	})
}

// Run 必须在主 goroutine 调用，阻塞到退出。
func (s *Shell) Run(ctx context.Context) error {
	runtime.LockOSThread()
	enableDPIAwareness()
	useUpHiddenStart()
	baseURL := "http://" + s.o.Listen + "/"
	i18n.OnChange(func(i18n.Lang) {
		s.applyTrayLabels()
	})
	go s.runTray(baseURL)
	if !s.o.Background {
		s.Open()
	}
	for {
		select {
		case <-ctx.Done():
			s.Quit()
			systray.Quit()
			return nil
		case <-s.quitCh:
			systray.Quit()
			return nil
		case <-s.openCh:
			s.showWindow(baseURL)
		}
	}
}

// startingPage 在 core 开始监听之前显示。通常一闪而过，所以文字迟一点才出现。
const startingPage = `<!doctype html><meta charset="utf-8"><style>
body{margin:0;height:100vh;display:grid;place-items:center;background:#fff;color:#6b7280;font:14px "Segoe UI","Microsoft YaHei UI",sans-serif}
p{animation:a 0s .6s both}@keyframes a{from{visibility:hidden}to{visibility:visible}}
</style><p>%s</p>`

// hideLinkAddress 关掉鼠标停在链接上时左下角弹出的网址。go-webview2 没有给出这个设置，只能从它的内部
// 取出浏览器对象；库改了结构就取不到，那时网址照旧显示，不影响使用。
func hideLinkAddress(wv webview2.WebView) {
	v := reflect.ValueOf(wv)
	if v.Kind() != reflect.Pointer || v.Elem().Kind() != reflect.Struct {
		return
	}
	b := v.Elem().FieldByName("browser")
	if !b.IsValid() || b.Kind() != reflect.Interface || b.Elem().Type() != reflect.TypeFor[*edge.Chromium]() {
		return
	}
	if settings, err := (*edge.Chromium)(b.Elem().UnsafePointer()).GetSettings(); err == nil {
		_ = settings.PutIsStatusBarEnabled(false)
	}
}

// listening 查看本机端口有没有人监听。Windows 会反复重试被拒绝的连接，不设短的期限要等约两秒。
func listening(addr string) bool {
	c, err := net.DialTimeout("tcp", addr, 250*time.Millisecond)
	if err != nil {
		return false
	}
	_ = c.Close()
	return true
}

func (s *Shell) showWindow(url string) {
	s.mu.Lock()
	noWV := s.noWebView2
	s.mu.Unlock()
	if noWV {
		openBrowser(url)
		return
	}

	dataPath := filepath.Join(os.Getenv("LOCALAPPDATA"), "RemoteSerial", "webview2")
	_ = os.MkdirAll(dataPath, 0o755)

	var wv webview2.WebView
	func() {
		defer func() {
			if r := recover(); r != nil {
				s.o.Log.Error("WebView2 window creation crashed", "err", fmt.Sprint(r))
				wv = nil
			}
		}()
		wv = webview2.NewWithOptions(webview2.WebViewOptions{
			DataPath:  dataPath,
			AutoFocus: true,
			WindowOptions: webview2.WindowOptions{
				Title: appName,
				// 声明 DPI 感知后尺寸按物理像素计，换算后与 100% 缩放下观感一致
				Width:  scaled(1100),
				Height: scaled(720),
				Center: true,
			},
		})
	}()
	if wv == nil {
		s.mu.Lock()
		s.noWebView2 = true
		s.mu.Unlock()
		s.o.Log.Error("cannot create the WebView2 window, the WebView2 runtime may be missing; using the system browser instead")
		messageBox("rsagent", i18n.T(msg.TrayNoWebView()))
		openBrowser(url)
		return
	}

	s.mu.Lock()
	s.wv = wv
	select {
	case <-s.openCh: // 窗口创建期间又点了一次（如双击图标），不留到关闭之后再弹出来
	default:
	}
	s.mu.Unlock()
	setWindowIcon(uintptr(wv.Window()))
	hideLinkAddress(wv)
	// core 与窗口同时启动，端口还没有监听就打开页面，看到的是 WebView2 自带的错误页
	wv.SetHtml(fmt.Sprintf(startingPage, i18n.T(msg.TrayStarting())))
	closed := make(chan struct{})
	go func() {
		for !listening(s.o.Listen) {
			select {
			case <-closed:
				return
			case <-time.After(50 * time.Millisecond):
			}
		}
		wv.Dispatch(func() { wv.Navigate(url) })
	}()
	wv.Run()
	close(closed)
	s.mu.Lock()
	s.wv = nil
	s.mu.Unlock()
}

// ---- 托盘 ----

func (s *Shell) runTray(baseURL string) {
	runtime.LockOSThread()
	systray.Run(func() {
		systray.SetIcon(iconTrayICO)
		systray.SetOnTapped(s.Open) // 左键打开窗口；右键没有设置，默认显示菜单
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

		go func() {
			for {
				select {
				case <-mOpen.ClickedCh:
					s.Open()
				case <-mBrowser.ClickedCh:
					openBrowser(baseURL)
				case <-mData.ClickedCh:
					_ = exec.Command("explorer.exe", s.o.DataDir).Start()
				case <-mQuit.ClickedCh:
					s.Quit()
					return
				case <-s.quitCh:
					return
				}
			}
		}()
		go s.statusLoop(baseURL, mStatus)
	}, func() {})
}

// applyTrayLabels 按当前语言设置托盘菜单文字。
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

func (s *Shell) statusLoop(baseURL string, item *systray.MenuItem) {
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for {
		title := statusTitle(baseURL)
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

// ---- Win32 小工具 ----

var (
	user32                  = windows.NewLazySystemDLL("user32.dll")
	procCreateIconFromResEx = user32.NewProc("CreateIconFromResourceEx")
	procSendMessageW        = user32.NewProc("SendMessageW")
	procSetForegroundWindow = user32.NewProc("SetForegroundWindow")
	procShowWindow          = user32.NewProc("ShowWindow")
	procCreateWindowExW     = user32.NewProc("CreateWindowExW")
	procDestroyWindow       = user32.NewProc("DestroyWindow")
	procIsIconic            = user32.NewProc("IsIconic")
	procIsWindowVisible     = user32.NewProc("IsWindowVisible")
)

// useUpHiddenStart 处理由别的程序以隐藏方式启动的情形（旧版本更新后的重启就是）：Windows 会用启动参数盖过
// 进程第一次显示窗口的调用，主窗口因此看不见，其中的网页也不绘制。先用一个临时窗口把这一次用掉。
func useUpHiddenStart() {
	var si windows.StartupInfo
	if windows.GetStartupInfo(&si) != nil || si.Flags&windows.STARTF_USESHOWWINDOW == 0 || si.ShowWindow != windows.SW_HIDE {
		return
	}
	const overlappedWindow, toolWindow, offScreen = 0x00CF0000, 0x00000080, ^uintptr(31999) // -32000
	class, _ := windows.UTF16PtrFromString("STATIC")
	hwnd, _, _ := procCreateWindowExW.Call(toolWindow, uintptr(unsafe.Pointer(class)), 0, overlappedWindow, offScreen, offScreen, 1, 1, 0, 0, 0, 0)
	if hwnd == 0 {
		return
	}
	_, _, _ = procShowWindow.Call(hwnd, windows.SW_SHOWNORMAL)
	_, _, _ = procDestroyWindow.Call(hwnd)
}

func openBrowser(url string) {
	verb, _ := windows.UTF16PtrFromString("open")
	target, _ := windows.UTF16PtrFromString(url)
	_ = windows.ShellExecute(0, verb, target, nil, nil, windows.SW_SHOWNORMAL)
}

func messageBox(title, text string) {
	t, _ := windows.UTF16PtrFromString(title)
	b, _ := windows.UTF16PtrFromString(text)
	_, _ = windows.MessageBox(0, b, t, windows.MB_OK|windows.MB_ICONWARNING)
}

func bringToFront(hwnd uintptr) {
	const swShow, swRestore = 5, 9
	cmd := uintptr(swShow)
	if min, _, _ := procIsIconic.Call(hwnd); min != 0 {
		cmd = swRestore // 只在最小化时还原，否则会把最大化的窗口缩小
	}
	_, _, _ = procShowWindow.Call(hwnd, cmd)
	_, _, _ = procSetForegroundWindow.Call(hwnd)
}

// setWindowIcon 按窗口所在显示器的缩放比例，从嵌入的 ICO 里取大小合适的图设为窗口图标。
func setWindowIcon(hwnd uintptr) {
	const (
		wmSetIcon = 0x0080
		iconSmall = 0
		iconBig   = 1
		smCXIcon  = 11
		smCXSmall = 49
		lrDefault = 0x00000000
		verNT     = 0x00030000
	)
	for _, e := range []struct {
		metric uintptr
		base   int // 100% 缩放时的边长
		which  uintptr
	}{{smCXIcon, 32, iconBig}, {smCXSmall, 16, iconSmall}} {
		size := metricForWindow(hwnd, e.metric, e.base)
		img := icoEntry(iconICO, size)
		if len(img) == 0 {
			continue
		}
		h, _, _ := procCreateIconFromResEx.Call(
			uintptr(unsafe.Pointer(&img[0])), uintptr(len(img)), 1, verNT,
			uintptr(size), uintptr(size), lrDefault,
		)
		if h != 0 {
			_, _, _ = procSendMessageW.Call(hwnd, wmSetIcon, e.which, h)
		}
	}
}

// icoEntry 从 ICO 容器里取出边长不小于 size 的最小一档（PNG 或 DIB）；都不够大时取最大的。
func icoEntry(ico []byte, size int) []byte {
	if len(ico) < 6 {
		return nil
	}
	var best []byte
	bestW := 0
	for i := 0; i < int(binary.LittleEndian.Uint16(ico[4:6])); i++ {
		off := 6 + 16*i
		if off+16 > len(ico) {
			break
		}
		w := int(ico[off])
		if w == 0 {
			w = 256
		}
		length := int(binary.LittleEndian.Uint32(ico[off+8 : off+12]))
		start := int(binary.LittleEndian.Uint32(ico[off+12 : off+16]))
		if start+length > len(ico) {
			continue
		}
		if best == nil || (w >= size && (bestW < size || w < bestW)) || (w < size && bestW < w) {
			best, bestW = ico[start:start+length], w
		}
	}
	return best
}
