package usb

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	"rsagent/internal/msg"
)

// 直接用内核的 sysfs 接口（drivers/usb/usbip），不用 usbip 命令：很多系统不带它，而且它要开放 3240 端口。

const (
	devicesDir = "/sys/bus/usb/devices"
	stubDir    = "/sys/bus/usb/drivers/usbip-host"
	vhciDir    = "/sys/devices/platform/vhci_hcd.0"
)

// CanShare 与 CanUse 报告这个系统支不支持；缺权限或内核模块时在使用时说明原因。
func CanShare() bool { return true }
func CanUse() bool   { return true }

// ShareInstalled 与 UseInstalled 报告需要另外安装的部分是否已经装好，Linux 上没有。
func ShareInstalled() bool { return true }
func UseInstalled() bool   { return true }

// module 确保内核模块已加载，dir 是加载后才有的目录。
func module(name, dir string) error {
	if os.Geteuid() != 0 {
		return msg.UsbNeedsRoot()
	}
	if _, err := os.Stat(dir); err == nil {
		return nil
	}
	out, err := exec.Command("modprobe", name).CombinedOutput()
	if _, serr := os.Stat(dir); serr == nil {
		return nil
	}
	if text := strings.TrimSpace(string(out)); text != "" {
		err = errors.New(text)
	}
	return msg.UsbNoModule(name).With(err)
}

func attr(bus, name string) string {
	b, _ := os.ReadFile(filepath.Join(devicesDir, bus, name))
	return strings.TrimSpace(string(b))
}

func number(bus, name string, base int) uint64 {
	n, _ := strconv.ParseUint(attr(bus, name), base, 32)
	return n
}

func driverOf(bus string) string {
	p, err := os.Readlink(filepath.Join(devicesDir, bus, "driver"))
	if err != nil {
		return ""
	}
	return filepath.Base(p)
}

// allowVirtual 允许共享经 USB/IP 接进来的设备，只供测试。
var allowVirtual = false

type system struct{ log *slog.Logger }

func (system) List(context.Context) ([]Device, error) {
	entries, err := os.ReadDir(devicesDir)
	if errors.Is(err, os.ErrNotExist) {
		return []Device{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := []Device{}
	for _, e := range entries {
		bus := e.Name()
		if !ValidBus(bus) || attr(bus, "bDeviceClass") == "09" { // 接口与根集线器的写法不同，这里剩下的是设备
			continue
		}
		if p, err := filepath.EvalSymlinks(filepath.Join(devicesDir, bus)); err != nil || !allowVirtual && strings.Contains(p, "/vhci_hcd") {
			continue
		}
		d := Device{VID: attr(bus, "idVendor"), PID: attr(bus, "idProduct"), Serial: attr(bus, "serial"), Bus: bus}
		if d.VID == "" {
			continue // 刚刚拔出
		}
		d.Name = strings.TrimSpace(attr(bus, "manufacturer") + " " + attr(bus, "product"))
		out = append(out, d)
	}
	return out, nil
}

// 一个设备同一时刻只做一件事：上一次的归还没做完，不能再接管。
var stubMu sync.Mutex

func (h system) Open(ctx context.Context, d Device) (net.Conn, error) {
	if err := module("usbip-host", stubDir); err != nil {
		return nil, err
	}
	stubMu.Lock()
	defer stubMu.Unlock()
	fail := func(err error) error { return msg.UsbTakeOverFailed().With(err) }
	if driverOf(d.Bus) == "usbip-host" && attr(d.Bus, "usbip_status") != "1" {
		return nil, ErrBusy
	}
	if err := bind(d.Bus); err != nil {
		giveBack(d.Bus)
		return nil, fail(err)
	}
	c, kernel, err := socketPair()
	if err != nil {
		giveBack(d.Bus)
		return nil, fail(err)
	}
	rec := record(d.Bus)
	err = write(filepath.Join(devicesDir, d.Bus, "usbip_sockfd"), strconv.Itoa(kernel))
	_ = unix.Close(kernel) // 内核另外持有它
	if err != nil {
		_ = c.Close()
		giveBack(d.Bus)
		return nil, fail(err)
	}
	return &prefixed{Conn: c, head: rec[:], end: sync.OnceFunc(func() {
		stubMu.Lock()
		defer stubMu.Unlock()
		// 内核发现连接断开后复位设备，这时换驱动会失败
		for i := 0; i < 60 && attr(d.Bus, "usbip_status") == "2"; i++ {
			time.Sleep(50 * time.Millisecond)
		}
		giveBack(d.Bus)
	})}, nil
}

// Recover 归还上次没有正常退出时留下的设备；正在使用的不动。
func (h system) Recover(d Device) {
	stubMu.Lock()
	defer stubMu.Unlock()
	if driverOf(d.Bus) == "usbip-host" && attr(d.Bus, "usbip_status") == "1" {
		giveBack(d.Bus)
		h.log.Info("USB device left over from the last run returned to this computer", "bus", d.Bus)
	}
}

// bind 让 usbip-host 接管设备。
func bind(bus string) error {
	switch drv := driverOf(bus); drv {
	case "usbip-host":
		return nil // 上次没有正常退出，或使用者自己用 usbip 命令绑定的
	case "":
	default:
		if err := write(filepath.Join(devicesDir, bus, "driver", "unbind"), bus); err != nil {
			return err
		}
	}
	if err := write(filepath.Join(stubDir, "match_busid"), "add "+bus); err != nil {
		return err
	}
	if err := write(filepath.Join(stubDir, "bind"), bus); err != nil {
		return err
	}
	if got := driverOf(bus); got != "usbip-host" {
		return fmt.Errorf("the device is bound to %q", got)
	}
	return nil
}

// giveBack 让系统原来的驱动重新接管。设备已经拔出时各步失败，不要紧。
func giveBack(bus string) {
	if driverOf(bus) == "usbip-host" {
		_ = write(filepath.Join(stubDir, "unbind"), bus)
	}
	_ = write(filepath.Join(stubDir, "match_busid"), "del "+bus)
	_ = write(filepath.Join(stubDir, "rebind"), bus)
	if driverOf(bus) == "" {
		_ = write("/sys/bus/usb/drivers_probe", bus)
	}
}

func write(path, value string) error {
	f, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.WriteString(value)
	return err
}

// record 读出设备的描述。要在接管之后读：设备号可能变了。
func record(bus string) Record {
	var r Record
	path, _ := filepath.EvalSymlinks(filepath.Join(devicesDir, bus))
	copy(r[:busOffset-1], path)
	copy(r[busOffset:busOffset+31], bus)
	be.PutUint32(r[288:], uint32(number(bus, "busnum", 10)))
	be.PutUint32(r[292:], uint32(number(bus, "devnum", 10)))
	speed := map[string]uint32{"1.5": 1, "12": 2, "480": 3}[attr(bus, "speed")]
	if speed == 0 {
		speed = speedSuper
	}
	be.PutUint32(r[296:], speed)
	be.PutUint16(r[300:], uint16(number(bus, "idVendor", 16)))
	be.PutUint16(r[302:], uint16(number(bus, "idProduct", 16)))
	be.PutUint16(r[304:], uint16(number(bus, "bcdDevice", 16)))
	for i, name := range []string{"bDeviceClass", "bDeviceSubClass", "bDeviceProtocol", "bConfigurationValue", "bNumConfigurations", "bNumInterfaces"} {
		base := 10
		if i < 3 {
			base = 16
		}
		r[306+i] = byte(number(bus, name, base))
	}
	return r
}

// socketPair 返回一条连接与它的另一端，后者交给内核。
func socketPair() (net.Conn, int, error) {
	fds, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return nil, 0, err
	}
	f := os.NewFile(uintptr(fds[0]), "usbip")
	c, err := net.FileConn(f)
	_ = f.Close()
	if err != nil {
		_ = unix.Close(fds[1])
		return nil, 0, err
	}
	return c, fds[1], nil
}

var portMu sync.Mutex // 找到空的端口到用上它之间，不能有别的设备插进来

func attach(_ context.Context, c net.Conn, rec *Record, attached func()) error {
	if err := module("vhci-hcd", vhciDir); err != nil {
		return err
	}
	local, kernel, err := socketPair()
	if err != nil {
		return msg.UsbAttachFailed().With(err)
	}
	portMu.Lock()
	port, err := freePort(rec.speed() >= speedSuper)
	if err == nil {
		err = write(filepath.Join(vhciDir, "attach"), fmt.Sprintf("%d %d %d %d", port, kernel, rec.devID(), rec.speed()))
	}
	portMu.Unlock()
	_ = unix.Close(kernel)
	if err != nil {
		_ = local.Close()
		return msg.UsbAttachFailed().With(err)
	}
	attached()
	relay(c, local) // 连接断开后内核随即移除设备
	return nil
}

// freePort 找一个空的虚拟端口；高速与超高速的设备各用各的。
func freePort(super bool) (int, error) {
	files, _ := filepath.Glob(filepath.Join(vhciDir, "status*"))
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			return 0, err
		}
		if p, ok := parsePorts(string(b), super); ok {
			return p, nil
		}
	}
	return 0, errors.New("no free vhci port")
}
