package remote

import (
	"context"
	"slices"
	"time"

	"rsagent/internal/link"
	"rsagent/internal/usb"
)

// 测试时缩短或替换。
var (
	usbPoll   = time.Second     // 等远端上线、设备插上
	usbRetry  = 5 * time.Second // 接不上时
	importUSB = usb.Import
	canUseUSB = usb.CanUse
)

// runUSB 让远端的 USB 设备一直接在本机，断开后重新接，直到 ctx 取消。
func (v *virtual) runUSB(ctx context.Context) {
	defer v.set(func() { v.open = false })
	log := v.l.m.o.Log.With("remote", v.l.saved.ID, "usb", v.f.Device)
	for ctx.Err() == nil {
		// 清单里写着现在不能用时不去试：每次尝试都要建立一条连接
		if online, code := v.l.usbCode(v.f.Device); !online || code != "" {
			var err error
			if code != "" {
				err = &link.Error{Code: code}
			}
			v.fail(err)
			sleep(ctx, usbPoll)
			continue
		}
		c, err := v.l.openTarget(ctx, link.Hello{Target: link.TargetUSB, ID: v.f.Device, Form: link.FormUSBIP})
		if err == nil {
			err = importUSB(ctx, c, func() {
				log.Info("remote USB device attached")
				v.set(func() { v.open, v.missing = true, nil })
			})
			if ctx.Err() != nil {
				return
			}
			log.Info("remote USB device detached", "err", err)
			v.set(func() { v.open = false })
			if err == nil { // 用过一阵后断开，马上再接；远端归还设备要一会儿
				sleep(ctx, usbPoll)
				continue
			}
		}
		v.fail(err)
		sleep(ctx, usbRetry)
	}
}

// fail 记下没有接上的原因，没有变化时不推送。
func (v *virtual) fail(err error) {
	v.mu.Lock()
	same := !v.open && (v.missing == nil) == (err == nil) && (err == nil || v.missing.Error() == err.Error())
	v.mu.Unlock()
	if !same {
		v.set(func() { v.open, v.missing = false, err })
	}
}

// usbCode 从清单里看远端的一个 USB 设备现在能不能用。
func (l *peerLink) usbCode(id string) (online bool, code link.Code) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.state != StateOnline || l.info == nil {
		return false, ""
	}
	i := slices.IndexFunc(l.info.USB, func(d link.USB) bool { return d.ID == id })
	if i < 0 {
		return true, link.CodeDeviceNotFound
	}
	return true, l.info.USB[i].Code
}
