package bridge

import (
	"crypto/rand"
	"encoding/binary"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"rsagent/internal/platform"
)

// 流量的监看（R-016）。记录按累计字节数编号，存在一份共用的历史里，每个监看者只记住自己读到哪里：短暂停顿后
// 能追上，断线重连能接着读。落后到超出历史时跳到最近的内容，中间合成一条缺失记录。串口的读写从不等监看者。

// Dir 是数据方向。
type Dir byte

const (
	DirRX    Dir = 0 // 串口 → 外（设备输出）
	DirTX    Dir = 1 // TCP 客户端 → 串口
	DirTXWeb Dir = 2 // 网页终端 → 串口
	DirRXWeb Dir = 3 // 网页终端 → TCP 客户端（模拟设备输出）
	DirGap   Dir = 4 // 不是流量：这里缺了一段，Data 是缺失的字节数（8 字节，大端）
)

// Chunk 是一次读写的数据，带方向与时间，供网页终端监看。
type Chunk struct {
	Dir  Dir
	Time time.Time
	Data []byte
	pos  int64 // 在它之前的累计字节数
}

const (
	chunkCost    = 96       // 每条记录本身占用的内存，零碎的数据主要花在这上面
	recentBytes  = 64 << 10 // 刚打开监看，或落后太多要跳过时，从最近这么多内容开始
	recentChunks = 4096
)

// historyLimit 是每个串口的历史占用内存的上限。
func historyLimit() int {
	if platform.OpenWrt() {
		return 256 << 10
	}
	return 1 << 20
}

// tap 按发生顺序保存最近的双向流量。
type tap struct {
	id    string // 换了 id 说明编号重新开始，不能续读
	limit int

	mu      sync.Mutex
	hist    []Chunk
	cost    int
	total   int64
	readers map[*Reader]struct{}
}

func newTap() *tap {
	return &tap{id: rand.Text(), limit: historyLimit(), readers: map[*Reader]struct{}{}}
}

// publish 复制 p 后记录，并通知监看者。
func (t *tap) publish(d Dir, p []byte) {
	if len(p) == 0 {
		return
	}
	c := Chunk{Dir: d, Data: append([]byte(nil), p...)}
	t.mu.Lock()
	defer t.mu.Unlock()
	c.Time, c.pos = time.Now(), t.total
	t.total += int64(len(p))
	t.hist = append(t.hist, c)
	t.cost += len(p) + chunkCost
	drop := 0
	for drop < len(t.hist)-1 && t.cost > t.limit {
		t.cost -= len(t.hist[drop].Data) + chunkCost
		drop++
	}
	// 切片前移即可：底层数组用满后 append 会重新分配，只复制仍在用的部分。丢掉的数据先放开，不等到那时
	clear(t.hist[:drop])
	t.hist = t.hist[drop:]
	for r := range t.readers {
		select {
		case r.ready <- struct{}{}:
		default:
		}
	}
}

// recent 返回最近一段内容的起点。
func (t *tap) recent() int {
	i, n := len(t.hist), 0
	for i > 0 && len(t.hist)-i < recentChunks {
		if n += len(t.hist[i-1].Data); n > recentBytes && i < len(t.hist) {
			break
		}
		i--
	}
	return i
}

// follow 开始监看。from 是上次读到的位置（见 Reader.Position），为空或已不适用时从最近的内容开始。
func (t *tap) follow(from string) *Reader {
	r := &Reader{t: t, ready: make(chan struct{}, 1)}
	t.mu.Lock()
	defer t.mu.Unlock()
	id, pos, _ := strings.Cut(from, ":")
	if n, err := strconv.ParseInt(pos, 10, 64); err == nil && id == t.id && n >= 0 && n <= t.total {
		r.next, r.Resumed = n, true
	} else if i := t.recent(); i < len(t.hist) {
		r.next = t.hist[i].pos
	}
	t.readers[r] = struct{}{}
	return r
}

func (t *tap) count() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.readers)
}

// Reader 是一个监看者。Next 只能由一个 goroutine 调用。
type Reader struct {
	Resumed bool // 接着上次的位置，之前的内容没有断

	t      *tap
	next   int64
	ready  chan struct{}
	closed func()
}

// Log 与 Position 合成 "Log:Position"，即下次 Follow 的 from。
func (r *Reader) Log() string     { return r.t.id }
func (r *Reader) Position() int64 { return r.next }

// Ready 在有新内容时可读。先用 Next 读到没有为止，再等它。
func (r *Reader) Ready() <-chan struct{} { return r.ready }

// Next 返回接下来的内容，合计达到 limit 字节为止，没有时为空。缺了一段时，第一条是 DirGap。
func (r *Reader) Next(limit int) (out []Chunk) {
	t := r.t
	t.mu.Lock()
	defer t.mu.Unlock()
	if r.next >= t.total {
		return nil
	}
	i := sort.Search(len(t.hist), func(i int) bool { return t.hist[i].pos >= r.next })
	if t.hist[0].pos > r.next {
		i = t.recent()
	}
	at, when := t.total, time.Now()
	if i < len(t.hist) {
		at, when = t.hist[i].pos, t.hist[i].Time
	}
	if at > r.next {
		out = append(out, Chunk{Dir: DirGap, Time: when, Data: binary.BigEndian.AppendUint64(nil, uint64(at-r.next)), pos: r.next})
		r.next = at
	}
	for n := 0; i < len(t.hist) && n < limit; i++ {
		c := t.hist[i]
		out = append(out, c)
		n += len(c.Data)
		r.next = c.pos + int64(len(c.Data))
	}
	return out
}

// Close 结束监看。
func (r *Reader) Close() {
	r.t.mu.Lock()
	delete(r.t.readers, r)
	r.t.mu.Unlock()
	if r.closed != nil {
		r.closed()
	}
}
