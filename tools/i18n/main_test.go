package main

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode"

	"rsagent/internal/link"
	"rsagent/internal/msg"
)

func TestGeneratedFilesAreUpToDate(t *testing.T) {
	files, err := generate("../..")
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range files {
		got, err := os.ReadFile(filepath.Join("../..", name))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(bytes.ReplaceAll(got, []byte("\r\n"), []byte("\n")), want) {
			t.Errorf("%s is out of date: run go run ./tools/i18n", name)
		}
	}
}

func TestCheckFindsMistakes(t *testing.T) {
	good := map[string]string{"serial.busy": "{port} is in use"}
	for want, tw := range map[string]map[string]string{
		"placeholders": {"serial.busy": "{prot} 使用中"},
		"missing":      {},
		"not in en":    {"serial.busy": "{port} 使用中", "serial.gone": "已移除"},
		"simplified":   {"serial.busy": "{port} 设备使用中"},
		"串口":           {"serial.busy": "{port} 串口使用中"},
	} {
		err := check(map[string]map[string]string{"en": good, "zh-TW": tw})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("want an error about %q, got %v", want, err)
		}
	}
	if err := check(map[string]map[string]string{"en": good, "zh-TW": {"serial.busy": "{port} 使用中"}}); err != nil {
		t.Error(err)
	}
}

// 对端返回的每个拒绝原因都要有文字。
func TestEveryLinkCodeHasText(t *testing.T) {
	for _, c := range link.Codes {
		m := msg.Msg{Code: "link." + string(c)}
		if m.In("en") == m.Code {
			t.Errorf("%s has no text", m.Code)
		}
	}
}

// 每个键都要有人用：Go 里的 msg.X()，网页里写着的键，或安装包。
func TestEveryTextIsUsed(t *testing.T) {
	var code strings.Builder
	walk(t, func(path string, data []byte) {
		if !strings.HasSuffix(path, "_gen.go") && !strings.HasSuffix(path, ".gen.ts") {
			code.Write(data)
		}
	}, "cmd", "internal", "web/src")
	src := code.String()
	data, err := os.ReadFile("../../locales/en.json")
	if err != nil {
		t.Fatal(err)
	}
	texts, err := msg.Flatten(data)
	if err != nil {
		t.Fatal(err)
	}
	// 网页按状态名拼出来的键，如 m(`serial.${use}`)
	built := map[string]bool{}
	for _, m := range regexp.MustCompile("`([a-z]+)\\.\\$\\{").FindAllStringSubmatch(src, -1) {
		built[m[1]] = true
	}
	states := regexp.MustCompile(`'(\w+)'|"(\w+)"`)
	named := map[string]bool{}
	for _, m := range states.FindAllStringSubmatch(src, -1) {
		named[m[1]+m[2]] = true
	}
	script, err := os.ReadFile("../../" + issIn)
	if err != nil {
		t.Fatal(err)
	}
	setup := issKeys(string(script))
	for _, k := range sortedKeys(texts) {
		group, name, _ := strings.Cut(k, ".")
		if slices.Contains(setup, k) || group == "link" || strings.Contains(src, "msg."+goName(k)+"(") || strings.Contains(src, "'"+k+"'") || built[group] && named[name] {
			continue
		}
		t.Errorf("%s is not used", k)
	}
}

// 给人看的文字只写在 locales/；代码里的字符串一律英文（R-009）。
func TestNoChineseInCode(t *testing.T) {
	fset := token.NewFileSet()
	walk(t, func(path string, data []byte) {
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return
		}
		f, err := parser.ParseFile(fset, path, data, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING && strings.ContainsFunc(lit.Value, func(r rune) bool { return unicode.Is(unicode.Han, r) }) {
				t.Errorf("%s: %s", fset.Position(lit.Pos()), lit.Value)
			}
			return true
		})
	}, "cmd/rsagent", "internal")
}

func walk(t *testing.T, visit func(path string, data []byte), dirs ...string) {
	t.Helper()
	for _, dir := range dirs {
		err := filepath.WalkDir(filepath.Join("../..", dir), func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				if err == nil && d.Name() == "dist" {
					return filepath.SkipDir
				}
				return err
			}
			switch filepath.Ext(p) {
			case ".go", ".ts", ".vue":
				data, err := os.ReadFile(p)
				if err != nil {
					return err
				}
				visit(filepath.ToSlash(p), data)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
