package remote

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"time"

	"rsagent/internal/link"
	"rsagent/internal/msg"
	"rsagent/internal/update"
)

// 远程升级（R-012）：把安装文件经通道送到远端，让它安装并重启，重新连上后确认。确认由本程序在后台做，不依赖
// 界面开着；等待确认的版本随远端一起保存，本程序中途重启也会接着做。

// Releases 提供发布清单与文件，*update.Updater 实现它。
type Releases interface {
	Manifest(ctx context.Context) (*update.Manifest, error)
	Fetch(ctx context.Context, url string) (io.ReadCloser, error)
	Status() update.Status
}

// 升级的阶段。
const (
	PhasePreparing  = "preparing"
	PhaseSending    = "sending"
	PhaseConfirming = "confirming"
	PhaseDone       = "done"
	PhaseFailed     = "failed"
)

// UpdateStatus 是一台远端的升级进度，只保留最近一次。
type UpdateStatus struct {
	Phase   string       `json:"phase"`
	Version string       `json:"version,omitempty"`
	Sent    int64        `json:"sent,omitempty"`
	Total   int64        `json:"total,omitempty"`
	Problem *msg.Payload `json:"problem,omitempty"`
}

// 测试时缩短。
var (
	confirmPoll = 3 * time.Second
	confirmWait = update.TrialTime + 5*time.Minute // 含换回旧版本后重新连上的时间
)

func (m *Manager) setUpdate(id string, s UpdateStatus) {
	m.mu.Lock()
	m.updates[id] = s
	m.mu.Unlock()
	m.o.OnChange()
}

func (m *Manager) failUpdate(id, version string, err error) {
	m.o.Log.Warn("updating the remote failed", "remote", id, "version", version, "err", err)
	m.setUpdate(id, UpdateStatus{Phase: PhaseFailed, Version: version, Problem: problemOf(err)})
}

func (s UpdateStatus) busy() bool {
	return s.Phase == PhasePreparing || s.Phase == PhaseSending || s.Phase == PhaseConfirming
}

// StartUpdate 开始升级一台远端，立即返回，进度在 Status 里。
func (m *Manager) StartUpdate(id string) error {
	l := m.link(id)
	if l == nil {
		return msg.RemoteNotOnline()
	}
	l.mu.Lock()
	online, info := l.state == StateOnline, l.info
	l.mu.Unlock()
	switch {
	case !online || info == nil:
		return msg.RemoteNotOnline()
	case info.Update == "":
		return msg.UpdateTooOld()
	case info.Update == link.UpdateBlocked:
		return msg.UpdateNeedsPerson()
	case m.o.Releases == nil:
		return msg.UpdateUnsupported()
	}
	m.mu.Lock()
	if m.updates[id].busy() {
		m.mu.Unlock()
		return msg.UpdateInProgress()
	}
	m.updates[id] = UpdateStatus{Phase: PhasePreparing}
	m.mu.Unlock()
	m.o.OnChange()
	m.background.Go(func() {
		version, err := m.sendUpdate(l, id)
		if err != nil {
			m.failUpdate(id, version, err)
			return
		}
		m.confirmUpdate(id, version)
	})
	return nil
}

// sendUpdate 送去安装文件并让远端安装。
func (m *Manager) sendUpdate(l *peerLink, id string) (version string, err error) {
	ctx, api := l.ctx, l.api()
	defer api.CloseIdleConnections()
	manifest, err := m.o.Releases.Manifest(ctx)
	if err != nil {
		return "", err
	}
	version = manifest.Version
	var need struct{ Files []update.PkgFile }
	if err := call(ctx, api, "POST", "/api/update/offer", manifest, &need); err != nil {
		return version, err
	}
	s := UpdateStatus{Phase: PhaseSending, Version: version}
	for _, f := range need.Files {
		s.Total += f.Size
	}
	m.setUpdate(id, s)
	for _, f := range need.Files {
		body, err := m.o.Releases.Fetch(ctx, f.URL)
		if err != nil {
			return version, err
		}
		last := time.Now()
		err = call(ctx, api, "PUT", "/api/update/file/"+f.SHA256, readFunc(func(p []byte) (int, error) {
			n, err := body.Read(p)
			s.Sent += int64(n)
			if time.Since(last) > 500*time.Millisecond {
				last = time.Now()
				m.setUpdate(id, s)
			}
			return n, err
		}), nil)
		_ = body.Close()
		if err != nil {
			return version, err
		}
	}
	// 先记下来再让它重启：之后即使本程序退出，下次启动也会接着确认
	if err := m.change(id, func(r *Remote, _ []Remote) error { r.Updating = version; return nil }); err != nil {
		return version, err
	}
	err = call(ctx, api, "POST", "/api/update/apply", map[string]int{"confirmWithin": int(update.TrialTime.Seconds())}, nil)
	if err != nil {
		m.clearUpdating(id)
	}
	return version, err
}

func (m *Manager) clearUpdating(id string) {
	_ = m.change(id, func(r *Remote, _ []Remote) error { r.Updating = ""; return nil })
}

// confirmUpdate 等远端以新版本重新连上，然后确认。
func (m *Manager) confirmUpdate(id, version string) {
	m.setUpdate(id, UpdateStatus{Phase: PhaseConfirming, Version: version})
	for end := time.Now().Add(confirmWait); time.Now().Before(end); {
		select {
		case <-m.ctx.Done():
			return // 保留记录，下次启动接着确认
		case <-time.After(confirmPoll):
		}
		l := m.link(id)
		if l == nil {
			continue
		}
		done, err := l.checkUpdate(version)
		if err != nil {
			m.clearUpdating(id)
			m.failUpdate(id, version, err)
			return
		}
		if done {
			m.clearUpdating(id)
			m.o.Log.Info("the remote is updated", "remote", id, "version", version)
			m.setUpdate(id, UpdateStatus{Phase: PhaseDone, Version: version})
			return
		}
	}
	m.clearUpdating(id)
	m.failUpdate(id, version, msg.UpdateNotBack())
}

// checkUpdate 查看远端升级的结果，需要时确认。还没有结果时 done 为假；err 表示升级没有成功。
func (l *peerLink) checkUpdate(version string) (done bool, err error) {
	l.mu.Lock()
	online := l.state == StateOnline
	l.mu.Unlock()
	if !online {
		return false, nil
	}
	ctx, cancel := context.WithTimeout(l.ctx, 20*time.Second)
	defer cancel()
	api := l.api()
	defer api.CloseIdleConnections()
	var st update.Status
	if err := call(ctx, api, "GET", "/api/update/status", nil, &st); err != nil {
		return false, nil // 正在重启
	}
	switch {
	case st.RolledBack == version:
		return false, msg.UpdateRolledBack(version)
	case st.Current == version && st.Trial == nil:
		return true, nil
	case st.Current == version:
		return call(ctx, api, "POST", "/api/update/confirm", nil, nil) == nil, nil
	case st.Trial == nil && !st.Installing && st.Problem != nil && st.PackageManager != "":
		return false, payloadError(*st.Problem) // 套件安装失败，远端没有重启
	}
	return false, nil
}

// api 返回访问远端管理接口的客户端。
func (l *peerLink) api() *http.Client {
	return &http.Client{Transport: l.transport()}
}

// transport 的每条连接都通到远端的管理接口，不看请求里的主机名。
func (l *peerLink) transport() *http.Transport {
	return &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return l.openTarget(ctx, link.Hello{Target: link.TargetWeb})
		},
		DisableCompression: true,
	}
}

// payloadError 把远端发来的错误还原成本机的错误，由本机的界面选择语言。
func payloadError(p msg.Payload) error {
	switch {
	case p.Code == "":
		return errors.New(p.Detail)
	case p.Detail == "":
		return p.Msg
	}
	return p.Msg.With(errors.New(p.Detail))
}

type readFunc func([]byte) (int, error)

func (f readFunc) Read(p []byte) (int, error) { return f(p) }

// call 调用远端的管理接口。body 是 io.Reader 时原样发送，否则按 JSON。远端的错误带着代码返回。
func call(ctx context.Context, c *http.Client, method, path string, body, out any) error {
	var r io.Reader
	switch b := body.(type) {
	case nil:
	case io.Reader:
		r = b
	default:
		data, err := json.Marshal(b)
		if err != nil {
			return err
		}
		r = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://remote"+path, r)
	if err != nil {
		return err
	}
	resp, err := c.Do(req)
	if err != nil {
		if e, ok := errors.AsType[msg.Msg](err); ok {
			return e
		}
		return msg.RemoteUnreachable().With(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		var p msg.Payload
		if json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&p) == nil && (p.Code != "" || p.Detail != "") {
			return payloadError(p)
		}
		return msg.RemoteUnreachable().With(errors.New(resp.Status))
	}
	if out == nil || resp.StatusCode == http.StatusNoContent {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}
