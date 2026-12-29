package web

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"go.bug.st/serial"

	"rsagent/internal/bridge"
	"rsagent/internal/config"
)

// feedPort 是读出 feed 里内容的假串口，并记下读走了多少。
type feedPort struct {
	serial.Port
	feed chan []byte
	done chan struct{}
	read *atomic.Int64
}

func (p *feedPort) Read(b []byte) (int, error) {
	select {
	case d := <-p.feed:
		p.read.Add(int64(len(d)))
		return copy(b, d), nil
	case <-p.done:
		return 0, errors.New("closed")
	}
}
func (p *feedPort) Write(b []byte) (int, error) { return len(b), nil }
func (p *feedPort) SetMode(*serial.Mode) error  { return nil }
func (p *feedPort) SetDTR(bool) error           { return nil }
func (p *feedPort) SetRTS(bool) error           { return nil }
func (p *feedPort) GetModemStatusBits() (*serial.ModemStatusBits, error) {
	return nil, errors.New("closed")
}
func (p *feedPort) Close() error { close(p.done); return nil }

type monitor struct {
	c      *websocket.Conn
	start  termStart
	data   []byte
	missed int64
}

func (m *monitor) from() string {
	return fmt.Sprintf("%s:%d", m.start.Log, m.start.Pos+int64(len(m.data))+m.missed)
}

// until 一直读到收到的加上缺失的共 total 字节。
func (m *monitor) until(ctx context.Context, t *testing.T, total int64) {
	t.Helper()
	for m.start.Pos+int64(len(m.data))+m.missed < total {
		typ, p, err := m.c.Read(ctx)
		if err != nil {
			t.Fatalf("after %d bytes and %d missed of %d: %v", len(m.data), m.missed, total, err)
		}
		for typ == websocket.MessageBinary && len(p) > 0 {
			n := binary.BigEndian.Uint32(p[9:13])
			d := p[13 : 13+n]
			if bridge.Dir(p[0]) == bridge.DirGap {
				m.missed += int64(binary.BigEndian.Uint64(d))
			} else {
				m.data = append(m.data, d...)
			}
			p = p[13+n:]
		}
	}
}

// 监看的一端停住时串口照常读取；恢复后内容加上标明的缺失正好是全部。断线重连从断点接着来，改了设置也不断。
func TestMonitorStallAndResume(t *testing.T) {
	var read atomic.Int64
	feed := make(chan []byte)
	old := bridge.OpenSerial
	bridge.OpenSerial = func(string, *serial.Mode) (serial.Port, error) {
		return &feedPort{feed: feed, done: make(chan struct{}), read: &read}, nil
	}
	t.Cleanup(func() { bridge.OpenSerial = old })
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	bridges := bridge.NewManager(log, nil, nil)
	defer bridges.StopAll()
	cfg := config.Bridge{ID: "b1", Port: "COM9", Mode: "raw", Baud: 9600, DataBits: 8, Parity: "N", StopBits: 1, ClientPolicy: "replace", TCPPort: 1, Enabled: true}
	bridges.Apply([]config.Bridge{cfg})
	bridges.SetHosted(true)
	dir := t.TempDir()
	s := New(Deps{Log: log, Config: config.Default(), Bridges: bridges, Paths: config.Paths{DataDir: dir, ConfigFile: filepath.Join(dir, "config.json")}})
	srv := httptest.NewServer(s.Handler(SourceLocal))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	open := func(from string) *monitor {
		t.Helper()
		c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/ws/term/b1?mode=ro&from="+from, nil)
		if err != nil {
			t.Fatal(err)
		}
		c.SetReadLimit(1 << 20)
		m := &monitor{c: c}
		_, p, err := c.Read(ctx)
		if err != nil || json.Unmarshal(p, &m.start) != nil || m.start.Type != "start" {
			t.Fatalf("first message %s, %v", p, err)
		}
		return m
	}
	var sent []byte
	send := func(p []byte) {
		t.Helper()
		select {
		case feed <- p:
			sent = append(sent, p...)
		case <-ctx.Done():
			t.Fatal("the serial port is no longer read")
		}
	}

	m := open("")
	send([]byte("hello"))
	m.until(ctx, t, 5)
	// 不读：套接字的缓冲也装满后，历史仍会超出
	block := bytes.Repeat([]byte("0123456789abcdef"), 256)
	for range 24 << 20 / len(block) {
		send(block)
	}
	m.until(ctx, t, int64(len(sent)))
	if m.missed == 0 {
		t.Fatal("the viewer was not slow enough to miss anything")
	}
	if int64(len(m.data))+m.missed != int64(len(sent)) {
		t.Fatalf("got %d, missed %d, sent %d", len(m.data), m.missed, len(sent))
	}

	at, before := m.from(), len(sent)
	_ = m.c.CloseNow()
	send([]byte("while away "))
	m = open(at)
	send([]byte("back "))
	m.until(ctx, t, int64(len(sent)))
	if !m.start.Resumed || !bytes.Equal(m.data, sent[before:]) || m.missed != 0 {
		t.Fatalf("resumed %v, got %q, missed %d", m.start.Resumed, m.data, m.missed)
	}

	// 改了波特率：桥接重建，同一条连接接着收
	cfg.Baud = 115200
	bridges.Apply([]config.Bridge{cfg})
	send([]byte("new settings"))
	m.until(ctx, t, int64(len(sent)))
	if !bytes.HasSuffix(m.data, []byte("back new settings")) {
		t.Fatalf("got %q", m.data)
	}
	_ = m.c.CloseNow()

	// 程序重启过：不冒充接上了
	if m = open("other:3"); m.start.Resumed {
		t.Fatal("resumed a history that no longer exists")
	}
	_ = m.c.CloseNow()
}
