package link

import (
	"bufio"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

// UDP 的转发。这里的 net.Conn 都是一次 Read 或 Write 一个数据报；UDP 没有连接，一个来源地址算一条。

const (
	maxDatagram = 65535
	maxFlows    = 256 // 一个 UDP 端口同时处理的来源，包括还没有授权的
	flowQueue   = 256 // 每个来源排队的数据报，满了就丢
)

// packetIdle 是两个方向都没有数据报时保留多久。测试时缩短。
var packetIdle = 2 * time.Minute

// Packets 在一条可靠的连接上传数据报：每个前面是两字节大端长度。
func Packets(c net.Conn) net.Conn {
	return &packetConn{Conn: c, r: bufio.NewReaderSize(c, 32<<10)}
}

type packetConn struct {
	net.Conn
	r *bufio.Reader
}

func (p *packetConn) Read(b []byte) (int, error) {
	var head [2]byte
	if _, err := io.ReadFull(p.r, head[:]); err != nil {
		return 0, err
	}
	size := int(binary.BigEndian.Uint16(head[:]))
	n, err := io.ReadFull(p.r, b[:min(size, len(b))])
	if err == nil && n < size {
		_, err = p.r.Discard(size - n)
	}
	return n, err
}

func (p *packetConn) Write(b []byte) (int, error) {
	if len(b) > maxDatagram {
		return 0, errors.New("link: datagram too large")
	}
	buf := binary.BigEndian.AppendUint16(make([]byte, 0, 2+len(b)), uint16(len(b)))
	if _, err := p.Conn.Write(append(buf, b...)); err != nil {
		return 0, err
	}
	return len(b), nil
}

// Datagrams 包装连到目标的 UDP 连接。对方暂时没有在听、数据报太大，都只影响那一个数据报，不结束这条连接。
func Datagrams(c net.Conn) net.Conn { return datagramConn{c} }

type datagramConn struct{ net.Conn }

func (d datagramConn) Read(b []byte) (int, error) {
	for {
		n, err := d.Conn.Read(b)
		if err == nil || errors.Is(err, net.ErrClosed) {
			return n, err
		}
		time.Sleep(10 * time.Millisecond) // 一直报错时不空转；没有数据的由 RelayPackets 关闭
	}
}

func (d datagramConn) Write(b []byte) (int, error) {
	if _, err := d.Conn.Write(b); errors.Is(err, net.ErrClosed) {
		return 0, err
	}
	return len(b), nil
}

// RelayPackets 在两边之间转发数据报，直到一边关闭，或两个方向都没有数据报满 packetIdle。返回时两边都已关闭。
func RelayPackets(a, b net.Conn) {
	start := time.Now()
	var last atomic.Int64
	closeBoth := func() {
		_ = a.Close()
		_ = b.Close()
	}
	stop := make(chan struct{})
	var idle sync.WaitGroup
	idle.Go(func() {
		t := time.NewTimer(packetIdle)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
			}
			left := packetIdle - (time.Since(start) - time.Duration(last.Load()))
			if left <= 0 {
				closeBoth()
				return
			}
			t.Reset(left)
		}
	})
	var wg sync.WaitGroup
	run := func(dst, src net.Conn) {
		defer closeBoth()
		buf := make([]byte, maxDatagram)
		for {
			n, err := src.Read(buf)
			if err != nil {
				return
			}
			last.Store(int64(time.Since(start)))
			if _, err := dst.Write(buf[:n]); err != nil {
				return
			}
		}
	}
	wg.Go(func() { run(a, b) })
	wg.Go(func() { run(b, a) })
	wg.Wait()
	close(stop)
	idle.Wait()
}

// ServePackets 把 pc 收到的数据报按来源地址分开，每个来源作为一条连接交给 serve，在自己的 goroutine 里运行；
// serve 返回后关闭这条连接，同一来源再来的算新的一条。pc 关闭或失效时返回，此时全部 serve 都已结束。
func ServePackets(pc net.PacketConn, serve func(net.Conn)) error {
	var mu sync.Mutex
	var wg sync.WaitGroup
	flows := map[string]*flow{}
	defer wg.Wait()
	defer func() {
		mu.Lock()
		defer mu.Unlock()
		for _, f := range flows {
			_ = f.Close()
		}
	}()
	buf := make([]byte, maxDatagram)
	for failed := 0; ; {
		n, from, err := pc.ReadFrom(buf)
		if err != nil {
			// Windows 在这里报告之前发出的数据报没有人收，端口仍然可用
			if failed++; errors.Is(err, net.ErrClosed) || failed > 20 {
				return err
			}
			time.Sleep(10 * time.Millisecond)
			continue
		}
		failed = 0
		key := from.String()
		mu.Lock()
		f := flows[key]
		if f == nil {
			if len(flows) >= maxFlows {
				mu.Unlock()
				continue
			}
			f = &flow{pc: pc, from: from, in: make(chan []byte, flowQueue), done: make(chan struct{})}
			flows[key] = f
			wg.Go(func() {
				serve(f)
				_ = f.Close()
				mu.Lock()
				delete(flows, key)
				mu.Unlock()
			})
		}
		mu.Unlock()
		select {
		case f.in <- append([]byte(nil), buf[:n]...):
		default:
		}
	}
}

// flow 是 ServePackets 中的一个来源。
type flow struct {
	pc   net.PacketConn
	from net.Addr
	in   chan []byte
	done chan struct{}
	once sync.Once
}

func (f *flow) Read(b []byte) (int, error) {
	select {
	case <-f.done:
		return 0, net.ErrClosed
	default:
	}
	select {
	case p := <-f.in:
		return copy(b, p), nil
	case <-f.done:
		return 0, net.ErrClosed
	}
}

func (f *flow) Write(b []byte) (int, error) {
	select {
	case <-f.done:
		return 0, net.ErrClosed
	default:
	}
	if _, err := f.pc.WriteTo(b, f.from); errors.Is(err, net.ErrClosed) {
		return 0, err
	}
	return len(b), nil
}

func (f *flow) Close() error {
	f.once.Do(func() { close(f.done) })
	return nil
}

func (f *flow) LocalAddr() net.Addr              { return f.pc.LocalAddr() }
func (f *flow) RemoteAddr() net.Addr             { return f.from }
func (f *flow) SetDeadline(time.Time) error      { return nil }
func (f *flow) SetReadDeadline(time.Time) error  { return nil }
func (f *flow) SetWriteDeadline(time.Time) error { return nil }
