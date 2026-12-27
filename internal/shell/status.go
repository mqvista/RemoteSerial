//go:build windows || darwin

package shell

import (
	"encoding/json"
	"net/http"
	"time"

	"rsagent/internal/i18n"
	"rsagent/internal/msg"
)

// appName 是窗口标题与托盘提示里的程序名，各语言相同。
const appName = "rsagent"

var statusClient = &http.Client{Timeout: 3 * time.Second}

// statusTitle 读一次状态，返回菜单里的那一行。core 可能在另一个进程（服务模式），界面文字跟随它的语言。
func statusTitle(baseURL string) string {
	var st struct {
		Language string `json:"language"`
		Bridges  []struct {
			State string `json:"state"`
		} `json:"bridges"`
	}
	resp, err := statusClient.Get(baseURL + "api/status")
	if err != nil {
		return i18n.T(msg.TrayNoResponse())
	}
	defer resp.Body.Close()
	if json.NewDecoder(resp.Body).Decode(&st) != nil {
		return i18n.T(msg.TrayNoResponse())
	}
	if l := i18n.Normalize(st.Language); l != "" && l != i18n.Current() {
		i18n.SetLang(l)
	}
	used := 0
	for _, b := range st.Bridges {
		if b.State == "Connected" {
			used++
		}
	}
	return i18n.T(msg.TrayStatus(used, len(st.Bridges)))
}
