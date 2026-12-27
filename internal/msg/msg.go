// Package msg 是后端给界面的消息：只有代码与参数，由显示的一端生成文字（R-009）。
//
// 各条消息的构造函数在 messages_gen.go，由 tools/i18n 从 locales/ 生成，键写错或少传参数时编译不过。
// 只有自己负责显示的部分（托盘、命令行）才调用 In。
package msg

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"

	"rsagent/locales"
)

// Msg 是一条消息。
type Msg struct {
	Code string         `json:"code"`
	Args map[string]any `json:"args,omitempty"`
}

// In 以指定语言（en、zh-TW）生成文字；没有这种语言或缺译文时用英文。
func (m Msg) In(lang string) string {
	s, ok := table(lang)[m.Code]
	if !ok {
		if s, ok = table("en")[m.Code]; !ok {
			return m.Code
		}
	}
	if len(m.Args) == 0 {
		return s
	}
	pairs := make([]string, 0, 2*len(m.Args))
	for k, v := range m.Args {
		pairs = append(pairs, "{"+k+"}", fmt.Sprint(v))
	}
	return strings.NewReplacer(pairs...).Replace(s)
}

// Error 实现 error，用英文，供日志使用。
func (m Msg) Error() string { return m.In("en") }

// Is 让 errors.Is 只按代码比较，不看参数。
func (m Msg) Is(target error) bool {
	t, ok := target.(Msg)
	return ok && t.Code == m.Code
}

// With 附上原始错误：界面显示消息，原始报错原样附在后面。
func (m Msg) With(err error) error {
	if err == nil {
		return m
	}
	return &wrapped{m, err}
}

type wrapped struct {
	Msg
	cause error
}

func (w *wrapped) Error() string   { return w.Msg.Error() + ": " + w.cause.Error() }
func (w *wrapped) Unwrap() []error { return []error{w.Msg, w.cause} }

// Payload 是发给界面的错误。Code 为空时只有 Detail：没有对应消息的错误原样显示。
type Payload struct {
	Msg
	Detail string `json:"detail,omitempty"`
}

// In 以指定语言生成文字，原始报错接在后面。
func (p Payload) In(lang string) string {
	switch {
	case p.Code == "":
		return p.Detail
	case p.Detail == "":
		return p.Msg.In(lang)
	}
	return p.Msg.In(lang) + ": " + p.Detail
}

// ProblemOf 用于状态里的可选字段：没有错误时为 nil。
func ProblemOf(err error) *Payload {
	if err == nil {
		return nil
	}
	p := PayloadOf(err)
	return &p
}

// PayloadOf 把任意错误转成发给界面的内容。
func PayloadOf(err error) Payload {
	var w *wrapped
	if errors.As(err, &w) {
		return Payload{Msg: w.Msg, Detail: w.cause.Error()}
	}
	var m Msg
	if errors.As(err, &m) {
		return Payload{Msg: m}
	}
	return Payload{Detail: err.Error()}
}

var (
	mu     sync.Mutex
	tables = map[string]map[string]string{}
)

func table(lang string) map[string]string {
	mu.Lock()
	defer mu.Unlock()
	if t, ok := tables[lang]; ok {
		return t
	}
	t := map[string]string{}
	if data, err := locales.FS.ReadFile(lang + ".json"); err == nil {
		t, _ = Flatten(data) // 内容由 tools/i18n 的测试保证
	}
	tables[lang] = t
	return t
}

// Flatten 把分组的 JSON 展开成「组.键」。
func Flatten(data []byte) (map[string]string, error) {
	var tree map[string]any
	if err := json.Unmarshal(data, &tree); err != nil {
		return nil, err
	}
	out := map[string]string{}
	var walk func(prefix string, v any) error
	walk = func(prefix string, v any) error {
		switch v := v.(type) {
		case string:
			out[prefix] = v
			return nil
		case map[string]any:
			for k, x := range v {
				p := k
				if prefix != "" {
					p = prefix + "." + k
				}
				if err := walk(p, x); err != nil {
					return err
				}
			}
			return nil
		}
		return fmt.Errorf("%s: want text or a group", prefix)
	}
	return out, walk("", tree)
}
