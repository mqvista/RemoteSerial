// Package i18n 决定本机自己显示的文字用哪种语言：托盘、小屏幕，以及给 LuCI 的现成文字。
// 网页的语言由浏览器决定，命令行与日志用英文（R-009）。文字本身在 locales/，由 msg 包生成。
package i18n

import (
	"os"
	"strings"
	"sync"
	"sync/atomic"

	"rsagent/internal/msg"
)

// Lang 是界面语言。
type Lang string

const (
	EN Lang = "en"
	TW Lang = "zh-TW"
)

var (
	cur       atomic.Value // Lang
	listeners struct {
		sync.Mutex
		fns []func(Lang)
	}
)

func init() { cur.Store(EN) }

// Normalize 把各种写法归一成 EN 或 TW；空串或无法识别时返回空串。
// 只有两种语言，所以所有中文变体都归到正體中文。
func Normalize(s string) Lang {
	s = strings.ToLower(strings.TrimSpace(s))
	switch {
	case s == "":
		return ""
	case strings.HasPrefix(s, "zh"):
		return TW
	case strings.HasPrefix(s, "en"):
		return EN
	}
	return ""
}

// Resolve 决定实际使用的语言：配置值优先，其次环境变量 RSAGENT_LANG，最后跟随系统。
func Resolve(configured string) Lang {
	if l := Normalize(configured); l != "" {
		return l
	}
	if l := Normalize(os.Getenv("RSAGENT_LANG")); l != "" {
		return l
	}
	if l := Normalize(systemLanguage()); l != "" {
		return l
	}
	return EN
}

// Current 返回当前语言。
func Current() Lang { return cur.Load().(Lang) }

// SetLang 切换当前语言，变化时通知监听者。
func SetLang(l Lang) {
	if l != EN && l != TW {
		l = EN
	}
	if old := cur.Swap(l); old == l {
		return
	}
	listeners.Lock()
	fns := append([]func(Lang){}, listeners.fns...)
	listeners.Unlock()
	for _, fn := range fns {
		fn(l)
	}
}

// OnChange 注册语言变化回调（如托盘菜单重新设置文字）。
func OnChange(fn func(Lang)) {
	listeners.Lock()
	listeners.fns = append(listeners.fns, fn)
	listeners.Unlock()
}

// T 用当前语言生成一条文字。
func T(m msg.Msg) string { return m.In(string(Current())) }

// Say 用当前语言说明一个错误，nil 为空串。
func Say(err error) string {
	if err == nil {
		return ""
	}
	return msg.PayloadOf(err).In(string(Current()))
}
