package vserial

import (
	"encoding/binary"
	"unicode/utf16"

	"rsagent/internal/rfc2217"
)

// 设备的描述：一个 CDC-ACM 串口，两个接口合为一个功能。
const (
	vendorID  = 0x1209 // pid.codes 的公共厂商号；0001 是测试用的产品号，沿用不改（R-011）
	productID = 0x0001

	epNotify = 1 // 端点 0x81：状态通知
	epOut    = 0x02
	epIn     = 0x82
)

func deviceDescriptor() []byte {
	return []byte{18, 1, 0, 2, 0xEF, 2, 1, 64, vendorID & 0xff, vendorID >> 8, productID & 0xff, productID >> 8, 0, 1, 1, 2, 3, 1}
}

func configDescriptor() []byte {
	b := []byte{9, 2, 0, 0, 2, 1, 0, 0x80, 50,
		8, 11, 0, 2, 2, 2, 1, 0, // 接口关联
		9, 4, 0, 0, 1, 2, 2, 1, 0, // 通信接口
		5, 0x24, 0, 0x10, 1,
		5, 0x24, 1, 0, 1,
		4, 0x24, 2, 6, // 支持参数、控制线与 break
		5, 0x24, 6, 0, 1,
		7, 5, 0x80 | epNotify, 3, 16, 0, 8,
		9, 4, 1, 0, 2, 10, 0, 0, 0, // 数据接口
		7, 5, epOut, 2, 0, 2, 0,
		7, 5, epIn, 2, 0, 2, 0}
	binary.LittleEndian.PutUint16(b[2:], uint16(len(b)))
	return b
}

func stringDescriptor(s string) []byte {
	u := utf16.Encode([]rune(s))
	u = u[:min(len(u), 126)]
	b := []byte{byte(2 + 2*len(u)), 3}
	for _, c := range u {
		b = binary.LittleEndian.AppendUint16(b, c)
	}
	return b
}

// deviceRecord 是 USB/IP 接入答复里的设备信息。
func deviceRecord() []byte {
	b := make([]byte, 312)
	copy(b, "/rsagent/"+busID)
	copy(b[256:], busID)
	be.PutUint32(b[288:], devID>>16)
	be.PutUint32(b[292:], devID&0xffff)
	be.PutUint32(b[296:], 3) // 高速
	be.PutUint16(b[300:], vendorID)
	be.PutUint16(b[302:], productID)
	be.PutUint16(b[304:], 0x0100)
	copy(b[306:], []byte{0xEF, 2, 1, 1, 1, 2})
	return b
}

// serialState 是 SERIAL_STATE 通知。
func serialState(modem byte) []byte { return []byte{0xA1, 0x20, 0, 0, 0, 0, 2, 0, modem, 0} }

// control 处理控制请求，持有 mu；不支持的返回 false。
func (d *device) control(setup [8]byte, data []byte) ([]byte, bool) {
	kind, req, value := setup[0], setup[1], binary.LittleEndian.Uint16(setup[2:])
	switch {
	case kind == 0x80 && req == 6: // GET_DESCRIPTOR
		return d.descriptor(byte(value>>8), byte(value))
	case kind&0x80 != 0 && kind&0x60 == 0 && req == 0: // GET_STATUS
		return []byte{0, 0}, true
	case kind == 0x80 && req == 8: // GET_CONFIGURATION
		return []byte{1}, true
	case kind&0x7f == 0 && (req == 5 || req == 9), kind == 1 && req == 11, kind == 2 && req == 1:
		return nil, true // SET_ADDRESS、SET_CONFIGURATION、SET_INTERFACE、清除端点停顿
	case kind == 0x21 && req == 0x20 && len(data) >= 7: // SET_LINE_CODING
		next := d.current
		next.mode = decodeLine(data)
		d.push(op{set: &next})
		return nil, true
	case kind == 0xA1 && req == 0x21: // GET_LINE_CODING
		return encodeLine(d.current.mode), true
	case kind == 0x21 && req == 0x22: // SET_CONTROL_LINE_STATE
		next := d.current
		next.dtr, next.rts = value&1 != 0, value&2 != 0
		d.push(op{set: &next})
		return nil, true
	case kind == 0x21 && req == 0x23: // SEND_BREAK：毫秒数，0 为结束
		on := value != 0
		d.push(op{brk: &on})
		return nil, true
	}
	return nil, false
}

func (d *device) descriptor(kind, index byte) ([]byte, bool) {
	switch kind {
	case 1:
		return deviceDescriptor(), true
	case 2:
		return configDescriptor(), true
	case 3:
		switch index {
		case 0:
			return []byte{4, 3, 9, 4}, true
		case 1:
			return stringDescriptor("rsagent"), true
		case 2:
			return stringDescriptor(d.o.Name), true
		case 3:
			return stringDescriptor(d.o.Serial), true
		}
	}
	return nil, false
}

const parities = "NOEMS"

func decodeLine(b []byte) rfc2217.Mode {
	m := rfc2217.Mode{Baud: int(binary.LittleEndian.Uint32(b)), StopBits: 1, Parity: 'N', DataBits: int(b[6])}
	if b[4] <= 2 {
		m.StopBits = []float64{1, 1.5, 2}[b[4]]
	}
	if int(b[5]) < len(parities) {
		m.Parity = parities[b[5]]
	}
	return m
}

func encodeLine(m rfc2217.Mode) []byte {
	if m.Baud == 0 {
		m = rfc2217.Mode{Baud: 115200, DataBits: 8, Parity: 'N', StopBits: 1}
	}
	b := binary.LittleEndian.AppendUint32(nil, uint32(m.Baud))
	parity := 0
	for i := range parities {
		if parities[i] == m.Parity {
			parity = i
		}
	}
	return append(b, byte(m.StopBits*2-2), byte(parity), byte(m.DataBits))
}
