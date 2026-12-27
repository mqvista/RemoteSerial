// deps 检查 Tailscale 与 Tailcat 有没有新版本（R-006），并输出编译要用的 -ldflags 片段。
//
//	go run ./tools/deps                                日常编译：只提示，联网失败也不拦
//	go run ./tools/deps -release [-keep 模块@新版本]…   发布：落后就失败，除非逐个点名留在现在的版本
//
// 提示写到标准错误，标准输出只有 -ldflags 片段。
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"
)

const buildinfoPkg = "rsagent/internal/buildinfo."

// watched 是要跟上版本的模块与记录最新版本的变量。
var watched = []struct{ path, latestVar string }{
	{"tailscale.com", buildinfoPkg + "tailscaleLatest"},
	{"github.com/tailscale/tailcat", buildinfoPkg + "tailcatLatest"},
}

type module struct {
	Path    string
	Version string
	Update  *struct{ Version string }
}

func main() {
	release := flag.Bool("release", false, "fail when a newer version exists")
	var keep []string
	flag.Func("keep", "module@newer-version to stay behind on purpose; may repeat", func(s string) error {
		keep = append(keep, s)
		return nil
	})
	flag.Parse()

	mods, err := list(false)
	if err != nil {
		fmt.Fprintln(os.Stderr, "deps:", err)
		os.Exit(1)
	}
	if fresh, err := list(true); err == nil {
		mods = fresh
	} else if *release {
		fmt.Fprintln(os.Stderr, "deps: cannot check for new versions:", err)
		os.Exit(1)
	} else {
		fmt.Fprintln(os.Stderr, "deps: could not check for new versions; building anyway")
	}
	behind := report(os.Stderr, mods, keep)
	if *release && behind {
		fmt.Fprintln(os.Stderr, "deps: update go.mod, or name each version to stay behind with -keep module@version")
		os.Exit(1)
	}
	fmt.Println(ldflags(mods))
}

// list 读出所钉的版本；online 时一并查询新版本。
func list(online bool) ([]module, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	args := []string{"list", "-m", "-json"}
	if online {
		args = append(args, "-u")
	}
	for _, w := range watched {
		args = append(args, w.path)
	}
	cmd := exec.CommandContext(ctx, "go", args...)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, errors.New(strings.TrimSpace(stderr.String()))
	}
	var mods []module
	dec := json.NewDecoder(strings.NewReader(string(out)))
	for {
		var m module
		if err := dec.Decode(&m); errors.Is(err, io.EOF) {
			return mods, nil
		} else if err != nil {
			return nil, err
		}
		mods = append(mods, m)
	}
}

// report 逐个打印版本，返回有没有落后且没有点名保留的。
func report(w io.Writer, mods []module, keep []string) (behind bool) {
	for _, m := range mods {
		switch {
		case m.Update == nil:
			fmt.Fprintf(w, "deps: %s %s\n", m.Path, m.Version)
		case slices.Contains(keep, m.Path+"@"+m.Update.Version):
			fmt.Fprintf(w, "deps: %s %s, staying behind %s on purpose\n", m.Path, m.Version, m.Update.Version)
		default:
			fmt.Fprintf(w, "deps: %s %s -> %s is available\n", m.Path, m.Version, m.Update.Version)
			behind = true
		}
	}
	return behind
}

// ldflags 记下最新版本；Tailscale 的版本号也要写入，否则控制服务器看到的是带 -dev 的开发版。
func ldflags(mods []module) string {
	var out []string
	set := func(name, value string) { out = append(out, "-X "+name+"="+value) }
	for _, m := range mods {
		if m.Path == "tailscale.com" {
			v := strings.TrimPrefix(m.Version, "v")
			set("tailscale.com/version.shortStamp", v)
			set("tailscale.com/version.longStamp", v)
		}
		for _, w := range watched {
			if w.path == m.Path && m.Update != nil {
				set(w.latestVar, m.Update.Version)
			}
		}
	}
	return strings.Join(out, " ")
}
