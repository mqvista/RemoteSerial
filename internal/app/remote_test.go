package app

import (
	"bytes"
	"encoding/binary"
	"io"
	"log/slog"
	"net"
	"net/http"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"go.bug.st/serial"

	"rsagent/internal/access"
	"rsagent/internal/bridge"
	"rsagent/internal/config"
	"rsagent/internal/forward"
	"rsagent/internal/link"
	"rsagent/internal/remote"
	"rsagent/internal/usb"
	"rsagent/internal/web"
)

// loopPort 是把写入的数据原样读回的假串口，并记下收到的参数。
type loopPort struct {
	serial.Port
	r *io.PipeReader
	w *io.PipeWriter

	mu   sync.Mutex
	baud int
	dtr  bool
}

func newLoopPort() *loopPort {
	p := &loopPort{}
	p.r, p.w = io.Pipe()
	return p
}

func (p *loopPort) Read(b []byte) (int, error)         { return p.r.Read(b) }
func (p *loopPort) Write(b []byte) (int, error)        { return p.w.Write(b) }
func (p *loopPort) Close() error                       { _ = p.w.Close(); return p.r.Close() }
func (p *loopPort) SetRTS(bool) error                  { return nil }
func (p *loopPort) SetReadTimeout(time.Duration) error { return nil }
func (p *loopPort) GetModemStatusBits() (*serial.ModemStatusBits, error) {
	return &serial.ModemStatusBits{}, nil
}
func (p *loopPort) SetDTR(on bool) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.dtr = on
	return nil
}
func (p *loopPort) SetMode(m *serial.Mode) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.baud = m.BaudRate
	return nil
}
func (p *loopPort) state() (int, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.baud, p.dtr
}

func until(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); !cond(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

func freeTCPPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

func echoed(t *testing.T, c net.Conn, data []byte) {
	t.Helper()
	_ = c.SetDeadline(time.Now().Add(20 * time.Second))
	go func() { _, _ = c.Write(data) }()
	got := make([]byte, len(data))
	if _, err := io.ReadFull(c, got); err != nil || !bytes.Equal(got, data) {
		t.Fatalf("data differs (%v)", err)
	}
}

// pair 是在本机互连的两个实例：被控端共享一个假串口 b1，控制端经直连使用它。
type pair struct {
	host    *access.Host
	bridges *bridge.Manager
	config  *config.Config // 被控端的
	direct  config.Channels
	grant   string

	ctl *remote.Manager
	dir string
	id  string // 控制端给这台远端的编号

	mu     sync.Mutex
	port   *loopPort
	absent bool
}

func (p *pair) device() *loopPort {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.port
}

func (p *pair) unplugged(on bool) {
	p.mu.Lock()
	p.absent = on
	p.mu.Unlock()
}

func (p *pair) status() remote.Status { return p.ctl.Status()[0] }

func newPair(t *testing.T, serials ...config.Bridge) *pair {
	t.Helper()
	p := &pair{config: config.Default(), dir: t.TempDir()}
	old := bridge.OpenSerial
	bridge.OpenSerial = func(string, *serial.Mode) (serial.Port, error) {
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.absent {
			return nil, bridge.ErrDeviceNotFound
		}
		p.port = newLoopPort()
		return p.port, nil
	}
	t.Cleanup(func() { bridge.OpenSerial = old })

	paths := config.ResolvePaths(t.TempDir())
	log := slog.New(slog.DiscardHandler)
	p.bridges = bridge.NewManager(log, nil, nil)
	t.Cleanup(p.bridges.StopAll)
	p.config.Bridges = append([]config.Bridge{{ID: "b1", Name: "plc", Port: "COM9", Mode: "raw", Baud: 9600, DataBits: 8, Parity: "N", StopBits: 1, ClientPolicy: "replace", TCPPort: 2217, LocalPort: freeTCPPort(t), Enabled: true}}, serials...) // 设了本机端口，通道断开时串口仍开着
	p.bridges.Apply(p.config.Bridges)
	srv := web.New(web.Deps{Log: log, Config: p.config, Paths: paths, Bridges: p.bridges})
	var err error
	if p.host, err = newAccess(paths, log, srv, p.bridges, forward.NewManager(forward.Options{}), usb.NewManager(usb.Options{}), "", nil, nil); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.host.Close)
	p.direct = config.Channels{Direct: config.DirectChannel{Enabled: true, Bind: "127.0.0.1", Port: freeTCPPort(t)}}
	p.host.Apply(p.direct)
	until(t, "direct channel", func() bool { return p.host.Status().Direct.State == access.StateOnline })
	grant, token, err := p.host.NewToken("laptop")
	if err != nil {
		t.Fatal(err)
	}
	p.grant = grant

	if p.ctl, err = remote.New(remote.Options{Dir: p.dir, Name: "laptop"}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.ctl.Close() })
	ds := p.host.Status().Direct
	if p.id, err = p.ctl.Add("", "direct://"+ds.Listen+"?fp="+ds.Fingerprint+"&token="+token, ""); err != nil {
		t.Fatal(err)
	}
	until(t, "the remote and its serial port", func() bool {
		s := p.status()
		return s.State == remote.StateOnline && len(s.Info.Devices) == 1+len(serials) && s.Info.Devices[0].Code == ""
	})
	return p
}

// 控制端在本机端口上使用被控端的串口。
func TestUseRemoteSerialOnLocalPort(t *testing.T) {
	p := newPair(t)
	host, ctl, id, status, device := p.host, p.ctl, p.id, p.status, p.device
	if d := status().Info.Devices[0]; d.ID != "b1" || d.Name != "plc" || d.Kind != link.TargetSerial {
		t.Fatalf("device %+v", d)
	}
	local, err := ctl.SetForward(id, remote.Forward{Target: link.TargetSerial, Device: "b1", Form: link.FormRaw, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	dial := func(port int) net.Conn {
		t.Helper()
		var c net.Conn
		until(t, "the local port", func() bool {
			c, err = net.Dial("tcp", "127.0.0.1:"+strconv.Itoa(port))
			return err == nil
		})
		t.Cleanup(func() { _ = c.Close() })
		return c
	}
	payload := bytes.Repeat([]byte("0123456789abcdef"), 64<<10/16)
	c := dial(local)
	echoed(t, c, payload)
	until(t, "the user to be shown", func() bool { return status().Info.Devices[0].User == "laptop" && status().Forwards[0].Clients == 1 })
	_ = c.Close()
	until(t, "the client to leave", func() bool { return status().Forwards[0].Clients == 0 })

	// 被控端拔掉设备：默认仍接受连接、等它插回，但控制端要看得出它不在，插回后恢复
	p.unplugged(true)
	_ = device().Close()
	until(t, "the unplugged device to be shown", func() bool { return status().Info.Devices[0].Code == link.CodeDeviceAbsent })
	p.unplugged(false)
	until(t, "the device to come back", func() bool { return status().Info.Devices[0].Code == "" })

	// RFC2217：本机改波特率与 DTR，远端串口跟着变
	if _, err := ctl.SetForward(id, remote.Forward{Target: link.TargetSerial, Device: "b1", Port: local, Form: link.FormControl, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	c = dial(local)
	_, _ = c.Write([]byte{255, 251, 44}) // IAC WILL COM-PORT
	baud := binary.BigEndian.AppendUint32([]byte{255, 250, 44, 1}, 115200)
	_, _ = c.Write(append(baud, 255, 240))
	_, _ = c.Write([]byte{255, 250, 44, 5, 8, 255, 240}) // DTR ON
	until(t, "the baud rate and DTR to reach the serial port", func() bool {
		b, dtr := device().state()
		return b == 115200 && dtr
	})

	// 通道中断：本机连接立即断开，恢复后自动重连，本机端口继续可用
	host.Apply(config.Channels{})
	_ = c.SetReadDeadline(time.Now().Add(10 * time.Second))
	if _, err := io.Copy(io.Discard, c); err != nil {
		if ne, ok := err.(net.Error); ok && ne.Timeout() {
			t.Fatal("the local connection outlived the remote one")
		}
	}
	until(t, "the offline state", func() bool { return status().State == remote.StateOffline && status().Problem != nil })
	host.Apply(p.direct)
	until(t, "the reconnection", func() bool { return status().State == remote.StateOnline })

	// 控制端重启后按保存的内容恢复；地址与令牌不以明文落盘
	ctl.Close()
	files, _ := filepath.Glob(filepath.Join(p.dir, "*"))
	if len(files) != 3 { // 远端列表、Tailcat 身份、直连证书
		t.Fatalf("files %v", files)
	}
	if ctl, err = remote.New(remote.Options{Dir: p.dir, Name: "laptop"}); err != nil {
		t.Fatal(err)
	}
	p.ctl = ctl
	until(t, "the saved remote", func() bool { return status().State == remote.StateOnline && status().Forwards[0].Listening })
	if status().Forwards[0].Port != local {
		t.Error("local port changed after a restart")
	}

	// 管理界面经本机端口可用，但只接受以本机地址访问
	admin, err := ctl.SetForward(id, remote.Forward{Target: link.TargetWeb, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	get := func(host string) int {
		t.Helper()
		_ = dial(admin).Close()
		req, _ := http.NewRequest("GET", "http://127.0.0.1:"+strconv.Itoa(admin)+"/api/session", nil)
		if host != "" {
			req.Host = host
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		return resp.StatusCode
	}
	if code := get(""); code != http.StatusOK {
		t.Errorf("admin status %d", code)
	}
	if code := get("evil.example"); code != http.StatusForbidden {
		t.Errorf("foreign host got %d", code)
	}

	// 吊销后停止重连并说明原因；重试仍被拒绝
	if err := host.Revoke(p.grant); err != nil {
		t.Fatal(err)
	}
	refused := func() bool {
		s := status()
		return s.State == remote.StateRefused && s.Problem != nil && s.Problem.Code == "link."+string(link.CodeTokenInvalid)
	}
	until(t, "the refusal", refused)
	if err := ctl.Retry(id); err != nil {
		t.Fatal(err)
	}
	until(t, "the second refusal", refused)
}
