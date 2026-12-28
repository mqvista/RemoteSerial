package web

import (
	"context"
	"net/http"
	"sync"
	"time"

	"rsagent/internal/deploy"
	"rsagent/internal/msg"
)

// driverInstall 是一个驱动或组件的下载与安装，action 是安装的动作。页面重新载入后再次发起的，接着等同一次。
type driverInstall struct {
	action string

	mu   sync.Mutex
	run  *driverRun
	last time.Time // 上次推送进度
}

type driverRun struct {
	cancel context.CancelFunc
	ended  bool // 已经取消，正在收尾
	done   chan struct{}
	result deploy.Result // done 关闭后有效
	view   DriverProgress
}

// DriverProgress 是进行中的安装。
type DriverProgress struct {
	Received   int64 `json:"received"`
	Total      int64 `json:"total"`      // 0 表示不知道
	Installing bool  `json:"installing"` // 已下载完，不能再取消
}

func (d *driverInstall) progress() *DriverProgress {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.run == nil {
		return nil
	}
	v := d.run.view
	return &v
}

// install 下载并安装，等到完成。不随请求结束：页面离开后继续。
func (d *driverInstall) install(fetch func(context.Context, func(received, total int64)) error, install func() deploy.Result, notify func()) deploy.Result {
	d.mu.Lock()
	for d.run != nil && d.run.ended { // 等取消的那次收尾，再重新开始
		old := d.run
		d.mu.Unlock()
		<-old.done
		d.mu.Lock()
	}
	run := d.run
	if run == nil {
		ctx, cancel := context.WithCancel(context.Background())
		run = &driverRun{cancel: cancel, done: make(chan struct{})}
		d.run = run
		go func() {
			defer cancel()
			err := fetch(ctx, func(received, total int64) {
				d.mu.Lock()
				run.view.Received, run.view.Total = received, total
				due := time.Since(d.last) > 200*time.Millisecond
				if due {
					d.last = time.Now()
				}
				d.mu.Unlock()
				if due {
					notify()
				}
			})
			d.mu.Lock()
			if err == nil && run.ended { // 刚下载完就取消了
				err = msg.UpdateCanceled()
			}
			run.view.Installing = err == nil
			d.mu.Unlock()
			if err != nil {
				run.result = deploy.Result{Action: d.action, Problem: msg.ProblemOf(err), Time: time.Now()}
			} else {
				notify()
				run.result = install()
			}
			d.mu.Lock()
			d.run = nil
			d.mu.Unlock()
			close(run.done)
			notify()
		}()
	}
	d.mu.Unlock()
	<-run.done
	return run.result
}

// stop 取消下载；已经开始安装的不受影响。
func (d *driverInstall) stop() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.run != nil && !d.run.view.Installing {
		d.run.ended = true
		d.run.cancel()
	}
}

// driverFor 返回一个安装动作的下载，不是这类动作时为空。
func (s *Server) driverFor(action string) *driverInstall {
	switch action {
	case s.driver.action:
		return &s.driver
	case s.usbipd.action:
		return &s.usbipd
	}
	return nil
}

// POST /api/deploy/{action}/cancel
func (s *Server) handleDriverCancel(w http.ResponseWriter, r *http.Request) {
	d := s.driverFor(r.PathValue("action"))
	if d == nil {
		writeErr(w, http.StatusNotFound, msg.RequestUnknownAction())
		return
	}
	d.stop()
	writeJSON(w, http.StatusOK, map[string]any{})
}
