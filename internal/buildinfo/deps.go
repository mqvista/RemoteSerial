package buildinfo

import "runtime/debug"

// 编译时已知的最新版本，由 tools/deps 注入；没有经构建脚本编译时为空。
var (
	tailscaleLatest string
	tailcatLatest   string
)

// Dep 是一个要跟上版本的依赖（R-006）。
type Dep struct {
	Name    string `json:"name"`
	Version string `json:"version"`          // 编入程序的版本
	Latest  string `json:"latest,omitempty"` // 编译时已有的更新版本；没有或未知时为空
}

// Deps 返回 Tailscale 与 Tailcat 的版本。
func Deps() []Dep {
	out := []Dep{{Name: "Tailscale", Latest: tailscaleLatest}, {Name: "Tailcat", Latest: tailcatLatest}}
	bi, ok := debug.ReadBuildInfo()
	if !ok {
		return out
	}
	for _, m := range bi.Deps {
		if m.Replace != nil {
			m = m.Replace
		}
		switch m.Path {
		case "tailscale.com":
			out[0].Version = m.Version
		case "github.com/tailscale/tailcat":
			out[1].Version = m.Version
		}
	}
	return out
}
