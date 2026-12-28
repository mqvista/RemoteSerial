package usb

import (
	"errors"
	"fmt"
	"io"
	"net"
	"time"
)

// Windows 上两端都用 USB/IP 的 TCP 接口，接入前有一次请求与应答。放在各系统都编译的文件里，测试才跑得到。

// requestImport 向本机的共享端要一个设备。成功后连接上是 USB/IP 的数据。
func requestImport(c net.Conn, bus string) (Record, error) {
	var rec Record
	req := make([]byte, 8+32)
	be.PutUint16(req, usbipVersion)
	be.PutUint16(req[2:], opReqImport)
	copy(req[8:8+31], bus)
	if _, err := c.Write(req); err != nil {
		return rec, err
	}
	head := make([]byte, 8)
	if _, err := io.ReadFull(c, head); err != nil {
		return rec, err
	}
	switch status := be.Uint32(head[4:]); {
	case be.Uint16(head[2:]) != opRepImport:
		return rec, errors.New("unexpected USB/IP reply")
	case status == 2: // ST_DEV_BUSY
		return rec, ErrBusy
	case status != 0:
		return rec, fmt.Errorf("USB/IP status %d", status)
	}
	_, err := io.ReadFull(c, rec[:])
	return rec, err
}

// answerImport 答复本机使用端的接入请求。
func answerImport(c net.Conn, rec *Record) error {
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	req := make([]byte, 8+32)
	if _, err := io.ReadFull(c, req); err != nil {
		return err
	}
	bus := rec.bus()
	if be.Uint16(req[2:]) != opReqImport || string(req[8:8+len(bus)+1]) != bus+"\x00" {
		return errors.New("unexpected USB/IP request")
	}
	reply := make([]byte, 8, 8+recordSize)
	be.PutUint16(reply, usbipVersion)
	be.PutUint16(reply[2:], opRepImport)
	if _, err := c.Write(append(reply, rec[:]...)); err != nil {
		return err
	}
	return c.SetDeadline(time.Time{})
}
