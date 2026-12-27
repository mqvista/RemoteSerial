// i18n 检查 locales/ 并生成带类型的入口（R-009）。在仓库根目录运行：
//
//	go run ./tools/i18n
//
// 生成 internal/msg/messages_gen.go、web/src/i18n/messages.gen.ts 与安装包用的
// deploy/windows/messages.gen.iss。生成的文件要提交；
// 测试会检查它们与 locales/ 一致。
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"go/format"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode"

	"rsagent/internal/msg"
)

const (
	goOut    = "internal/msg/messages_gen.go"
	tsOut    = "web/src/i18n/messages.gen.ts"
	issIn    = "deploy/windows/rsagent.iss"
	issOut   = "deploy/windows/messages.gen.iss"
	issLangs = "deploy/windows/languages.json" // 只有安装包提供的语言
)

var languages = []string{"en", "zh-TW"}

func main() {
	files, err := generate(".")
	for name, data := range files {
		if err == nil {
			err = os.WriteFile(filepath.FromSlash(name), data, 0o644)
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func generate(root string) (map[string][]byte, error) {
	texts := map[string]map[string]string{}
	for _, l := range languages {
		data, err := os.ReadFile(filepath.Join(root, "locales", l+".json"))
		if err != nil {
			return nil, err
		}
		if texts[l], err = msg.Flatten(data); err != nil {
			return nil, fmt.Errorf("%s.json: %w", l, err)
		}
	}
	if err := check(texts); err != nil {
		return nil, err
	}
	keys := sortedKeys(texts["en"])
	src, err := goSource(keys, texts["en"])
	if err != nil {
		return nil, err
	}
	script, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(issIn)))
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(issLangs)))
	if err != nil {
		return nil, err
	}
	var extra map[string]setupLanguage
	if err := json.Unmarshal(data, &extra); err != nil {
		return nil, fmt.Errorf("%s: %w", issLangs, err)
	}
	iss, err := issSource(string(script), texts, extra)
	if err != nil {
		return nil, err
	}
	return map[string][]byte{goOut: src, tsOut: tsSource(keys, texts["en"]), issOut: iss}, nil
}

// 安装包里写作 {cm:setup_firewall} 或 CustomMessage('setup_firewall')，对应键 setup.firewall。
// Inno Setup 自带的消息名没有下划线。
var issKeyRe = regexp.MustCompile(`(?:\{cm:|CustomMessage\(')([a-z][A-Za-z0-9]*)_([A-Za-z0-9]+)`)

func issKeys(script string) []string {
	var keys []string
	for _, m := range issKeyRe.FindAllStringSubmatch(script, -1) {
		if k := m[1] + "." + m[2]; !slices.Contains(keys, k) {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	return keys
}

// setupLanguage 是只有安装包提供的语言：安装向导自带译文，另外只需要我们自己的几句。
type setupLanguage struct {
	File  string            `json:"file"`
	Texts map[string]string `json:"texts"`
}

// issSource 写安装包的语言与用到的文字。开头的 BOM 让 Inno Setup 按 UTF-8 读。
func issSource(script string, texts map[string]map[string]string, extra map[string]setupLanguage) ([]byte, error) {
	all := map[string]setupLanguage{
		"en":    {"compiler:Default.isl", texts["en"]},
		"zh-TW": {"ChineseTraditional.isl", texts["zh-TW"]},
	}
	for l, v := range extra {
		if _, dup := all[l]; dup {
			return nil, fmt.Errorf("%s: %s belongs in locales/", issLangs, l)
		}
		all[l] = v
	}
	// 系统语言不在其中时用第一个，所以英文在最前
	order := []string{"en"}
	for l := range all {
		if l != "en" {
			order = append(order, l)
		}
	}
	sort.Strings(order[1:])

	keys := issKeys(script)
	var langs, msgs strings.Builder
	for _, l := range order {
		name := strings.ToLower(strings.ReplaceAll(l, "-", ""))
		fmt.Fprintf(&langs, "Name: \"%s\"; MessagesFile: \"%s\"\n", name, all[l].File)
		if _, ours := texts[l]; !ours && len(all[l].Texts) != len(keys) {
			return nil, fmt.Errorf("%s: %s has %d texts, the installer uses %d", issLangs, l, len(all[l].Texts), len(keys))
		}
		for _, k := range keys {
			s := all[l].Texts[k]
			if s == "" || len(params(s)) > 0 {
				return nil, fmt.Errorf("%s: %s is missing in %s or has placeholders", issIn, k, l)
			}
			fmt.Fprintf(&msgs, "%s.%s=%s\n", name, strings.ReplaceAll(k, ".", "_"), strings.NewReplacer("%", "%%", "\n", "%n").Replace(s))
		}
	}
	return []byte("\xef\xbb\xbf; 由 tools/i18n 生成，不要手改。\n[Languages]\n" + langs.String() + "\n[CustomMessages]\n" + msgs.String()), nil
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

var (
	paramRe = regexp.MustCompile(`\{([^{}]*)\}`)
	identRe = regexp.MustCompile(`^[a-z][A-Za-z0-9]*$`)
	keyRe   = regexp.MustCompile(`^[a-z][A-Za-z0-9]*(\.[A-Za-z][A-Za-z0-9_]*)+$`)
)

// params 返回占位名，按第一次出现的顺序。
func params(s string) []string {
	var out []string
	for _, m := range paramRe.FindAllStringSubmatch(s, -1) {
		if !slices.Contains(out, m[1]) {
			out = append(out, m[1])
		}
	}
	return out
}

// 正體中文里不该出现的简体字与大陆用词。简体字只列界面上常见的，够拦住直接粘贴的简体句子。
const simplifiedOnly = "个们来对发开关时会过还进远连选择设备数据处请误错单启动权证书导录络览页显标签级应没线经传输读写轮询参检测试击闭换认话该为与这说种现实节点让间题后务"

var mainland = []string{"串口", "端口", "服务器", "服務器", "網絡", "默認", "軟件", "硬件", "文件夾", "程序", "信息", "登錄", "在線", "離線模式", "令牌", "賬號", "數據", "質量", "支持"}

func check(texts map[string]map[string]string) error {
	var errs []error
	fail := func(format string, a ...any) { errs = append(errs, fmt.Errorf(format, a...)) }
	en := texts["en"]
	names := map[string]string{}
	for _, k := range sortedKeys(en) {
		if !keyRe.MatchString(k) {
			fail("%s: key must look like group.name", k)
		}
		if other, dup := names[goName(k)]; dup {
			fail("%s and %s become the same function", k, other)
		}
		names[goName(k)] = k
		for _, p := range params(en[k]) {
			if !identRe.MatchString(p) || token.IsKeyword(p) {
				fail("%s: bad placeholder {%s}", k, p)
			}
		}
	}
	for l, t := range texts {
		for _, k := range sortedKeys(t) {
			s := t[k]
			ref, ok := en[k]
			if !ok {
				fail("%s: %s is not in en.json", l, k)
				continue
			}
			if strings.TrimSpace(s) != s || s == "" {
				fail("%s: %s is empty or has surrounding spaces", l, k)
			}
			a, b := params(ref), params(s)
			sort.Strings(a)
			sort.Strings(b)
			if !slices.Equal(a, b) {
				fail("%s: %s has placeholders %v, en has %v", l, k, b, a)
			}
		}
		for _, k := range sortedKeys(en) {
			if _, ok := t[k]; !ok {
				fail("%s: %s is missing", l, k)
			}
		}
	}
	for _, k := range sortedKeys(en) {
		if strings.ContainsFunc(en[k], func(r rune) bool { return unicode.Is(unicode.Han, r) }) {
			fail("en: %s contains Chinese", k)
		}
	}
	for _, k := range sortedKeys(texts["zh-TW"]) {
		s := texts["zh-TW"][k]
		for _, w := range mainland {
			if strings.Contains(s, w) {
				fail("zh-TW: %s uses %q", k, w)
			}
		}
		for _, r := range s {
			if strings.ContainsRune(simplifiedOnly, r) {
				fail("zh-TW: %s contains the simplified character %c", k, r)
			}
		}
	}
	return errors.Join(errs...)
}

// goName 把 serial.busy 变成 SerialBusy，link.TOKEN_INVALID 变成 LinkTokenInvalid。
func goName(key string) string {
	var b strings.Builder
	for _, part := range strings.FieldsFunc(key, func(r rune) bool { return r == '.' || r == '_' }) {
		if part == strings.ToUpper(part) {
			part = strings.ToLower(part)
		}
		b.WriteString(strings.ToUpper(part[:1]) + part[1:])
	}
	return b.String()
}

func goSource(keys []string, en map[string]string) ([]byte, error) {
	var b bytes.Buffer
	b.WriteString("// Code generated by tools/i18n; DO NOT EDIT.\n\npackage msg\n")
	for _, k := range keys {
		ps := params(en[k])
		fmt.Fprintf(&b, "\n// %s: %s\nfunc %s(", goName(k), strings.ReplaceAll(en[k], "\n", " "), goName(k))
		if len(ps) > 0 {
			fmt.Fprintf(&b, "%s any", strings.Join(ps, ", "))
		}
		fmt.Fprintf(&b, ") Msg {\n\treturn Msg{Code: %q", k)
		if len(ps) > 0 {
			b.WriteString(", Args: map[string]any{")
			for _, p := range ps {
				fmt.Fprintf(&b, "%q: %s, ", p, p)
			}
			b.WriteString("}")
		}
		b.WriteString("}\n}\n")
	}
	return format.Source(b.Bytes())
}

func tsSource(keys []string, en map[string]string) []byte {
	var b bytes.Buffer
	b.WriteString("// 由 tools/i18n 生成，不要手改。每个键需要的参数；没有参数的为 undefined。\nexport interface MessageParams {\n")
	for _, k := range keys {
		ps := params(en[k])
		if len(ps) == 0 {
			fmt.Fprintf(&b, "  '%s': undefined\n", k)
			continue
		}
		for i, p := range ps {
			ps[i] = p + ": string | number"
		}
		fmt.Fprintf(&b, "  '%s': { %s }\n", k, strings.Join(ps, "; "))
	}
	b.WriteString("}\n")
	return b.Bytes()
}
