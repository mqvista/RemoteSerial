package web

import (
	"context"
	"testing"
	"time"

	"rsagent/internal/deploy"
	"rsagent/internal/msg"
)

// 下载时取消就不安装；开始安装后取消不起作用；再次发起的等同一次。
func TestDriverInstall(t *testing.T) {
	var d driverInstall
	wait := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(5 * time.Second); !ok(); time.Sleep(time.Millisecond) {
			if time.Now().After(end) {
				t.Fatal("timed out: " + what)
			}
		}
	}
	results := make(chan deploy.Result, 2)
	installs, release := make(chan struct{}, 2), make(chan struct{})
	start := func(fetch func(context.Context, func(int64, int64)) error) {
		go func() {
			results <- d.install(fetch, func() deploy.Result {
				installs <- struct{}{}
				<-release
				return deploy.Result{OK: true}
			}, func() {})
		}()
	}
	start(func(ctx context.Context, progress func(int64, int64)) error {
		progress(40, 100)
		<-ctx.Done()
		return msg.UpdateCanceled()
	})
	wait("progress", func() bool { p := d.progress(); return p != nil && p.Received == 40 && p.Total == 100 })
	d.stop()
	if r := <-results; r.OK || r.Problem == nil || r.Problem.Code != msg.UpdateCanceled().Code {
		t.Errorf("canceled: %+v", r)
	}
	if len(installs) != 0 || d.progress() != nil {
		t.Error("still installing after the download was canceled")
	}

	fetch := func(context.Context, func(int64, int64)) error { return nil }
	start(fetch)
	<-installs
	start(fetch)
	d.stop()
	if p := d.progress(); p == nil || !p.Installing {
		t.Errorf("progress while installing: %+v", p)
	}
	time.Sleep(50 * time.Millisecond)
	close(release)
	for range 2 {
		if r := <-results; !r.OK {
			t.Errorf("installed: %+v", r)
		}
	}
	if len(installs) != 0 {
		t.Error("installed twice at the same time")
	}
}
