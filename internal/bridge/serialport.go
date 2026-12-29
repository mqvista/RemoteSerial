package bridge

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"sort"
	"strings"

	"go.bug.st/serial"
	"go.bug.st/serial/enumerator"

	"rsagent/internal/config"
	"rsagent/internal/msg"
	"rsagent/internal/rfc2217"
)

// ErrDeviceNotFound 表示按 USB 标识没有匹配到任何串口。
var ErrDeviceNotFound = msg.SerialUsbNotFound()

// PortInfo 是枚举到的一个串口。
type PortInfo struct {
	Name         string `json:"name"`
	IsUSB        bool   `json:"isUSB"`
	VID          string `json:"vid,omitempty"`
	PID          string `json:"pid,omitempty"`
	SerialNumber string `json:"serialNumber,omitempty"`
	Chip         string `json:"chip,omitempty"`   // 按 VID/PID 猜测的芯片型号
	UsedBy       string `json:"usedBy,omitempty"` // 占用它的桥接 id
}

// 常见 USB 转串口芯片，用于界面显示。
var knownChips = map[string]string{
	"1A86:7523": "CH340",
	"1A86:55D4": "CH9102",
	"1A86:55D3": "CH343",
	"1A86:7522": "CH340K",
	"10C4:EA60": "CP210x",
	"10C4:EA70": "CP2105",
	"0403:6001": "FT232R",
	"0403:6010": "FT2232",
	"0403:6011": "FT4232",
	"0403:6014": "FT232H",
	"0403:6015": "FT231X",
	"067B:2303": "PL2303",
	"067B:2323": "PL2303",
	"067B:23A3": "PL2303GC",
	"303A:1001": "ESP32-S2/S3 USB-JTAG",
	"2341:0043": "Arduino Uno",
	"1366:0105": "J-Link CDC",
	"0483:5740": "STM32 VCP",
	"0483:374B": "ST-LINK VCP",
	"0483:374E": "ST-LINK V3 VCP",
	"0D28:0204": "DAPLink CDC",
}

// listPortsFn 供 resolvePort 使用；测试时替换。
var listPortsFn = ListPorts

// ListPorts 枚举串口。usedBy 由调用方按桥接占用情况填充。
func ListPorts() ([]PortInfo, error) {
	details, err := enumerator.GetDetailedPortsList()
	if err != nil {
		return nil, err
	}
	out := make([]PortInfo, 0, len(details))
	for _, d := range details {
		p := PortInfo{
			Name:         d.Name,
			IsUSB:        d.IsUSB,
			VID:          strings.ToUpper(d.VID),
			PID:          strings.ToUpper(d.PID),
			SerialNumber: d.SerialNumber,
		}
		if p.IsUSB {
			p.Chip = knownChips[p.VID+":"+p.PID]
		}
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return naturalLess(out[i].Name, out[j].Name) })
	return out, nil
}

// naturalLess 让 COM2 排在 COM10 前面。
func naturalLess(a, b string) bool {
	an, bn := trailingNumber(a), trailingNumber(b)
	pa, pb := strings.TrimRight(a, "0123456789"), strings.TrimRight(b, "0123456789")
	if pa != pb {
		return pa < pb
	}
	return an < bn
}

func trailingNumber(s string) int {
	n := 0
	mult := 1
	for i := len(s) - 1; i >= 0; i-- {
		c := s[i]
		if c < '0' || c > '9' {
			break
		}
		n += int(c-'0') * mult
		mult *= 10
	}
	return n
}

// resolvePort 根据配置找到实际串口名：优先按 USB 标识匹配，其次用配置的名字。
// held 报告串口是否已被其他桥接打开（可为 nil）；多个匹配时优先没被占用的。
func resolvePort(cfg config.Bridge, held func(string) bool) (string, error) {
	if cfg.Match == nil {
		if cfg.Port == "" {
			return "", msg.SerialChoosePort()
		}
		return cfg.Port, nil
	}
	ports, err := listPortsFn()
	if err != nil {
		return "", msg.SerialListFailed().With(err)
	}
	return matchPort(cfg, ports, held)
}

// plugged 按枚举到的串口判断配置的串口在不在，不打开它。
func plugged(cfg config.Bridge, ports []PortInfo) bool {
	name := cfg.Port
	if cfg.Match != nil {
		var err error
		if name, err = matchPort(cfg, ports, nil); err != nil {
			return false
		}
	}
	if strings.HasPrefix(name, "/") { // 可能是 by-id 之类的链接，不在列表里
		_, err := os.Stat(name)
		return err == nil
	}
	return name == "" || slices.ContainsFunc(ports, func(p PortInfo) bool { return strings.EqualFold(p.Name, name) })
}

// matchPort 按 USB 标识从 ports 中选出串口。
func matchPort(cfg config.Bridge, ports []PortInfo, held func(string) bool) (string, error) {
	wantVID := strings.ToUpper(strings.TrimSpace(cfg.Match.VID))
	wantPID := strings.ToUpper(strings.TrimSpace(cfg.Match.PID))
	wantSN := strings.TrimSpace(cfg.Match.Serial)
	var candidates []string
	for _, p := range ports {
		if !p.IsUSB {
			continue
		}
		if wantVID != "" && p.VID != wantVID {
			continue
		}
		if wantPID != "" && p.PID != wantPID {
			continue
		}
		if wantSN != "" && p.SerialNumber != wantSN {
			continue
		}
		candidates = append(candidates, p.Name)
	}
	switch len(candidates) {
	case 0:
		if cfg.Port != "" {
			return cfg.Port, nil
		}
		return "", ErrDeviceNotFound
	case 1:
		return candidates[0], nil
	default:
		// 多个匹配时优先没被其他桥接占用的；其中优先配置里记录的名字，否则取第一个。
		free := candidates[:0:0]
		for _, c := range candidates {
			if held == nil || !held(c) {
				free = append(free, c)
			}
		}
		if len(free) == 0 {
			free = candidates
		}
		for _, c := range free {
			if c == cfg.Port {
				return c, nil
			}
		}
		return free[0], nil
	}
}

// serialMode 把参数转换为串口库的 Mode。
func serialMode(mode rfc2217.Mode) (*serial.Mode, error) {
	if mode.Baud <= 0 {
		return nil, fmt.Errorf("invalid baud rate: %d", mode.Baud)
	}
	m := &serial.Mode{BaudRate: mode.Baud, DataBits: mode.DataBits}
	if m.DataBits == 0 {
		m.DataBits = 8
	}
	switch mode.Parity {
	case 'N', 0:
		m.Parity = serial.NoParity
	case 'E':
		m.Parity = serial.EvenParity
	case 'O':
		m.Parity = serial.OddParity
	case 'M':
		m.Parity = serial.MarkParity
	case 'S':
		m.Parity = serial.SpaceParity
	default:
		return nil, fmt.Errorf("invalid parity: %q", string(mode.Parity))
	}
	switch mode.StopBits {
	case 0, 1:
		m.StopBits = serial.OneStopBit
	case 1.5:
		m.StopBits = serial.OnePointFiveStopBits
	case 2:
		m.StopBits = serial.TwoStopBits
	default:
		return nil, fmt.Errorf("invalid stop bits: %v", mode.StopBits)
	}
	return m, nil
}

// isNotFound 判断是否是串口不存在（设备被拔出或尚未接入）。
func isNotFound(err error) bool {
	if errors.Is(err, ErrDeviceNotFound) {
		return true
	}
	var pe *serial.PortError
	if errors.As(err, &pe) {
		return pe.Code() == serial.PortNotFound
	}
	return false
}

func isBusy(err error) bool {
	var pe *serial.PortError
	if errors.As(err, &pe) {
		return pe.Code() == serial.PortBusy
	}
	return false
}
