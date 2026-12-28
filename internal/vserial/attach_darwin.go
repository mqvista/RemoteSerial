package vserial

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/creack/pty"
	"golang.org/x/sys/unix"

	"rsagent/internal/msg"
	"rsagent/internal/rfc2217"
)

// 没有 usbip-macos 时，用伪终端代替 USB 设备：程序打开从端，这里在主端收发。系统对伪终端拒绝 DTR、RTS 与 break，
// 其余与 USB 设备相同，仍由 device 负责连接远端。

const (
	attrPoll    = 20 * time.Millisecond  // 参数的变化没有通知，程序打开着时每隔这么久看一次
	idlePoll    = time.Second            // 没有程序打开时；打开会有通知，这只决定多久能退出
	cookedLimit = 300 * time.Millisecond // 带回显的模式最多等程序这么久，见 ptyHost.check
	outLimit    = 64 << 10               // 还没送往远端的数据上限，满了就让程序等
)

// linkDir 是放固定路径的目录，见 R-011。
func linkDir() (string, error) {
	if os.Geteuid() == 0 {
		return "/var/run/rsagent", nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".rsagent"), nil
}

// linkPort 让固定的路径指向这次的伪终端。
func linkPort(dir, name, target string) (string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	path := filepath.Join(dir, name)
	// 上次没有正常退出时会留下旧的；不是链接的不碰，由 Symlink 报错
	if st, err := os.Lstat(path); err == nil && st.Mode()&os.ModeSymlink != 0 {
		if err := os.Remove(path); err != nil {
			return "", err
		}
	}
	return path, os.Symlink(target, path)
}

// errLeave 表示不必再用伪终端。
var errLeave = errors.New("the pseudo-terminal is no longer needed")

// attachPTY 提供一次伪终端，ctx 取消或出错时返回；没有程序打开着而 leave 为真时返回 errLeave。
func (d *device) attachPTY(ctx context.Context, leave func() bool, report func(string, error)) error {
	dir, err := linkDir()
	if err != nil {
		return msg.VirtualAttachFailed().With(err)
	}
	return d.servePTY(ctx, dir, leave, report)
}

func (d *device) servePTY(ctx context.Context, dir string, leave func() bool, report func(string, error)) error {
	master, slave, err := pty.Open()
	if err != nil {
		return msg.VirtualAttachFailed().With(err)
	}
	defer master.Close()
	name := slave.Name()
	_ = slave.Close() // 自己不能开着从端，否则看不出程序有没有打开
	if os.Geteuid() == 0 {
		if err := os.Chmod(name, 0o666); err != nil {
			return msg.VirtualAttachFailed().With(err)
		}
	}
	h := &ptyHost{d: d, fd: int(master.Fd()), leave: leave}
	if err := unix.SetNonblock(h.fd, true); err != nil {
		return msg.VirtualAttachFailed().With(err)
	}
	path, err := linkPort(dir, d.o.Serial, name)
	if err != nil {
		return msg.VirtualAttachFailed().With(err)
	}
	defer func() {
		if now, err := os.Readlink(path); err == nil && now == name {
			_ = os.Remove(path)
		}
	}()
	defer context.AfterFunc(ctx, h.stop)()
	report(path, nil)
	d.o.Log.Info("virtual serial port ready", "port", path, "tty", name)

	var writer sync.WaitGroup
	writer.Go(h.deliver)
	err = h.collect()
	h.stop()
	writer.Wait() // 两边都停下才能关主端，否则描述符可能已经换了主人
	h.setOpen(false)
	if errors.Is(err, errLeave) {
		return err
	}
	if err != nil {
		return msg.VirtualRemoved().With(err)
	}
	return ctx.Err()
}

// ptyHost 是伪终端的主端。除 fd 外的字段由 device.mu 保护，只由 collect 使用的除外。
type ptyHost struct {
	d     *device
	fd    int
	leave func() bool

	stopped bool
	open    bool
	raw     bool // 可以交付数据
	uses    int  // 打开的次数，用来丢弃交给上一个程序的数据

	// 以下只由 collect 使用
	base   *unix.Termios // 程序没有改过时的设置；发现打开时已经改过则为空
	last   *unix.Termios // 上一次看到的；刚打开时为空
	cooked time.Time     // 从什么时候起处于带回显的模式
}

func (h *ptyHost) stop() {
	h.d.mu.Lock()
	h.stopped = true
	h.d.cond.Broadcast()
	h.d.mu.Unlock()
}

// setOpen 记下程序打开或关闭了串口。
func (h *ptyHost) setOpen(open bool) {
	d := h.d
	d.mu.Lock()
	defer d.mu.Unlock()
	if h.open == open {
		return
	}
	h.open, h.raw = open, false
	d.in = nil
	if open {
		h.uses++
		// 参数未知，等程序设了再送；控制线与真实的串口一样，打开就有效
		d.push(op{set: &settings{dtr: true, rts: true}})
	}
	d.touch(open)
	d.cond.Broadcast()
}

// collect 跟随程序的打开、关闭与参数，并取走它写出的数据。
func (h *ptyHost) collect() error {
	kq, err := unix.Kqueue()
	if err != nil {
		return err
	}
	defer unix.Close(kq)
	unix.CloseOnExec(kq)
	// EV_CLEAR：只在有变化时通知。打开、关闭与写入都算变化
	watch := make([]unix.Kevent_t, 1)
	unix.SetKevent(&watch[0], h.fd, unix.EVFILT_READ, unix.EV_ADD|unix.EV_CLEAR)
	if _, err := unix.Kevent(kq, watch, nil, nil); err != nil {
		return err
	}
	buf := make([]byte, 4096)
	events := make([]unix.Kevent_t, 1)
	open := false
	for {
		h.d.mu.Lock()
		stopped := h.stopped
		h.d.mu.Unlock()
		if stopped {
			return nil
		}
		p := []unix.PollFd{{Fd: int32(h.fd), Events: unix.POLLIN}}
		if _, err := unix.Poll(p, 0); err != nil && !errors.Is(err, unix.EINTR) {
			return err
		}
		ready := p[0].Revents
		// 程序写了数据就关闭时，系统让它等到数据取走，之前不会报告关闭
		if now := ready&unix.POLLHUP == 0; now != open {
			open = now
			h.setOpen(open)
			if open {
				h.base, h.last, h.cooked = nil, nil, time.Time{}
			}
		}
		if open {
			// 先看参数再取数据：取走之前，等数据送完才改参数的程序还不能改
			if err := h.check(); err != nil {
				return err
			}
			if ready&unix.POLLIN != 0 {
				n, err := unix.Read(h.fd, buf)
				if err != nil && !errors.Is(err, unix.EAGAIN) && !errors.Is(err, unix.EINTR) {
					return err
				}
				if n > 0 {
					h.send(append([]byte(nil), buf[:n]...))
				}
				continue
			}
		}
		if !open && h.leave() {
			return errLeave
		}
		wait := idlePoll
		if open {
			wait = attrPoll
		}
		ts := unix.NsecToTimespec(int64(wait))
		if _, err := unix.Kevent(kq, nil, events, &ts); err != nil && !errors.Is(err, unix.EINTR) {
			return err
		}
	}
}

// send 把数据排进队列，太多时先等。
func (h *ptyHost) send(data []byte) {
	d := h.d
	d.mu.Lock()
	defer d.mu.Unlock()
	d.push(op{data: data})
	for !h.stopped {
		queued := 0
		for _, o := range d.out {
			queued += len(o.data)
		}
		if queued <= outLimit {
			return
		}
		d.cond.Wait()
	}
}

// check 把程序改过的参数送往远端。
//
// 每次打开时系统都把设置恢复为带回显的行模式，这时交付的数据会被送回远端，所以先留着。多数程序随即改成
// 原始模式；到时限还没改的（如 cat）替它改。
func (h *ptyHost) check() error {
	t, err := unix.IoctlGetTermios(h.fd, unix.TIOCGETA)
	if err != nil {
		return err
	}
	echo := cooked(t)
	if h.last == nil && echo {
		h.base = t
	}
	changed := h.last == nil || *t != *h.last
	switch {
	case !echo:
		h.cooked = time.Time{}
	case h.cooked.IsZero():
		h.cooked = time.Now()
	case time.Since(h.cooked) > cookedLimit:
		same := h.base != nil && *t == *h.base
		next := *t
		next.Iflag, next.Oflag, next.Lflag = 0, 0, 0
		t = &next
		if err := unix.IoctlSetTermios(h.fd, unix.TIOCSETA, t); err != nil {
			return err
		}
		if same {
			h.base = t
		}
		echo, h.cooked = false, time.Time{}
	}
	d := h.d
	d.mu.Lock()
	defer d.mu.Unlock()
	if h.raw == echo {
		h.raw = !echo
		d.cond.Broadcast()
	}
	h.last = t
	if !changed || h.base != nil && *t == *h.base {
		return nil
	}
	next := settings{mode: modeOf(t), dtr: t.Ospeed != 0, rts: t.Ospeed != 0}
	if next.mode.Baud == 0 { // 速率 0 是挂断，其余参数不变
		next.mode = d.current.mode
	}
	if next != d.current {
		d.push(op{set: &next})
	}
	return nil
}

func cooked(t *unix.Termios) bool {
	return t.Lflag&(unix.ECHO|unix.ICANON) == unix.ECHO|unix.ICANON
}

func modeOf(t *unix.Termios) rfc2217.Mode {
	m := rfc2217.Mode{Baud: int(t.Ospeed), DataBits: 8, Parity: 'N', StopBits: 1}
	switch t.Cflag & unix.CSIZE {
	case unix.CS5:
		m.DataBits = 5
	case unix.CS6:
		m.DataBits = 6
	case unix.CS7:
		m.DataBits = 7
	}
	if t.Cflag&unix.PARENB != 0 {
		m.Parity = 'E'
		if t.Cflag&unix.PARODD != 0 {
			m.Parity = 'O'
		}
	}
	if t.Cflag&unix.CSTOPB != 0 {
		m.StopBits = 2
	}
	return m
}

// deliver 把远端的数据交给程序。
func (h *ptyHost) deliver() {
	d := h.d
	d.mu.Lock()
	defer d.mu.Unlock()
	for {
		for !h.stopped && (!h.open || !h.raw || len(d.in) == 0) {
			d.cond.Wait()
		}
		if h.stopped {
			return
		}
		n := min(len(d.in), 4096)
		data, use := d.in[:n:n], h.uses
		d.in = d.in[n:]
		d.cond.Broadcast()
		for len(data) > 0 && !h.stopped && h.open && h.uses == use {
			d.mu.Unlock()
			n, err := unix.Write(h.fd, data)
			if err != nil { // 程序还没读走，或刚刚关闭
				n = 0
				_, _ = unix.Poll([]unix.PollFd{{Fd: int32(h.fd), Events: unix.POLLOUT}}, int(attrPoll/time.Millisecond))
				if !errors.Is(err, unix.EAGAIN) {
					time.Sleep(attrPoll)
				}
			}
			data = data[n:]
			d.mu.Lock()
		}
	}
}
