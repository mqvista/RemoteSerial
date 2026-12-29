package bridge

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"testing"

	"rsagent/internal/config"
)

// drain 读到没有为止，返回全部内容与缺失的字节数。
func drain(r *Reader) (data []byte, missed int64, gaps int) {
	for {
		list := r.Next(1 << 10)
		if len(list) == 0 {
			return
		}
		for _, c := range list {
			if c.Dir == DirGap {
				missed += int64(binary.BigEndian.Uint64(c.Data))
				gaps++
			} else {
				data = append(data, c.Data...)
			}
		}
	}
}

func from(r *Reader) string { return fmt.Sprintf("%s:%d", r.Log(), r.Position()) }

func TestTapHistoryAndOrder(t *testing.T) {
	tp := newTap()
	tp.publish(DirRX, []byte("hello"))
	tp.publish(DirTX, []byte("AT\r"))
	buf := []byte("x")
	tp.publish(DirTXWeb, buf)
	buf[0] = 'y' // publish 必须复制数据

	r := tp.follow("")
	defer r.Close()
	hist := r.Next(1 << 20)
	if len(hist) != 3 || hist[0].Dir != DirRX || hist[1].Dir != DirTX || hist[2].Dir != DirTXWeb {
		t.Fatalf("history = %+v", hist)
	}
	if string(hist[2].Data) != "x" {
		t.Fatalf("data not copied: %q", hist[2].Data)
	}
	if hist[1].Time.Before(hist[0].Time) || hist[2].Time.Before(hist[1].Time) {
		t.Fatal("timestamps out of order")
	}
	if len(r.Next(1)) != 0 {
		t.Fatal("history sent twice")
	}
	tp.publish(DirRX, []byte("live"))
	<-r.Ready()
	if c := r.Next(1); len(c) != 1 || c[0].Dir != DirRX || string(c[0].Data) != "live" {
		t.Fatalf("live = %+v", c)
	}
	if tp.count() != 1 {
		t.Fatalf("count = %d", tp.count())
	}
}

// 停顿后追上：没有超出历史就一个字节也不缺，哪怕全是零碎的数据。
func TestTapCatchesUp(t *testing.T) {
	tp := newTap()
	r := tp.follow("")
	var want []byte
	for i := range 5000 { // 原来的队列只有 256 条
		p := []byte{byte(i), byte(i >> 8)}
		want = append(want, p...)
		tp.publish(DirRX, p)
	}
	if got, missed, _ := drain(r); missed != 0 || !bytes.Equal(got, want) {
		t.Fatalf("%d of %d bytes, %d missed", len(got), len(want), missed)
	}
}

// 超出历史时只标一处缺失，字节数准确，之后的内容完整。
func TestTapGap(t *testing.T) {
	tp := newTap()
	tp.limit = 256 << 10
	tp.publish(DirRX, []byte("seen"))
	r := tp.follow("")
	head, _, _ := drain(r)
	all := head
	for i := range 3000 {
		p := bytes.Repeat([]byte{byte(i)}, 1+i%700)
		all = append(all, p...)
		tp.publish(Dir(i%2), p)
	}
	if tp.cost > tp.limit {
		t.Fatalf("the history takes %d bytes, limit %d", tp.cost, tp.limit)
	}
	first := r.Next(1)
	if len(first) == 0 || first[0].Dir != DirGap || first[0].Time.IsZero() {
		t.Fatalf("no gap reported: %+v", first)
	}
	missed := int64(binary.BigEndian.Uint64(first[0].Data))
	var got []byte
	for _, c := range first[1:] {
		got = append(got, c.Data...)
	}
	rest, more, _ := drain(r)
	got = append(got, rest...)
	if more != 0 || int64(len(head))+missed+int64(len(got)) != int64(len(all)) || !bytes.HasSuffix(all, got) {
		t.Fatalf("head %d + missed %d + got %d, want %d; %d more missed", len(head), missed, len(got), len(all), more)
	}
	// 单块超过上限时仍保留最新一块
	tp.publish(DirRX, bytes.Repeat([]byte("b"), tp.limit+1))
	if len(tp.hist) != 1 {
		t.Fatalf("oversized: %d chunks", len(tp.hist))
	}
	if got, missed, _ := drain(r); missed != 0 || len(got) != tp.limit+1 {
		t.Fatalf("oversized: %d bytes, %d missed", len(got), missed)
	}
}

// 断线重连：不重复也不漏；期间超出历史的标出缺失；历史重新开始的不冒充接上了。
func TestTapResume(t *testing.T) {
	tp := newTap()
	tp.publish(DirRX, []byte("one "))
	r := tp.follow("")
	drain(r)
	r.Close()
	tp.publish(DirRX, []byte("two "))
	tp.publish(DirTX, []byte("three"))
	r = tp.follow(from(r))
	if got, missed, _ := drain(r); !r.Resumed || string(got) != "two three" || missed != 0 {
		t.Fatalf("resumed %v, got %q, missed %d", r.Resumed, got, missed)
	}
	// 已经读到最后，之后没有新内容
	if r = tp.follow(from(r)); !r.Resumed || len(r.Next(1)) != 0 {
		t.Fatal("sent something again after resuming at the end")
	}
	at := from(r)
	for range 40 {
		tp.publish(DirRX, make([]byte, 64<<10))
	}
	r = tp.follow(at)
	if got, missed, gaps := drain(r); !r.Resumed || gaps != 1 || int64(len(got))+missed != 40*64<<10 {
		t.Fatalf("resumed %v, got %d, missed %d in %d gaps", r.Resumed, len(got), missed, gaps)
	}
	other := newTap()
	other.publish(DirRX, bytes.Repeat([]byte("x"), 100))
	for _, bad := range []string{at, other.id + ":101", other.id + ":-1", other.id, ":", "x:y"} {
		r := other.follow(bad)
		if got, missed, _ := drain(r); r.Resumed || len(got) != 100 || missed != 0 {
			t.Errorf("%q: resumed %v, got %d, missed %d", bad, r.Resumed, len(got), missed)
		}
	}
}

// 刚打开时只补最近的一段，不把整份历史都发过去。
func TestTapStartsFromRecent(t *testing.T) {
	tp := newTap()
	for range 200 {
		tp.publish(DirRX, make([]byte, 1<<10))
	}
	if got, missed, _ := drain(tp.follow("")); len(got) != recentBytes || missed != 0 {
		t.Fatalf("got %d, missed %d", len(got), missed)
	}
}

// 改了串口设置后桥接会重建，监看的人与历史都不受影响。
func TestTapSurvivesNewSettings(t *testing.T) {
	m := testManager(t, &fakeDevice{present: true}, nil)
	b, _ := m.Get("b1")
	r := b.Follow("")
	b.tap.publish(DirRX, []byte("before "))
	cfg := b.cfg
	cfg.Baud = 115200
	m.Apply([]config.Bridge{cfg})
	nb, _ := m.Get("b1")
	if nb == b {
		t.Fatal("the bridge was not rebuilt")
	}
	nb.tap.publish(DirRX, []byte("after"))
	if got, missed, _ := drain(r); string(got) != "before after" || missed != 0 {
		t.Fatalf("got %q, missed %d", got, missed)
	}
	if n := nb.Status().Viewers; n != 1 {
		t.Fatalf("viewers = %d", n)
	}
}
