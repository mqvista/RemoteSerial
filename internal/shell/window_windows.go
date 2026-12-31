//go:build windows

package shell

import (
	"fmt"
	"math"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"
	"unsafe"

	"github.com/jchv/go-webview2/pkg/edge"
	"golang.org/x/sys/windows"

	"rsagent/internal/deploy"
)

// 管理界面的窗口。不用 go-webview2 自带的窗口：它先显示窗口再创建浏览器组件，这段时间（约 1 秒）是一片白。
//
// 这里窗口一出现就由程序自己画等待画面，网页放在一个子窗口里，先停在可见范围之外；网页画好后发来 "ready"，
// 再把子窗口移进来。放在范围之外而不是隐藏，是因为隐藏的网页不绘制。
//
// 关闭窗口只是隐藏：网页换成空白页（不再占用串口与连接），浏览器组件保留一段时间，再打开时不用重新创建。

const (
	keepBrowser   = 10 * time.Minute        // 窗口关闭后浏览器组件保留多久
	readyFallback = 1500 * time.Millisecond // 网页载入后没有发来 ready（如服务仍是旧版本）时，过多久照样显示

	timerSplash = 1
	timerReady  = 2
	timerIdle   = 3

	blankPage     = "about:blank"
	windowClass   = "rsagent"
	webHostClass  = "rsagent-web"
	wsClipChild   = 0x02000000
	wsOverlapped  = 0x00CF0000
	wsChildWindow = 0x40000000 | 0x10000000 | wsClipChild // WS_CHILD | WS_VISIBLE
)

var (
	gdi32                      = windows.NewLazySystemDLL("gdi32.dll")
	procRegisterClassExW       = user32.NewProc("RegisterClassExW")
	procRegisterWindowMessageW = user32.NewProc("RegisterWindowMessageW")
	procDefWindowProcW         = user32.NewProc("DefWindowProcW")
	procGetMessageW            = user32.NewProc("GetMessageW")
	procTranslateMessage       = user32.NewProc("TranslateMessage")
	procDispatchMessageW       = user32.NewProc("DispatchMessageW")
	procPostMessageW           = user32.NewProc("PostMessageW")
	procPostQuitMessage        = user32.NewProc("PostQuitMessage")
	procGetClientRect          = user32.NewProc("GetClientRect")
	procSetWindowPos           = user32.NewProc("SetWindowPos")
	procUpdateWindow           = user32.NewProc("UpdateWindow")
	procSetFocus               = user32.NewProc("SetFocus")
	procGetForegroundWindow    = user32.NewProc("GetForegroundWindow")
	procSetTimer               = user32.NewProc("SetTimer")
	procKillTimer              = user32.NewProc("KillTimer")
	procInvalidateRect         = user32.NewProc("InvalidateRect")
	procBeginPaint             = user32.NewProc("BeginPaint")
	procEndPaint               = user32.NewProc("EndPaint")
	procFillRect               = user32.NewProc("FillRect")
	procDrawIconEx             = user32.NewProc("DrawIconEx")
	procDestroyIcon            = user32.NewProc("DestroyIcon")
	procLoadCursorW            = user32.NewProc("LoadCursorW")
	procCreateCompatibleDC     = gdi32.NewProc("CreateCompatibleDC")
	procCreateCompatibleBitmap = gdi32.NewProc("CreateCompatibleBitmap")
	procSelectObject           = gdi32.NewProc("SelectObject")
	procDeleteObject           = gdi32.NewProc("DeleteObject")
	procDeleteDC               = gdi32.NewProc("DeleteDC")
	procCreateSolidBrush       = gdi32.NewProc("CreateSolidBrush")
	procBitBlt                 = gdi32.NewProc("BitBlt")
)

type rect struct{ left, top, right, bottom int32 }

type wndClassEx struct {
	size, style            uint32
	wndProc                uintptr
	clsExtra, wndExtra     int32
	instance, icon, cursor uintptr
	background             uintptr
	menuName, className    *uint16
	iconSm                 uintptr
}

type paintStruct struct {
	hdc         uintptr
	erase       int32
	paint       rect
	restore     int32
	incUpdate   int32
	rgbReserved [32]byte
}

type message struct {
	hwnd           uintptr
	message        uint32
	wParam, lParam uintptr
	time           uint32
	x, y           int32
	private        uint32
}

// window 的字段只在窗口线程上读写。
type window struct {
	s        *Shell
	url      string
	hwnd     uintptr
	host     uintptr // 放网页的子窗口
	chromium *edge.Chromium
	logo     uintptr
	logoSize int
	since    time.Time // 等待画面从何时开始
	load     uintptr   // 第几次载入，用来认出过时的 msgCoreReady
	embedded bool      // 浏览器组件已创建
	loading  bool      // 正在显示等待画面
	quitting bool
}

// 发给窗口的消息，编号由系统按名称分配。不用 WM_APP 起的固定编号：别的程序也常用它们，广播时会送到这里，窗口就自己弹出来。
var (
	msgOpen      uintptr // 打开或前置
	msgQuit      uintptr
	msgCoreReady uintptr // core 已开始监听；wParam 是第几次载入
)

func registerMessage(name string) uintptr {
	n, _ := windows.UTF16PtrFromString(name)
	id, _, _ := procRegisterWindowMessageW.Call(uintptr(unsafe.Pointer(n)))
	return id
}

var (
	current       *window // 同一时刻只有一个
	registerClass = sync.OnceFunc(func() {
		msgOpen, msgQuit, msgCoreReady = registerMessage("rsagent.open"), registerMessage("rsagent.quit"), registerMessage("rsagent.coreReady")
		var inst windows.Handle
		_ = windows.GetModuleHandleEx(0, nil, &inst)
		const idcArrow = 32512
		cursor, _, _ := procLoadCursorW.Call(0, idcArrow)
		big, small := loadIcon(iconSize(0, iconBig)), loadIcon(iconSize(0, iconSmall))
		for name, proc := range map[string]uintptr{windowClass: windows.NewCallback(windowProc), webHostClass: procDefWindowProcW.Addr()} {
			n, _ := windows.UTF16PtrFromString(name)
			wc := wndClassEx{wndProc: proc, instance: uintptr(inst), cursor: cursor, className: n}
			wc.size = uint32(unsafe.Sizeof(wc))
			if name == windowClass {
				// 任务栏向窗口要图标而窗口没有及时回应时（如刚从睡眠中恢复）改用这里的；没有的话显示成系统的灰色通用图标
				wc.icon, wc.iconSm = big, small
			}
			_, _, _ = procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
		}
	})
)

func createWindow(class, title string, style, x, y, w, h, parent uintptr) uintptr {
	c, _ := windows.UTF16PtrFromString(class)
	t, _ := windows.UTF16PtrFromString(title)
	hwnd, _, _ := procCreateWindowExW.Call(0, uintptr(unsafe.Pointer(c)), uintptr(unsafe.Pointer(t)), style, x, y, w, h, parent, 0, 0, 0)
	return hwnd
}

// runWindow 创建并显示窗口，在它销毁之前一直处理消息。返回 false 表示浏览器组件无法创建。
func (s *Shell) runWindow(url string) bool {
	registerClass()
	const smCXScreen, smCYScreen = 0, 1
	sw, _, _ := procGetSystemMetrics.Call(smCXScreen)
	sh, _, _ := procGetSystemMetrics.Call(smCYScreen)
	// 声明 DPI 感知后尺寸按物理像素计，换算后与 100% 缩放下观感一致
	width, height := min(uintptr(scaled(1100)), sw), min(uintptr(scaled(720)), sh)

	w := &window{s: s, url: url}
	current = w
	defer func() { current = nil }()
	w.hwnd = createWindow(windowClass, appName, wsOverlapped|wsClipChild, (sw-width)/2, (sh-height)/2, width, height, 0)
	if w.hwnd == 0 {
		s.o.Log.Error("cannot create the window")
		return false
	}
	s.mu.Lock()
	s.hwnd = w.hwnd
	select {
	case <-s.openCh: // 窗口创建期间又点了一次（如双击图标），不留到关闭之后再弹出来
	default:
	}
	s.mu.Unlock()
	defer func() {
		if w.logo != 0 {
			_, _, _ = procDestroyIcon.Call(w.logo)
		}
	}()
	select {
	case <-s.quitCh: // Quit 时还没有窗口，消息没有发到
		w.destroy()
		return true
	default:
	}
	setWindowIcon(w.hwnd)
	w.host = createWindow(webHostClass, "", wsChildWindow, 0, 0, 0, 0, w.hwnd)
	w.splash()
	_, _, _ = procShowWindow.Call(w.hwnd, windows.SW_SHOWNORMAL)
	_, _, _ = procUpdateWindow.Call(w.hwnd)
	bringToFront(w.hwnd)

	if err := w.embed(); err != nil {
		if w.quitting {
			return true
		}
		s.o.Log.Error("cannot create the WebView2 window, the WebView2 runtime may be missing; using the system browser instead", "err", err)
		w.destroy()
		return false
	}
	if visible, _, _ := procIsWindowVisible.Call(w.hwnd); visible != 0 {
		w.open()
	} else {
		w.park() // 还没准备好就关了
	}

	var m message
	for {
		r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			return true
		}
		_, _, _ = procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		_, _, _ = procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
}

// embed 创建浏览器组件。期间它自己处理窗口消息，等待画面照常活动。
func (w *window) embed() (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("%v", r)
		}
	}()
	c := edge.NewChromium()
	c.DataPath = filepath.Join(os.Getenv("LOCALAPPDATA"), "RemoteSerial", "webview2")
	_ = os.MkdirAll(c.DataPath, 0o755)
	c.SetPermission(edge.CoreWebView2PermissionKindClipboardRead, edge.CoreWebView2PermissionStateAllow)
	c.MessageCallback = func(m string) {
		switch m {
		case "ready":
			w.reveal()
		case "download-driver": // 网页自己打开的窗口仍是 WebView2，不是使用者的浏览器
			openBrowser(deploy.DriverURL(deploy.ActionUSBIPInstall))
		case "download-usbipd":
			openBrowser(deploy.DriverURL(deploy.ActionUSBIPDInstall))
		}
	}
	c.NavigationCompletedCallback = func(*edge.ICoreWebView2, *edge.ICoreWebView2NavigationCompletedEventArgs) {
		if w.loading {
			_, _, _ = procSetTimer.Call(w.hwnd, timerReady, uintptr(readyFallback.Milliseconds()), 0)
		}
	}
	if !c.Embed(w.host) {
		return fmt.Errorf("WebView2 is not available")
	}
	if st, _ := c.GetSettings(); st != nil {
		_ = st.PutAreDefaultContextMenusEnabled(false)
		_ = st.PutAreDevToolsEnabled(false)
		_ = st.PutIsStatusBarEnabled(false) // 鼠标停在链接上时左下角的网址
	}
	w.chromium, w.embedded = c, true
	w.layout()
	return nil
}

// open 载入管理界面。core 可能与窗口同时启动，端口还没有监听就打开，看到的是 WebView2 自带的错误页。
func (w *window) open() {
	w.load++
	hwnd, load, addr := w.hwnd, w.load, w.s.o.Listen
	go func() {
		for !listening(addr) {
			select {
			case <-w.s.quitCh:
				return
			case <-time.After(50 * time.Millisecond):
			}
		}
		_, _, _ = procPostMessageW.Call(hwnd, msgCoreReady, load, 0)
	}()
}

// splash 开始显示等待画面。
func (w *window) splash() {
	w.loading, w.since = true, time.Now()
	w.layout()
	_, _, _ = procSetTimer.Call(w.hwnd, timerSplash, 15, 0)
	_, _, _ = procInvalidateRect.Call(w.hwnd, 0, 0)
}

// reveal 网页已画好，换掉等待画面。
func (w *window) reveal() {
	if !w.loading {
		return
	}
	w.loading = false
	_, _, _ = procKillTimer.Call(w.hwnd, timerSplash)
	_, _, _ = procKillTimer.Call(w.hwnd, timerReady)
	w.layout()
	if fg, _, _ := procGetForegroundWindow.Call(); fg == w.hwnd {
		w.chromium.Focus()
	}
}

// park 窗口关闭后关掉网页，保留浏览器组件。
func (w *window) park() {
	w.load++
	_, _, _ = procKillTimer.Call(w.hwnd, timerSplash)
	_, _, _ = procKillTimer.Call(w.hwnd, timerReady)
	w.loading = false
	w.chromium.Navigate(blankPage)
	_, _, _ = procSetTimer.Call(w.hwnd, timerIdle, uintptr(keepBrowser.Milliseconds()), 0)
}

func (w *window) destroy() {
	w.s.mu.Lock()
	w.s.hwnd = 0
	w.s.mu.Unlock()
	_, _, _ = procDestroyWindow.Call(w.hwnd)
}

// layout 子窗口与窗口同样大小；等待时停在右边界之外。
func (w *window) layout() {
	const noZOrder, noActivate = 0x0004, 0x0010
	var r rect
	_, _, _ = procGetClientRect.Call(w.hwnd, uintptr(unsafe.Pointer(&r)))
	if r.right == 0 || r.bottom == 0 { // 最小化
		return
	}
	x := uintptr(0)
	if w.loading {
		x = uintptr(r.right)
	}
	_, _, _ = procSetWindowPos.Call(w.host, 0, x, 0, uintptr(r.right), uintptr(r.bottom), noZOrder|noActivate)
	if w.embedded {
		w.chromium.Resize()
		_ = w.chromium.NotifyParentWindowPositionChanged()
	}
}

func windowProc(hwnd, msg, wp, lp uintptr) uintptr {
	const (
		wmDestroy       = 0x0002
		wmMove          = 0x0003
		wmSize          = 0x0005
		wmActivate      = 0x0006
		wmPaint         = 0x000F
		wmClose         = 0x0010
		wmEraseBkgnd    = 0x0014
		wmNCLButtonDown = 0x00A1
		wmTimer         = 0x0113
		wmDPIChanged    = 0x02E0
		wmMoving        = 0x0216
	)
	w := current
	if w == nil || w.hwnd != hwnd {
		r, _, _ := procDefWindowProcW.Call(hwnd, msg, wp, lp)
		return r
	}
	switch msg {
	case msgOpen:
		if visible, _, _ := procIsWindowVisible.Call(hwnd); visible == 0 {
			_, _, _ = procKillTimer.Call(hwnd, timerIdle)
			w.splash()
			if w.embedded {
				w.open()
			}
		}
		bringToFront(hwnd)
		return 0
	case msgCoreReady:
		if wp == w.load {
			w.chromium.Navigate(w.url)
		}
		return 0
	case wmClose:
		_, _, _ = procShowWindow.Call(hwnd, windows.SW_HIDE)
		if w.embedded {
			w.park()
		}
		return 0
	case msgQuit:
		w.quitting = true
		w.destroy()
		return 0
	case wmDestroy:
		_, _, _ = procPostQuitMessage.Call(0)
		return 0
	case wmTimer:
		switch wp {
		case timerSplash:
			_, _, _ = procInvalidateRect.Call(hwnd, 0, 0)
		case timerReady:
			w.reveal()
		case timerIdle:
			w.destroy()
		}
		return 0
	case wmEraseBkgnd:
		return 1
	case wmPaint:
		w.paint()
		return 0
	case wmSize:
		w.layout()
		return 0
	case wmDPIChanged:
		setWindowIcon(hwnd)
	case wmMove, wmMoving:
		if w.embedded {
			_ = w.chromium.NotifyParentWindowPositionChanged()
		}
	case wmActivate:
		if wp&0xFFFF != 0 && w.embedded && !w.loading {
			w.chromium.Focus()
		}
		return 0
	case wmNCLButtonDown: // 按标题栏时让网页失去焦点，收起其中打开的列表
		_, _, _ = procSetFocus.Call(hwnd)
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, msg, wp, lp)
	return r
}

// barAt 返回等待画面里滑块在 0 到 1 之间的两端，每 1.2 秒从左到右一次，两头超出的部分不画。
func barAt(t time.Duration) (from, to float64) {
	const period, length = 1200 * time.Millisecond, 0.4
	p := float64(t%period) / float64(period)
	p = (1 - math.Cos(math.Pi*p)) / 2 // 两头慢，中间快
	from = p*(1+length) - length
	return max(from, 0), min(from+length, 1)
}

// paint 画等待画面：标志与滑动的进度条。先画在内存里再整块贴上，不闪。
func (w *window) paint() {
	const (
		srcCopy  = 0x00CC0020
		diNormal = 0x0003
		white    = 0xFFFFFF
		track    = 0xEBE6E4 // #e4e6eb，GDI 的颜色是 BGR
		green    = 0x58A018 // #18a058
	)
	var ps paintStruct
	dc, _, _ := procBeginPaint.Call(w.hwnd, uintptr(unsafe.Pointer(&ps)))
	if dc == 0 {
		return
	}
	defer procEndPaint.Call(w.hwnd, uintptr(unsafe.Pointer(&ps)))
	var r rect
	_, _, _ = procGetClientRect.Call(w.hwnd, uintptr(unsafe.Pointer(&r)))
	if r.right == 0 || r.bottom == 0 {
		return
	}
	mem, _, _ := procCreateCompatibleDC.Call(dc)
	bmp, _, _ := procCreateCompatibleBitmap.Call(dc, uintptr(r.right), uintptr(r.bottom))
	old, _, _ := procSelectObject.Call(mem, bmp)
	defer func() {
		_, _, _ = procSelectObject.Call(mem, old)
		_, _, _ = procDeleteObject.Call(bmp)
		_, _, _ = procDeleteDC.Call(mem)
	}()
	fill := func(a rect, color uintptr) {
		b, _, _ := procCreateSolidBrush.Call(color)
		_, _, _ = procFillRect.Call(mem, uintptr(unsafe.Pointer(&a)), b)
		_, _, _ = procDeleteObject.Call(b)
	}
	fill(r, white)
	if w.loading {
		dpi := 96
		if procGetDpiForWindow.Find() == nil {
			if v, _, _ := procGetDpiForWindow.Call(w.hwnd); v != 0 {
				dpi = int(v)
			}
		}
		px := func(v int) int32 { return int32(v * dpi / 96) }
		size, gap, barW, barH := px(64), px(28), px(120), px(3)
		top := (r.bottom - size - gap - barH) / 2
		if w.logoSize != int(size) {
			if w.logo != 0 {
				_, _, _ = procDestroyIcon.Call(w.logo)
			}
			w.logo, w.logoSize = loadIcon(int(size)), int(size)
		}
		_, _, _ = procDrawIconEx.Call(mem, uintptr((r.right-size)/2), uintptr(top), w.logo, uintptr(size), uintptr(size), 0, 0, diNormal)
		x, y := (r.right-barW)/2, top+size+gap
		fill(rect{x, y, x + barW, y + barH}, track)
		from, to := barAt(time.Since(w.since))
		fill(rect{x + int32(from*float64(barW)), y, x + int32(to*float64(barW)), y + barH}, green)
	}
	_, _, _ = procBitBlt.Call(dc, 0, 0, uintptr(r.right), uintptr(r.bottom), mem, 0, 0, srcCopy)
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
