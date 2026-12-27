package update

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"rsagent/internal/msg"
)

// 试运行（R-012）：远程升级后，新版本要在期限内得到确认，否则换回旧版本。
//
// 旧程序、旧配置与看守用的副本放在 update\rollback 下，trial.json 是凭据：确认就是删掉它，到期就是看守把
// 它改名。两者只有一个能成功，不会出现刚确认又被换回。

const (
	// TrialTime 是默认的确认期限。
	TrialTime = 5 * time.Minute
	// JoinTime 是新版本启动的期限：到时还没有启动成功，就不必等满确认的期限。
	JoinTime   = time.Minute
	trialAlive = 10 * time.Second // 看守这么久没有动静就认为已经不在
)

// Trial 是一次试运行。
type Trial struct {
	From     string    `json:"from"`
	To       string    `json:"to"`
	Deadline time.Time `json:"deadline"`
	Files    []Saved   `json:"files"`

	// 换回后怎么重新启动
	Unit    string   `json:"unit,omitempty"`    // 由这个 systemd 单元管理
	Service bool     `json:"service,omitempty"` // 由其他服务管理器管理
	Exe     string   `json:"exe"`               // 都不是时直接运行
	Args    []string `json:"args,omitempty"`
	Dir     string   `json:"dir,omitempty"`
	Listen  string   `json:"listen,omitempty"` // 本机管理界面的地址，用来请新版本自己退出
}

// Saved 是一份备份。
type Saved struct {
	Path string `json:"path"`
	Copy string `json:"copy"`
}

func rollbackDir(dataDir string) string    { return filepath.Join(Dir(dataDir), "rollback") }
func trialPath(dataDir string) string      { return filepath.Join(rollbackDir(dataDir), "trial.json") }
func trialAlivePath(dataDir string) string { return filepath.Join(rollbackDir(dataDir), "watching") }
func trialPIDPath(dataDir string) string   { return filepath.Join(rollbackDir(dataDir), "pid") }
func rolledBackPath(dataDir string) string { return filepath.Join(Dir(dataDir), "rolled-back") }
func trialWatcher(dataDir string) string {
	return filepath.Join(rollbackDir(dataDir), "rsagent"+exeSuffix())
}

// BeginTrial 备份 programs（程序文件，或 macOS 的 .app）与配置，写下凭据，并启动看守。看守确实在运行才返回成功：
// 没有它就不能动程序文件。
func BeginTrial(dataDir string, t Trial, within time.Duration, programs []string, configFile string) error {
	if _, ok := ReadTrial(dataDir); ok {
		return msg.UpdateInProgress() // 再来一次会覆盖还用得着的备份
	}
	dir := rollbackDir(dataDir)
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	_ = os.Remove(rolledBackPath(dataDir))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	for i, p := range append(programs, configFile) {
		s := Saved{Path: p, Copy: filepath.Join(dir, strconv.Itoa(i)+filepath.Ext(p))}
		if err := saveCopy(p, s.Copy); err != nil {
			return err
		}
		t.Files = append(t.Files, s)
	}
	if err := copyFile(t.Exe, trialWatcher(dataDir)); err != nil {
		return err
	}
	t.Deadline = time.Now().Add(within)
	data, err := json.MarshalIndent(t, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(trialPath(dataDir), data, 0o600); err != nil {
		return err
	}
	if err := startWatcher(dataDir, t); err != nil {
		CancelTrial(dataDir)
		return err
	}
	return nil
}

// 测试时替换。
var (
	spawn    = spawnWatcher
	joinTime = JoinTime
)

// startWatcher 用旧程序的副本运行看守，并等它开始工作。
func startWatcher(dataDir string, t Trial) error {
	_ = os.Remove(trialAlivePath(dataDir))
	args := []string{"update-watch", "--data-dir", dataDir}
	if t.Listen != "" {
		args = append(args, "--listen", t.Listen)
	}
	if err := spawn(trialWatcher(dataDir), args, t); err != nil {
		return err
	}
	for range 100 {
		if watcherAlive(dataDir) {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return errors.New("the rollback process did not start")
}

func watcherAlive(dataDir string) bool {
	fi, err := os.Stat(trialAlivePath(dataDir))
	return err == nil && time.Since(fi.ModTime()) < trialAlive
}

// ReadTrial 返回进行中的试运行。
func ReadTrial(dataDir string) (Trial, bool) {
	var t Trial
	data, err := os.ReadFile(trialPath(dataDir))
	return t, err == nil && json.Unmarshal(data, &t) == nil
}

// CancelTrial 在替换没有做成时撤销试运行。
func CancelTrial(dataDir string) { _ = os.Remove(trialPath(dataDir)) }

// ConfirmTrial 确认 version 运行正常，留下新版本。
func ConfirmTrial(dataDir, version string) error {
	t, ok := ReadTrial(dataDir)
	if !ok || t.To != version {
		return msg.UpdateNoTrial()
	}
	if err := os.Remove(trialPath(dataDir)); err != nil {
		return msg.UpdateNoTrial()
	}
	return nil
}

// JoinTrial 由刚启动的程序调用。自己就是试运行的版本时记下进程号；看守不在了（电脑重启过）就补上。
// 没有试运行时清掉上次的备份。
func JoinTrial(dataDir, current string) error {
	t, ok := ReadTrial(dataDir)
	if !ok {
		_ = os.RemoveAll(rollbackDir(dataDir)) // 看守可能还没退出，删不掉的下次再删
		return nil
	}
	if t.To != current {
		return nil
	}
	if err := os.WriteFile(trialPIDPath(dataDir), []byte(strconv.Itoa(os.Getpid())), 0o600); err != nil {
		return err
	}
	if watcherAlive(dataDir) {
		return nil
	}
	return startWatcher(dataDir, t)
}

// WatchTrial 是看守：等到确认，或到期后停下新版本、恢复文件，再用 start 启动旧版本。
func WatchTrial(dataDir string, stop, start func(Trial) error) error {
	t, ok := ReadTrial(dataDir)
	if !ok {
		return nil
	}
	// 之后按经过的时间计，不受校时影响
	end := time.Now().Add(min(max(time.Until(t.Deadline), 0), time.Hour))
	join := time.Now().Add(joinTime)
	for {
		if err := os.WriteFile(trialAlivePath(dataDir), nil, 0o600); err != nil {
			return err
		}
		if _, err := os.Stat(trialPath(dataDir)); errors.Is(err, os.ErrNotExist) {
			return nil // 已确认或撤销
		}
		if !time.Now().Before(end) {
			break
		}
		if _, err := os.Stat(trialPIDPath(dataDir)); err != nil && !time.Now().Before(join) {
			break // 新版本没有启动起来
		}
		time.Sleep(time.Second)
	}
	if err := os.Rename(trialPath(dataDir), trialPath(dataDir)+".expired"); err != nil {
		return nil // 刚好得到确认
	}
	// 停不下来也要继续：运行中的程序文件可以改名替换
	errs := []error{stop(t)}
	StopTrialProcess(dataDir, t)
	for _, f := range t.Files {
		errs = append(errs, restoreCopy(f.Copy, f.Path))
	}
	RemovePending(dataDir) // 不再提示安装这个版本
	errs = append(errs, os.WriteFile(rolledBackPath(dataDir), []byte(t.To), 0o600), start(t))
	return errors.Join(errs...)
}

// StopTrialProcess 结束试运行的进程。只认程序文件相符的，进程号可能已经属于别的程序。
func StopTrialProcess(dataDir string, t Trial) {
	data, err := os.ReadFile(trialPIDPath(dataDir))
	if err != nil {
		return
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || pid <= 0 {
		return
	}
	path := processPath(pid)
	for _, f := range t.Files {
		if path != "" && (samePath(path, f.Path) || strings.HasPrefix(path, f.Path+string(filepath.Separator))) {
			if p, err := os.FindProcess(pid); err == nil {
				_ = p.Kill()
				WaitForExit(pid, 10*time.Second)
			}
			return
		}
	}
}

// RolledBack 返回上次被换回的版本。
func RolledBack(dataDir string) string {
	data, _ := os.ReadFile(rolledBackPath(dataDir))
	return strings.TrimSpace(string(data))
}

// restoreCopy 把备份放回原处。普通文件用改名替换，运行中的程序也能换。
func restoreCopy(src, dst string) error {
	if fi, err := os.Stat(src); err != nil {
		return err
	} else if fi.IsDir() {
		return restoreBundle(src, dst)
	}
	return ReplaceExecutable(dst, src)
}
