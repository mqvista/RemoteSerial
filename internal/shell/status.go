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

var tailscaleStates = map[string]msg.Msg{
	"NotConfigured": msg.TailscaleNotConfigured(), "Starting": msg.TailscaleStarting(), "NeedsLogin": msg.TailscaleNeedsLogin(),
	"NeedsMachineAuth": msg.TailscaleNeedsApproval(), "Running": msg.TailscaleRunning(), "Stopped": msg.TailscaleStopped(),
	"Error": msg.TailscaleError(), "NotInstalled": msg.TailscaleNotInstalled(), "NotRunning": msg.TailscaleNotRunning(),
}

// statusTitle 读一次状态，返回菜单里的那一行。core 可能在另一个进程（服务模式），界面文字跟随它的语言。
func statusTitle(baseURL string) string {
	var st struct {
		Language  string `json:"language"`
		Tailscale struct {
			State string `json:"state"`
			IP    string `json:"ip"`
		} `json:"tailscale"`
		Bridges []struct {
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
	state := st.Tailscale.State
	if m, ok := tailscaleStates[state]; ok {
		state = i18n.T(m)
	}
	if st.Tailscale.IP != "" {
		state += " " + st.Tailscale.IP
	}
	return i18n.T(msg.TrayStatus(state, used, len(st.Bridges)))
}
