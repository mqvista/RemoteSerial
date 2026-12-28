//go:build windows || darwin

package vserial

import (
	"strings"

	"go.bug.st/serial/enumerator"
)

// findPort 按 USB 序列号查找系统生成的串口，还没有时返回空。
func findPort(serialNumber string) (string, error) {
	ports, err := enumerator.GetDetailedPortsList()
	if err != nil {
		return "", err
	}
	for _, p := range ports {
		if p.IsUSB && strings.EqualFold(p.SerialNumber, serialNumber) {
			return p.Name, nil
		}
	}
	return "", nil
}
