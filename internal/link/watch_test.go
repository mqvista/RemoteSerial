package link

import (
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"
	"time"
)

func tcpPair(t *testing.T) (net.Conn, net.Conn) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	a, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	b, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close(); b.Close() })
	return a, b
}

func recv[T any](t *testing.T, ch <-chan T) (v T) {
	t.Helper()
	select {
	case v = <-ch:
	case <-time.After(20 * time.Second):
		t.Fatal("timed out")
	}
	return v
}

// 清单只在变化时发送；对方不再回应时两边都要在限定时间内发现。
func TestWatch(t *testing.T) {
	oldPing, oldTimeout, oldPoll := pingEvery, watchTimeout, watchPoll
	pingEvery, watchTimeout, watchPoll = 50*time.Millisecond, 3*time.Second, 50*time.Millisecond
	a, b := tcpPair(t)
	var n atomic.Int32 // 设备数
	n.Store(200)       // 设备多时超过握手帧的上限也要能发
	served := make(chan struct{})
	go func() {
		defer close(served)
		ServeWatch(b, func() Info {
			i := Info{Name: "site"}
			for k := range int(n.Load()) {
				i.Devices = append(i.Devices, Device{Kind: TargetSerial, ID: strconv.Itoa(k), Name: "serial port"})
			}
			return i
		})
	}()
	infos, pongs := make(chan int, 100), make(chan struct{}, 100)
	ended := make(chan error, 1)
	go func() {
		ended <- Watch(a, func(i Info) { infos <- len(i.Devices) }, func(time.Duration) { pongs <- struct{}{} })
	}()
	if got := recv(t, infos); got != 200 {
		t.Fatalf("%d devices", got)
	}
	for range 3 {
		recv(t, pongs)
	}
	if len(infos) != 0 {
		t.Error("the list was sent again without a change")
	}
	n.Store(1)
	if got := recv(t, infos); got != 1 {
		t.Fatalf("%d devices after the change", got)
	}
	_ = a.Close()
	recv(t, ended)
	recv(t, served)

	// 对方只收不回
	c, _ := tcpPair(t)
	begin := time.Now()
	if err := Watch(c, func(Info) {}, func(time.Duration) {}); err == nil || time.Since(begin) > 15*time.Second {
		t.Errorf("silent peer: %v after %s", err, time.Since(begin))
	}
	pingEvery, watchTimeout, watchPoll = oldPing, oldTimeout, oldPoll
}

func TestUpgrade(t *testing.T) {
	got := make(chan string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != UpgradePath || !IsUpgrade(r) {
			http.Error(w, "no", http.StatusForbidden)
			return
		}
		c, err := AcceptUpgrade(w)
		if err != nil {
			t.Error(err)
			return
		}
		defer c.Close()
		var h Hello
		_ = ReadFrame(c, &h)
		_ = WriteFrame(c, Reply{})
		got <- h.ID
	}))
	defer srv.Close()
	addr := srv.Listener.Addr().String()
	c, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := Upgrade(c, addr); err != nil {
		t.Fatal(err)
	}
	if err := Open(c, Hello{ID: "b1"}); err != nil {
		t.Fatal(err)
	}
	if id := <-got; id != "b1" {
		t.Fatalf("got %q", id)
	}
	resp, err := http.Get(srv.URL + UpgradePath)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Error("a plain request was upgraded")
	}
}
