package access

import (
	"bufio"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"rsagent/internal/config"
	"rsagent/internal/link"
	"rsagent/internal/msg"
)

// echo 是把收到的数据原样送回的假串口。
type echo struct {
	served  atomic.Int32
	control atomic.Bool
	code    link.Code
}

func (e *echo) Check() link.Code { return e.code }

func (e *echo) Serve(c net.Conn, _ string, control bool) {
	e.served.Add(1)
	e.control.Store(control)
	go func() {
		defer c.Close()
		_, _ = io.Copy(c, c)
	}()
}

type fixture struct {
	*Host
	dev *echo
	web atomic.Int32
}

func newFixture(t *testing.T, dir string) *fixture {
	t.Helper()
	f := &fixture{dev: &echo{}}
	h, err := New(Options{
		Dir:    dir,
		Serial: func(id string) (Device, bool) { return f.dev, id == "b1" },
		Web: func(ctx context.Context, ln net.Listener) {
			srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				f.web.Add(1)
				_, _ = io.WriteString(w, "admin")
			})}
			context.AfterFunc(ctx, func() { _ = srv.Close() })
			_ = srv.Serve(ln)
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	f.Host = h
	t.Cleanup(h.Close)
	return f
}

func waitUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); !cond(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

func (f *fixture) startDirect(t *testing.T) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	f.Apply(config.Channels{Direct: config.DirectChannel{Enabled: true, Bind: "127.0.0.1", Port: port}}, nil)
	waitUntil(t, "direct channel", func() bool { return f.Status().Direct.State == StateOnline })
}

func (f *fixture) dialDirect(t *testing.T, h link.Hello, certs ...tls.Certificate) (net.Conn, error) {
	t.Helper()
	st := f.Status().Direct
	c, err := tls.Dial("tcp", st.Listen, &tls.Config{Certificates: certs, InsecureSkipVerify: true, VerifyConnection: func(cs tls.ConnectionState) error {
		if sum := sha256.Sum256(cs.PeerCertificates[0].Raw); hex.EncodeToString(sum[:]) != st.Fingerprint {
			return errors.New("fingerprint mismatch")
		}
		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c, link.Open(c, h)
}

func wantCode(t *testing.T, err error, want link.Code) {
	t.Helper()
	var e *link.Error
	if !errors.As(err, &e) || e.Code != want {
		t.Fatalf("got %v, want %s", err, want)
	}
}

func wantEcho(t *testing.T, c net.Conn) {
	t.Helper()
	_ = c.SetDeadline(time.Now().Add(10 * time.Second))
	defer c.SetDeadline(time.Time{})
	if _, err := io.WriteString(c, "ping"); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 4)
	if _, err := io.ReadFull(c, buf); err != nil || string(buf) != "ping" {
		t.Fatalf("read %q, %v", buf, err)
	}
}

func wantClosed(t *testing.T, c net.Conn) {
	t.Helper()
	_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
	_, err := c.Read(make([]byte, 1))
	var ne net.Error
	if err == nil || (errors.As(err, &ne) && ne.Timeout()) {
		t.Fatalf("connection still open: %v", err)
	}
}

func wantAdmin(t *testing.T, c net.Conn) {
	t.Helper()
	_ = c.SetDeadline(time.Now().Add(10 * time.Second))
	req, _ := http.NewRequest("GET", "http://x/", nil)
	if err := req.Write(c); err != nil {
		t.Fatal(err)
	}
	resp, err := http.ReadResponse(bufio.NewReader(c), nil)
	if err != nil {
		t.Fatal(err)
	}
	if body, _ := io.ReadAll(resp.Body); string(body) != "admin" {
		t.Fatalf("body %q", body)
	}
}

var serialHello = link.Hello{Name: "laptop", Target: link.TargetSerial, ID: "b1", Form: link.FormControl}

func with(h link.Hello, token string) link.Hello { h.Token = token; return h }

func TestDirectRefusesWithoutValidToken(t *testing.T) {
	f := newFixture(t, t.TempDir())
	f.startDirect(t)
	for _, target := range []link.Hello{serialHello, {Target: link.TargetWeb}} {
		_, err := f.dialDirect(t, target)
		wantCode(t, err, link.CodeTokenRequired)
		_, err = f.dialDirect(t, with(target, "rst_wrong"))
		wantCode(t, err, link.CodeTokenInvalid)
	}
	if f.dev.served.Load() != 0 || f.web.Load() != 0 {
		t.Fatal("an unauthenticated connection reached its target")
	}
	if st := f.Status(); len(st.Sessions) != 0 {
		t.Fatalf("sessions left: %+v", st.Sessions)
	}
}

func TestDirectTokenThenRevoke(t *testing.T) {
	f := newFixture(t, t.TempDir())
	f.startDirect(t)
	id, token, err := f.NewToken("patrol")
	if err != nil {
		t.Fatal(err)
	}
	_, other, err := f.NewToken("other")
	if err != nil {
		t.Fatal(err)
	}
	c, err := f.dialDirect(t, with(serialHello, token))
	if err != nil {
		t.Fatal(err)
	}
	wantEcho(t, c)
	if !f.dev.control.Load() {
		t.Error("control form not passed on")
	}
	keep, err := f.dialDirect(t, with(serialHello, other))
	if err != nil {
		t.Fatal(err)
	}
	if n := len(f.Status().Sessions); n != 2 {
		t.Fatalf("%d sessions, want 2", n)
	}
	if err := f.Revoke(id); err != nil {
		t.Fatal(err)
	}
	wantClosed(t, c)
	wantEcho(t, keep)
	_, err = f.dialDirect(t, with(serialHello, token))
	wantCode(t, err, link.CodeTokenInvalid)
}

// 控制端带着自己的证书来，批准后不需要令牌；没有证书的旧版本仍要令牌。
func TestDirectApproval(t *testing.T) {
	f := newFixture(t, t.TempDir())
	f.startDirect(t)
	cert, fp, err := link.LoadCert(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.dialDirect(t, serialHello, cert)
	wantCode(t, err, link.CodePairingRequired)
	p := f.Status().Pending
	if len(p) != 1 || p[0].Key != link.ShortKey(fp) || p[0].Channel != link.ChannelDirect {
		t.Fatalf("pending %+v", p)
	}
	if err := f.Decide(p[0].ID, DecideApprove); err != nil {
		t.Fatal(err)
	}
	c, err := f.dialDirect(t, serialHello, cert)
	if err != nil {
		t.Fatal(err)
	}
	wantEcho(t, c)
	other, _, _ := link.LoadCert(t.TempDir())
	_, err = f.dialDirect(t, serialHello, other)
	wantCode(t, err, link.CodePairingRequired)

	// 改为直接放行时，已有的连接不受影响
	cfg := f.cfg
	cfg.Open = true
	f.Apply(cfg, nil)
	wantEcho(t, c)
	if _, err = f.dialDirect(t, serialHello, other); err != nil {
		t.Fatal(err)
	}
}

func TestDirectWeb(t *testing.T) {
	f := newFixture(t, t.TempDir())
	f.startDirect(t)
	_, token, _ := f.NewToken("patrol")
	c, err := f.dialDirect(t, link.Hello{Token: token, Target: link.TargetWeb})
	if err != nil {
		t.Fatal(err)
	}
	wantAdmin(t, c)
}

func TestTargetProblemsAreReported(t *testing.T) {
	f := newFixture(t, t.TempDir())
	f.startDirect(t)
	_, token, _ := f.NewToken("patrol")
	for want, h := range map[link.Code]link.Hello{
		link.CodeDeviceNotFound: {Target: link.TargetSerial, ID: "nope", Form: link.FormRaw},
		link.CodeUnsupported:    {Target: "usb", ID: "1"},
	} {
		_, err := f.dialDirect(t, with(h, token))
		wantCode(t, err, want)
	}
	f.dev.code = link.CodeBusy
	_, err := f.dialDirect(t, with(serialHello, token))
	wantCode(t, err, link.CodeBusy)
	waitUntil(t, "sessions to clear", func() bool { return len(f.Status().Sessions) == 0 })
}

// 手动断开后一分钟内不能回来，否则自动重连会立刻接上。
func TestDisconnectHoldsPeer(t *testing.T) {
	f := newFixture(t, t.TempDir())
	f.startDirect(t)
	id, token, _ := f.NewToken("patrol")
	if err := f.Disconnect(id); !errors.Is(err, msg.AccessNotConnected()) {
		t.Fatalf("got %v", err)
	}
	c, err := f.dialDirect(t, with(serialHello, token))
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Disconnect(id); err != nil {
		t.Fatal(err)
	}
	wantClosed(t, c)
	_, err = f.dialDirect(t, with(serialHello, token))
	wantCode(t, err, link.CodeRejected)
	f.store.release(id)
	if _, err = f.dialDirect(t, with(serialHello, token)); err != nil {
		t.Fatal(err)
	}
}

func TestTurningChannelOffClosesEverything(t *testing.T) {
	f := newFixture(t, t.TempDir())
	f.startDirect(t)
	addr := f.Status().Direct.Listen
	_, token, _ := f.NewToken("patrol")
	c, err := f.dialDirect(t, with(serialHello, token))
	if err != nil {
		t.Fatal(err)
	}
	idle, err := net.Dial("tcp", addr) // 还没握手的连接也要断开，不能拖住关闭
	if err != nil {
		t.Fatal(err)
	}
	defer idle.Close()
	begin := time.Now()
	f.Apply(config.Channels{}, nil)
	if d := time.Since(begin); d > 3*time.Second {
		t.Errorf("took %s to turn off", d)
	}
	wantClosed(t, c)
	wantClosed(t, idle)
	if _, err := net.DialTimeout("tcp", addr, time.Second); err == nil {
		t.Error("port still open")
	}
}

// 重启后令牌与指纹仍有效；明文令牌不落盘。
func TestTrustSurvivesRestart(t *testing.T) {
	dir := t.TempDir()
	f := newFixture(t, dir)
	f.startDirect(t)
	fp := f.Status().Direct.Fingerprint
	_, token, _ := f.NewToken("patrol")
	f.Close()
	files, _ := filepath.Glob(filepath.Join(dir, "*"))
	if len(files) == 0 {
		t.Fatal("nothing saved")
	}
	for _, p := range files {
		if data, _ := os.ReadFile(p); strings.Contains(string(data), token) {
			t.Errorf("%s contains the token in plain text", p)
		}
	}
	g := newFixture(t, dir)
	g.startDirect(t)
	if got := g.Status().Direct.Fingerprint; got != fp {
		t.Error("fingerprint changed after a restart")
	}
	if _, err := g.dialDirect(t, with(serialHello, token)); err != nil {
		t.Fatal(err)
	}
}

// 不说话的连接不能占满名额，挡住别的来源。
func TestHandshakeLimitPerSource(t *testing.T) {
	f := newFixture(t, t.TempDir())
	n := 0
	for f.enter("a") {
		n++
	}
	if n != maxHandshakesPerHost {
		t.Fatalf("%d handshakes from one source", n)
	}
	if !f.enter("b") {
		t.Fatal("another source is locked out")
	}
	f.leave("a")
	if !f.enter("a") {
		t.Fatal("slot not released")
	}
}
