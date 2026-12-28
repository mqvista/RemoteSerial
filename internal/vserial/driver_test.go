//go:build !darwin

package vserial

import (
	"bytes"
	"context"
	"log/slog"
	"math/rand"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.bug.st/serial"

	"rsagent/internal/rfc2217"
)

// 用真实的驱动走一遍：接入、打开、改参数、收发、关闭、移除。要装有 USB/IP 使用端，平时不运行：
//
//	RSAGENT_VSERIAL_MIB=16 go test -count=1 -v -run TestRealDriver ./internal/vserial
func TestRealDriver(t *testing.T) {
	mib, _ := strconv.Atoi(os.Getenv("RSAGENT_VSERIAL_MIB"))
	if mib == 0 {
		t.Skip("set RSAGENT_VSERIAL_MIB to run with the installed driver")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	remotes, uses, names := make(chan *fakeRemote, 16), make(chan bool, 64), make(chan string, 16)
	gone := make(chan struct{})
	go func() {
		defer close(gone)
		Run(ctx, Options{
			Name: "rsagent test", Serial: "RSTEST0001",
			Log: slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelDebug})),
			Open: func(context.Context, func(rfc2217.ModemStatus)) (Remote, error) {
				r := newFakeRemote()
				remotes <- r
				return r, nil
			},
			OnUse: func(open bool, err error) { t.Log("open", open, err); uses <- open },
		}, func(name string, err error) {
			if err != nil {
				t.Error(err)
			}
			names <- name
		})
	}()
	wait := func(what string, d time.Duration, ok func() bool) {
		t.Helper()
		start := time.Now()
		for !ok() {
			if time.Since(start) > d {
				t.Fatal("timed out: " + what)
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Logf("%s after %v", what, time.Since(start).Round(time.Millisecond))
	}
	name := <-names
	t.Log("port", name)
	time.Sleep(2 * time.Second)
	if len(remotes) != 0 {
		t.Fatal("the remote port was opened although no program uses the COM port")
	}
	for round := range 2 {
		p, err := serial.Open(name, &serial.Mode{BaudRate: 57600, DataBits: 7, Parity: serial.EvenParity})
		if err != nil {
			t.Fatal(err)
		}
		var r *fakeRemote
		select {
		case r = <-remotes:
		case <-time.After(5 * time.Second):
			t.Fatal("opening the COM port did not open the remote port")
		}
		has := func(s string) func() bool {
			return func() bool { return strings.Contains(strings.Join(r.notes(), "|"), s) }
		}
		wait("mode", 3*time.Second, has("57600 7E1"))
		_ = p.SetMode(&serial.Mode{BaudRate: 250000, DataBits: 8})
		wait("new mode", 3*time.Second, has("250000 8N1"))
		_ = p.SetDTR(false)
		_ = p.SetRTS(true)
		wait("lines", 3*time.Second, func() bool { n := r.notes(); return n[len(n)-1] == "lines RTS" })
		_ = p.SetReadTimeout(20 * time.Second)
		data := make([]byte, mib<<20)
		rand.New(rand.NewSource(int64(round))).Read(data)
		start := time.Now()
		go func() {
			for off := 0; off < len(data); off += 4096 {
				if _, err := p.Write(data[off:min(off+4096, len(data))]); err != nil {
					t.Error("write", err)
					return
				}
			}
		}()
		got := make([]byte, 0, len(data))
		buf := make([]byte, 64<<10)
		for len(got) < len(data) {
			n, err := p.Read(buf)
			if err != nil || n == 0 {
				t.Fatalf("read %d after %d bytes: %v", n, len(got), err)
			}
			if !bytes.Equal(buf[:n], data[len(got):min(len(got)+n, len(data))]) {
				t.Fatalf("the data differs after %d bytes", len(got))
			}
			got = append(got, buf[:n]...)
		}
		t.Logf("%d MiB unchanged in %v", mib, time.Since(start).Round(time.Millisecond))
		if err := p.Close(); err != nil {
			t.Error(err)
		}
		wait("release", 5*time.Second, func() bool {
			for open := true; ; {
				select {
				case open = <-uses:
				default:
					return !open
				}
			}
		})
	}
	cancel()
	<-gone
	wait("removal", 10*time.Second, func() bool { n, _ := findPort("RSTEST0001"); return n == "" })
}
