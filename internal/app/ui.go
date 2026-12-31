package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"rsagent/internal/buildinfo"
	"rsagent/internal/config"
	"rsagent/internal/deploy"
	"rsagent/internal/i18n"
	"rsagent/internal/shell"
	"rsagent/internal/update"
)

// RunUI 以桌面模式运行：主 goroutine 跑托盘与窗口，后台的看护循环保证本机总有一个 core 可用。
//
// 规则：
//   - 本机已有带壳的实例：唤起它的窗口后退出，实现单实例。
//   - 本机有 core 在响应（服务或别的 run 进程）：只跑壳。
//   - 没有 core 响应，且服务未安装或已停止：在本进程启动 core。
//   - 本进程 core 因服务接管而退位后，壳继续运行并连接服务；服务再被卸载或停止时，看护循环会重新起 core。
func RunUI(ctx context.Context, o Options) error {
	paths := config.ResolvePaths(o.DataDir)
	if err := paths.Ensure(); err != nil {
		return fmt.Errorf("create data directory %s: %w", paths.DataDir, err)
	}
	cfg, _, err := config.Load(paths.ConfigFile)
	if err != nil {
		return err
	}
	// 托盘与窗口菜单的语言；core 作为服务运行时，壳会从状态接口跟随它的语言。
	i18n.SetLang(i18n.Resolve(cfg.Language))
	listen := cfg.Listen
	if o.Listen != "" {
		listen = o.Listen
	}
	// 更新后的重启：之前窗口开着就再打开，收在托盘里就不打开，不看启动参数
	if v := os.Getenv(windowEnv); v != "" {
		_ = os.Unsetenv(windowEnv)
		o.Background = v == "0"
	}
	absent := false
	if o.Background {
		// 登录后启动：已有带壳的实例就什么也不做，不去唤起它的窗口
		if coreResponds(listen) && hasShell(listen) {
			return nil
		}
	} else {
		state := probeCore(listen)
		if state == coreWithShell {
			return nil
		}
		absent = state == coreNone
	}
	update.CleanupApplied(paths.DataDir, buildinfo.Version)
	go func() { // 没有权限修改时照旧，不影响使用
		_ = deploy.RefreshTask(deploy.Options{ExePath: currentExe(), DataDir: paths.DataDir, Listen: listen})
	}()

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	sh := shell.New(shell.Options{Listen: listen, DataDir: paths.DataDir, Background: o.Background})
	sup := &supervisor{opts: o, listen: listen, dataDir: paths.DataDir, show: sh.Open, quit: sh.Quit, visible: sh.Visible}
	go sup.loop(ctx, absent)

	err = sh.Run(ctx)
	cancel()
	sup.wait(5 * time.Second)
	if sup.restartRequested.Load() {
		// 端口和串口都已释放，再拉起新版本；新实例会等本进程退出。
		if rerr := update.RestartSelf(); rerr != nil {
			return fmt.Errorf("restart failed: %w", rerr)
		}
	}
	return err
}

// windowEnv 告诉重启后的程序窗口之前是否开着：1 或 0。
const windowEnv = "RSAGENT_WINDOW"

// supervisor 负责按需启动和回收本进程内的 core，以及在只跑壳时跟随服务的版本自更新。
type supervisor struct {
	opts    Options
	listen  string
	dataDir string
	show    func()
	quit    func()
	visible func() (visible, known bool)

	restartRequested atomic.Bool
	selfUpdateTried  map[string]bool // 已尝试过自更新的 core 版本，避免反复

	mu         sync.Mutex
	cancelCore context.CancelFunc
	coreDone   chan error
}

// restart 让 RunUI 退出后重新启动本程序，用于应用更新。
func (s *supervisor) restart() {
	if v, known := s.visible(); known {
		_ = os.Setenv(windowEnv, map[bool]string{true: "1", false: "0"}[v])
	}
	s.restartRequested.Store(true)
	s.quit()
}

// followCoreVersion 在只跑壳时检查 core 的版本：core 已经更新（服务模式下由服务自己替换）
// 而本程序还是旧版本时，用同一份已下载的程序替换自己并重启。
func (s *supervisor) followCoreVersion() {
	v := coreVersion(s.listen)
	if v == "" || v == buildinfo.Version {
		return
	}
	if _, trial := update.ReadTrial(s.dataDir); trial {
		return // 新版本还没有得到确认，可能换回
	}
	if s.selfUpdateTried == nil {
		s.selfUpdateTried = map[string]bool{}
	}
	if s.selfUpdateTried[v] {
		return
	}
	s.selfUpdateTried[v] = true
	p, _, binSum, ok := update.PendingBinary(s.dataDir)
	if !ok || p.Version != v {
		return
	}
	exe := currentExe()
	if sum, err := update.FileSHA256(exe); err == nil && strings.EqualFold(sum, binSum) {
		// 文件已是新版本，只是还没重启
		s.restart()
		return
	}
	res := deploy.Execute(deploy.Options{ExePath: exe, DataDir: s.dataDir, Listen: s.listen}, deploy.ActionUpdateApply)
	if !res.OK {
		return
	}
	s.restart()
}

// loop 的 absent 表示刚确认过没有 core，第一轮不再探测。
func (s *supervisor) loop(ctx context.Context, absent bool) {
	missingSince := time.Time{}
	const fallbackAfter = 8 * time.Second
	first := true
	for {
		if ctx.Err() != nil {
			return
		}
		s.reapCore()
		if !s.coreRunning() {
			if !(first && absent) && coreResponds(s.listen) {
				missingSince = time.Time{}
				s.followCoreVersion()
			} else {
				if missingSince.IsZero() {
					missingSince = time.Now()
				}
				// 首次启动不等；之后等一段时间，给服务崩溃自动重启留出余地。
				if first || time.Since(missingSince) >= fallbackAfter {
					if s.shouldStartCore() {
						s.startCore(ctx)
						missingSince = time.Time{}
					}
				}
			}
		}
		first = false
		select {
		case <-ctx.Done():
			return
		case <-time.After(3 * time.Second):
		}
	}
}

func currentExe() string {
	exe, _ := os.Executable()
	if p, err := filepath.EvalSymlinks(exe); err == nil {
		exe = p
	}
	return exe
}

// shouldStartCore 判断没有 core 响应时是否该由本进程来起：服务未安装或已停止才起。
func (s *supervisor) shouldStartCore() bool {
	st := deploy.GetStatus(deploy.Options{ExePath: currentExe(), DataDir: s.dataDir, Listen: s.listen})
	if st.Service.Installed && st.Service.Running {
		return false
	}
	return true
}

func (s *supervisor) coreRunning() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cancelCore != nil
}

// reapCore 回收已退出的 core（例如服务接管后退位）。
func (s *supervisor) reapCore() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.coreDone == nil {
		return
	}
	select {
	case <-s.coreDone:
		s.cancelCore = nil
		s.coreDone = nil
	default:
	}
}

func (s *supervisor) startCore(ctx context.Context) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cancelCore != nil {
		return
	}
	cctx, cancel := context.WithCancel(ctx)
	o := s.opts
	o.Mode = "standalone"
	o.ShowUI = s.show
	o.Handoff = cancel
	o.Restart = s.restart
	o.Quit = s.quit
	done := make(chan error, 1)
	go func() { done <- Run(cctx, o) }()
	s.cancelCore = cancel
	s.coreDone = done
}

func (s *supervisor) wait(timeout time.Duration) {
	s.mu.Lock()
	cancel := s.cancelCore
	done := s.coreDone
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if done != nil {
		select {
		case <-done:
		case <-time.After(timeout):
		}
	}
}

// localClient 访问本机的 core。Windows 会反复重试被拒绝的连接，不限制的话没有 core 时要等约两秒。
func localClient(timeout time.Duration) *http.Client {
	return &http.Client{Timeout: timeout, Transport: &http.Transport{
		DialContext:       (&net.Dialer{Timeout: 300 * time.Millisecond}).DialContext,
		DisableKeepAlives: true,
	}}
}

type coreState int

const (
	coreNone      coreState = iota // 端口无人监听
	coreHeadless                   // 有 core 但没有壳（服务模式或 run 子命令）
	coreWithShell                  // 有带壳的实例，且已唤起其窗口
)

// hasShell 判断本机 core 是否已有带壳的实例（单进程模式下壳与 core 在同一进程）。
func hasShell(listen string) bool {
	client := localClient(2 * time.Second)
	resp, err := client.Get("http://" + listen + "/api/deploy/status")
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	var st struct {
		HasShell bool `json:"hasShell"`
	}
	return json.NewDecoder(resp.Body).Decode(&st) == nil && st.HasShell
}

// probeCore 用 POST /api/ui/show 探测：200 表示已有壳并已唤起窗口，404 表示只有 core。
func probeCore(listen string) coreState {
	client := localClient(2 * time.Second)
	resp, err := client.Post("http://"+listen+"/api/ui/show", "application/json", nil)
	if err != nil {
		return coreNone
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		return coreWithShell
	}
	return coreHeadless
}

func coreResponds(listen string) bool {
	client := localClient(1500 * time.Millisecond)
	resp, err := client.Get("http://" + listen + "/api/version")
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

// coreVersion 读取本机 core 的版本号，失败返回空。
func coreVersion(listen string) string {
	client := localClient(1500 * time.Millisecond)
	resp, err := client.Get("http://" + listen + "/api/version")
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	var v struct {
		Version string `json:"version"`
	}
	if json.NewDecoder(resp.Body).Decode(&v) != nil {
		return ""
	}
	return v.Version
}
