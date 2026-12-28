package vserial

import (
	"bytes"
	"context"
	"errors"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"go.bug.st/serial"
	"golang.org/x/sys/unix"

	"rsagent/internal/rfc2217"
)

type ptyRig struct {
	t       *testing.T
	path    string
	remotes chan *fakeRemote
	open    atomic.Bool
	fail    atomic.Bool
	leave   atomic.Bool
	cancel  context.CancelFunc
	done    chan error
}

func newPTY(t *testing.T) *ptyRig {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	r := &ptyRig{t: t, remotes: make(chan *fakeRemote, 16), cancel: cancel, done: make(chan error, 1)}
	d := newDevice(Options{
		Serial: "RSTEST0001",
		Open: func(context.Context, func(rfc2217.ModemStatus)) (Remote, error) {
			if r.fail.Load() {
				return nil, errors.New("offline")
			}
			f := newFakeRemote()
			r.remotes <- f
			return f, nil
		},
		OnUse: func(open bool, _ error) { r.open.Store(open) },
	})
	names := make(chan string, 1)
	dir := t.TempDir()
	go func() { r.done <- d.servePTY(ctx, dir, r.leave.Load, func(name string, _ error) { names <- name }) }()
	select {
	case r.path = <-names:
	case err := <-r.done:
		t.Fatal(err)
	}
	if r.path != filepath.Join(dir, "RSTEST0001") {
		t.Fatalf("path = %s", r.path)
	}
	t.Cleanup(func() { r.stop() })
	return r
}

func (r *ptyRig) stop() {
	r.cancel()
	select {
	case err := <-r.done:
		r.done <- err
	case <-time.After(5 * time.Second):
		r.t.Error("the pseudo-terminal did not stop")
	}
}

func (r *ptyRig) wait(what string, ok func() bool) {
	r.t.Helper()
	for end := time.Now().Add(10 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			r.t.Fatal("timed out: " + what)
		}
	}
}

func (r *ptyRig) remote() *fakeRemote {
	r.t.Helper()
	select {
	case f := <-r.remotes:
		return f
	case <-time.After(5 * time.Second):
		r.t.Fatal("the remote port was not opened")
		return nil
	}
}

func (r *ptyRig) serial(m *serial.Mode) serial.Port {
	r.t.Helper()
	p, err := serial.Open(r.path, m)
	if err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(func() { p.Close() })
	return p
}

// 只有程序打开着时才占用远端；参数与数据按次序送达。
func TestPTYUse(t *testing.T) {
	r := newPTY(t)
	time.Sleep(200 * time.Millisecond)
	if len(r.remotes) != 0 {
		t.Fatal("the remote port was opened before any program used it")
	}
	p := r.serial(&serial.Mode{BaudRate: 57600, DataBits: 7, Parity: serial.EvenParity, StopBits: serial.TwoStopBits})
	f := r.remote()
	if _, err := p.Write([]byte("one")); err != nil {
		t.Fatal(err)
	}
	if err := p.Drain(); err != nil {
		t.Fatal(err)
	}
	if err := p.SetMode(&serial.Mode{BaudRate: 115200, DataBits: 8}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Write([]byte("two")); err != nil {
		t.Fatal(err)
	}
	r.wait("data", func() bool { return slices.Contains(f.notes(), "data two") })
	want := []string{
		rfc2217.Mode{Baud: 57600, DataBits: 7, Parity: 'E', StopBits: 2}.String(), "data one",
		rfc2217.Mode{Baud: 115200, DataBits: 8, Parity: 'N', StopBits: 1}.String(), "data two",
	}
	got := f.notes()
	if !slices.Contains(got, "lines DTR RTS") {
		t.Errorf("DTR and RTS were not turned on: %q", got)
	}
	got = slices.DeleteFunc(got, func(s string) bool { return strings.HasPrefix(s, "lines") })
	// 串口库先改模式、再改速率，中间的状态可能也被看到，真实的串口同样如此
	if len(got) > 0 && got[0] == (rfc2217.Mode{Baud: 9600, DataBits: 8, Parity: 'N', StopBits: 1}).String() {
		got = got[1:]
	}
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	p.Close()
	r.wait("release", func() bool { return !r.open.Load() })
	r.serial(&serial.Mode{BaudRate: 9600})
	r.remote()
}

// 不改设置的程序（cat）：远端的数据不能被回显送回去，远端的参数也不动；关闭前写的数据要送到。
func TestPTYPlainFile(t *testing.T) {
	r := newPTY(t)
	// 不用 os.OpenFile：它以非阻塞方式打开，系统在这样的程序关闭时直接丢弃没取走的数据
	fd, err := unix.Open(r.path, unix.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	f := r.remote()
	if _, err := f.w.Write([]byte("hello\n")); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 6)
	if n, err := unix.Read(fd, buf); err != nil || string(buf[:n]) != "hello\n" {
		t.Fatalf("read %q, %v", buf[:n], err)
	}
	time.Sleep(100 * time.Millisecond)
	if got := f.notes(); !slices.Equal(got, []string{"lines DTR RTS"}) {
		t.Errorf("sent to the remote: %q", got)
	}
	if _, err := unix.Write(fd, []byte("bye")); err != nil {
		t.Fatal(err)
	}
	_ = unix.Close(fd)
	r.wait("data written before closing", func() bool { return slices.Contains(f.notes(), "data bye") })
}

// 大量数据往返一致，两个方向不互相卡死。
func TestPTYBulk(t *testing.T) {
	r := newPTY(t)
	p := r.serial(&serial.Mode{BaudRate: 230400})
	data := make([]byte, 4<<20)
	rand.New(rand.NewSource(1)).Read(data)
	go func() {
		for b := data; len(b) > 0; {
			n, err := p.Write(b[:min(len(b), 3000)])
			if err != nil {
				return
			}
			b = b[n:]
		}
	}()
	got := make([]byte, 0, len(data))
	buf := make([]byte, 64<<10)
	_ = p.SetReadTimeout(5 * time.Second)
	for len(got) < len(data) {
		n, err := p.Read(buf)
		if err != nil || n == 0 {
			t.Fatalf("stopped after %d bytes: %v", len(got), err)
		}
		got = append(got, buf[:n]...)
	}
	if !bytes.Equal(got, data) {
		t.Error("data differs")
	}
}

// 远端离线时串口仍在，写入不会卡住；恢复后不必重新打开。
func TestPTYOffline(t *testing.T) {
	r := newPTY(t)
	r.fail.Store(true)
	p := r.serial(&serial.Mode{BaudRate: 115200})
	if _, err := p.Write(make([]byte, 200<<10)); err != nil {
		t.Fatal(err)
	}
	r.fail.Store(false)
	f := r.remote()
	r.wait("settings after reconnecting", func() bool {
		return slices.Contains(f.notes(), rfc2217.Mode{Baud: 115200, DataBits: 8, Parity: 'N', StopBits: 1}.String())
	})
}

// 停止时即使程序还开着也要退出，并移除链接；上次留下的链接会被换掉，别的文件不碰。
func TestPTYLink(t *testing.T) {
	r := newPTY(t)
	r.serial(&serial.Mode{BaudRate: 9600})
	r.stop()
	if _, err := os.Lstat(r.path); !os.IsNotExist(err) {
		t.Errorf("the link is still there: %v", err)
	}
	dir := t.TempDir()
	if err := os.Symlink("/dev/null", filepath.Join(dir, "a")); err != nil {
		t.Fatal(err)
	}
	if path, err := linkPort(dir, "a", "/dev/zero"); err != nil {
		t.Error(err)
	} else if to, _ := os.Readlink(path); to != "/dev/zero" {
		t.Errorf("link points to %s", to)
	}
	if err := os.WriteFile(filepath.Join(dir, "b"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := linkPort(dir, "b", "/dev/zero"); err == nil {
		t.Error("replaced a file that is not a link")
	}
}

// 装上 usbip-macos 后换过去，但不打断正在使用的程序。
func TestPTYLeave(t *testing.T) {
	r := newPTY(t)
	p := r.serial(&serial.Mode{BaudRate: 9600})
	r.remote()
	r.leave.Store(true)
	select {
	case err := <-r.done:
		t.Fatalf("left while the port was in use: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	p.Close()
	select {
	case err := <-r.done:
		r.done <- err
		if !errors.Is(err, errLeave) {
			t.Error(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("still using the pseudo-terminal")
	}
}
