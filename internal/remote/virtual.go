package remote

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"sync"

	"rsagent/internal/link"
	"rsagent/internal/msg"
	"rsagent/internal/rfc2217"
	"rsagent/internal/vserial"
)

// virtual 是远端一个串口在本机的虚拟串口，或接到本机的一个 USB 设备（usb.go）。
// 远端离线时虚拟串口仍在，恢复后程序不必重新打开。
type virtual struct {
	l      *peerLink
	f      Forward
	cancel context.CancelFunc
	done   chan struct{}

	mu      sync.Mutex
	name    string // 系统分配的串口名
	open    bool   // 有程序打开着；USB 设备：已接上
	missing error  // 没有虚拟串口、没有接上 USB 设备的原因
	problem error  // 最近一次连接远端串口的失败
}

// setVirtuals 让虚拟串口与接到本机的 USB 设备与清单一致。
func (l *peerLink) setVirtuals(list []Forward) {
	want := map[string]Forward{}
	for _, f := range list {
		if f.Virtual {
			want[f.key()] = f
		}
	}
	l.mu.Lock()
	var stale []*virtual
	for k, v := range l.virtuals {
		if _, ok := want[k]; ok {
			delete(want, k)
			continue
		}
		stale = append(stale, v)
		delete(l.virtuals, k)
	}
	l.mu.Unlock()
	for _, v := range stale {
		v.cancel()
		<-v.done
	}
	for k, f := range want {
		ctx, cancel := context.WithCancel(l.ctx)
		v := &virtual{l: l, f: f, cancel: cancel, done: make(chan struct{})}
		l.mu.Lock()
		l.virtuals[k] = v
		l.mu.Unlock()
		run := v.run
		if f.Target == link.TargetUSB {
			run = v.runUSB
		}
		go func() {
			defer close(v.done)
			run(ctx)
		}()
	}
}

func (l *peerLink) fillVirtual(s *ForwardStatus) {
	l.mu.Lock()
	v := l.virtuals[s.key()]
	l.mu.Unlock()
	if v == nil {
		return
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	s.VirtualPort, s.VirtualOpen = v.name, v.open
	switch {
	case v.missing != nil:
		s.VirtualProblem = problemOf(v.missing)
	case v.open:
		s.VirtualProblem = problemOf(v.problem)
	}
}

func (v *virtual) set(change func()) {
	v.mu.Lock()
	change()
	v.mu.Unlock()
	v.l.m.o.OnChange()
}

func (v *virtual) run(ctx context.Context) {
	vserial.Run(ctx, vserial.Options{
		Name:   strings.TrimSpace("RemoteSerial " + v.f.Name),
		Serial: virtualSerial(v.l.saved.ID, v.f.Device),
		Log:    v.l.m.o.Log.With("remote", v.l.saved.ID, "serial", v.f.Device),
		Open: func(ctx context.Context, onModem func(rfc2217.ModemStatus)) (vserial.Remote, error) {
			c, err := v.l.openTarget(ctx, link.Hello{Target: link.TargetSerial, ID: v.f.Device, Form: link.FormControl})
			if err != nil {
				return nil, err
			}
			r, err := rfc2217.NewClient(c, onModem)
			if err != nil {
				_ = c.Close()
				return nil, msg.RemoteUnreachable().With(err)
			}
			return r, nil
		},
		OnUse: func(open bool, err error) { v.set(func() { v.open, v.problem = open, err }) },
	}, func(name string, err error) {
		v.set(func() { v.name, v.missing = name, err })
	})
	v.set(func() { v.name, v.open = "", false })
}

// virtualSerial 是虚拟设备的 USB 序列号。同一台远端的同一个串口始终相同，系统据此沿用原来的 COM 号。
func virtualSerial(remote, device string) string {
	sum := sha256.Sum256([]byte(remote + "/" + device))
	return "RS" + strings.ToUpper(hex.EncodeToString(sum[:6]))
}
