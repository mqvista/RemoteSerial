//go:build !windows && !darwin

package vserial

import (
	"context"

	"rsagent/internal/msg"
)

// DownloadURL 只在要由使用者自行安装的系统上才有。
const DownloadURL = ""

// Installed 报告系统里有没有 USB/IP 使用端。
func Installed() bool { return false }

// Supported 报告这个系统能不能提供虚拟串口。
func Supported() bool { return false }

func (d *device) attach(context.Context, func(string, error)) error { return msg.VirtualUnsupported() }

func attachHost(context.Context, int) (<-chan error, error) { return nil, msg.VirtualUnsupported() }

func findPort(string) (string, error) { return "", nil }
