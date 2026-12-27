package link

import (
	"bytes"
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

func splice(t *testing.T) (client, target *net.TCPConn, done chan struct{}) {
	t.Helper()
	near, a := tcpPair(t) // 半关闭与出错的行为 net.Pipe 模拟不了
	b, far := tcpPair(t)
	client, target = near.(*net.TCPConn), far.(*net.TCPConn)
	done = make(chan struct{})
	go func() {
		defer close(done)
		Splice(a, b)
	}()
	return client, target, done
}

func waitDone(t *testing.T, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("still relaying")
	}
}

// 发完请求就结束发送的程序，仍要收得全回应，不管对方多久才开始答。
func TestSpliceHalfClose(t *testing.T) {
	client, target, done := splice(t)
	_, _ = io.WriteString(client, "request")
	_ = client.CloseWrite()
	if got, err := io.ReadAll(target); err != nil || string(got) != "request" {
		t.Fatalf("target got %q, %v", got, err)
	}
	time.Sleep(50 * time.Millisecond)
	reply := bytes.Repeat([]byte("reply"), 100_000)
	go func() {
		_, _ = target.Write(reply)
		_ = target.Close()
	}()
	if got, err := io.ReadAll(client); err != nil || !bytes.Equal(got, reply) {
		t.Fatalf("client got %d bytes, %v", len(got), err)
	}
	waitDone(t, done)
}

// 一边断开后，另一边不能一直占着：目标不理会对方已结束时，过一段时间关掉它。
func TestSpliceEndsTogether(t *testing.T) {
	old := halfOpen
	halfOpen = 100 * time.Millisecond
	t.Cleanup(func() { halfOpen = old })

	client, target, done := splice(t)
	_ = client.Close()
	waitDone(t, done)
	if _, err := target.Read(make([]byte, 1)); err == nil {
		t.Error("the target is still connected")
	}

	client, target, done = splice(t)
	_ = target.SetLinger(0) // 重置而不是正常结束
	_ = target.Close()
	waitDone(t, done)
	if _, err := client.Read(make([]byte, 1)); err == nil {
		t.Error("the client is still connected")
	}
}

// 数据报的边界、空的数据报、比缓冲区长的数据报，经过一条连接后都不乱。
func TestPacketsKeepBoundaries(t *testing.T) {
	a, b := tcpPair(t)
	in, out := Packets(a), Packets(b)
	big := strings.Repeat("x", maxDatagram)
	for _, s := range []string{"one", "", "three", big, "last"} {
		go func() { _, _ = in.Write([]byte(s)) }()
		buf := make([]byte, maxDatagram)
		if n, err := out.Read(buf); err != nil || string(buf[:n]) != s {
			t.Fatalf("got %d bytes, want %d (%v)", n, len(s), err)
		}
	}
	go func() { _, _ = in.Write([]byte("truncated")); _, _ = in.Write([]byte("next")) }()
	small := make([]byte, 5)
	if n, _ := out.Read(small); string(small[:n]) != "trunc" {
		t.Fatalf("got %q", small[:n])
	}
	if n, _ := out.Read(small); string(small[:n]) != "next" {
		t.Fatalf("the rest of a long datagram leaked into the next: %q", small[:n])
	}
	if _, err := in.Write(make([]byte, maxDatagram+1)); err == nil {
		t.Error("an oversized datagram was accepted")
	}
}

// 每个来源各有一条到目标的连接，回应不会送错；没有数据后自行结束，之后再来照样能用。
func TestServePacketsPerSource(t *testing.T) {
	old := packetIdle
	packetIdle = 200 * time.Millisecond
	t.Cleanup(func() { packetIdle = old })

	target, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer target.Close()
	go func() {
		buf := make([]byte, 100)
		for {
			n, from, err := target.ReadFrom(buf)
			if err != nil {
				return
			}
			_, _ = target.WriteTo(append([]byte("echo "), buf[:n]...), from)
		}
	}()
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ended, served := make(chan struct{}, 10), make(chan struct{})
	go func() {
		defer close(served)
		_ = ServePackets(pc, func(c net.Conn) {
			d, err := net.Dial("udp", target.LocalAddr().String())
			if err != nil {
				return
			}
			RelayPackets(c, Datagrams(d))
			ended <- struct{}{}
		})
	}()
	ask := func(c net.Conn, text string) {
		t.Helper()
		_, _ = io.WriteString(c, text)
		_ = c.SetReadDeadline(time.Now().Add(10 * time.Second))
		buf := make([]byte, 100)
		if n, err := c.Read(buf); err != nil || string(buf[:n]) != "echo "+text {
			t.Fatalf("got %q, %v", buf[:n], err)
		}
	}
	c1, _ := net.Dial("udp", pc.LocalAddr().String())
	c2, _ := net.Dial("udp", pc.LocalAddr().String())
	defer c1.Close()
	defer c2.Close()
	ask(c1, "a")
	ask(c2, "b")
	ask(c1, "c")
	for range 2 {
		waitDone(t, ended)
	}
	ask(c1, "again")
	_ = pc.Close()
	waitDone(t, served)
}
