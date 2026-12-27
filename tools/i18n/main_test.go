package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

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
