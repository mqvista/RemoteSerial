package usb

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// 系统与第三方工具的输出，放在各系统都编译的文件里，测试才跑得到。

// parseState 读 `usbipd state` 的 JSON。没有插着的没有 BusId。
func parseState(data []byte) ([]Device, error) {
	var v struct {
		Devices []struct {
			BusId         string
			Description   string
			InstanceId    string // USB\VID_303A&PID_1001\序列号；没有序列号时最后一段由系统生成，带 &
			PersistedGuid *string
		}
	}
	if err := json.Unmarshal(data, &v); err != nil {
		return nil, fmt.Errorf("usbipd state: %w", err)
	}
	out := []Device{}
	for _, d := range v.Devices {
		id := strings.Split(d.InstanceId, `\`)
		if !ValidBus(d.BusId) || len(id) != 3 {
			continue
		}
		x := Device{Bus: d.BusId, Name: d.Description, Bound: d.PersistedGuid != nil}
		for part := range strings.SplitSeq(strings.ToLower(id[1]), "&") {
			if s, ok := strings.CutPrefix(part, "vid_"); ok {
				x.VID = s
			} else if s, ok := strings.CutPrefix(part, "pid_"); ok {
				x.PID = s
			}
		}
		if !strings.Contains(id[2], "&") {
			x.Serial = id[2]
		}
		if x.VID != "" && x.PID != "" {
			out = append(out, x)
		}
	}
	return out, nil
}

// parsePorts 从状态表里找空的端口：每行为 hub、端口、状态……，状态 4 为空闲。
func parsePorts(status string, super bool) (int, bool) {
	want := "hs"
	if super {
		want = "ss"
	}
	for line := range strings.Lines(status) {
		f := strings.Fields(line)
		if len(f) < 3 || f[0] != want || f[2] != "004" {
			continue
		}
		if p, err := strconv.Atoi(f[1]); err == nil {
			return p, true
		}
	}
	return 0, false
}
