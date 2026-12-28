//go:build !windows && !linux

package usb

import (
	"context"
	"log/slog"
	"net"

	"rsagent/internal/msg"
)

func CanShare() bool       { return false }
func CanUse() bool         { return false }
func ShareInstalled() bool { return false }
func UseInstalled() bool   { return false }

type system struct{ log *slog.Logger }

func (system) List(context.Context) ([]Device, error)         { return nil, msg.UsbUnsupported() }
func (system) Open(context.Context, Device) (net.Conn, error) { return nil, msg.UsbUnsupported() }

func attach(context.Context, net.Conn, *Record, func()) error { return msg.UsbUnsupported() }
