package rfc2217

import (
	"errors"
	"io"
)

// decoder 从连接里分出数据与 telnet 命令，两端共用。
type decoder struct {
	r      io.Reader
	option func(st parseState, opt byte) error // WILL、WONT、DO、DONT
	sub    func(b []byte) error                // IAC SB … IAC SE

	st     parseState
	sbBuf  []byte
	sbIac  bool
	pend   []byte // 已解码待返回给 Read 的数据
	pendAt int
}

type parseState int

const (
	stData parseState = iota
	stIAC
	stWill
	stWont
	stDo
	stDont
	stSB
)

// Read 返回去掉协商后的数据。
func (d *decoder) Read(p []byte) (int, error) {
	for {
		if d.pendAt < len(d.pend) {
			n := copy(p, d.pend[d.pendAt:])
			d.pendAt += n
			if d.pendAt >= len(d.pend) {
				d.pend = d.pend[:0]
				d.pendAt = 0
			}
			return n, nil
		}
		// 批量读取一段原始字节再解析，避免逐字节系统调用。
		buf := make([]byte, 4096)
		n, err := d.r.Read(buf)
		if n > 0 {
			if perr := d.feed(buf[:n]); perr != nil {
				return 0, perr
			}
		}
		if err != nil {
			if d.pendAt < len(d.pend) {
				continue
			}
			return 0, err
		}
	}
}

// feed 把原始字节过一遍状态机，数据进 pend，命令即时处理。
func (d *decoder) feed(buf []byte) error {
	for _, c := range buf {
		switch d.st {
		case stData:
			if c == iac {
				d.st = stIAC
			} else {
				d.pend = append(d.pend, c)
			}
		case stIAC:
			switch c {
			case iac:
				d.pend = append(d.pend, iac)
				d.st = stData
			case will:
				d.st = stWill
			case wont:
				d.st = stWont
			case do:
				d.st = stDo
			case dont:
				d.st = stDont
			case sb:
				d.st = stSB
				d.sbBuf = d.sbBuf[:0]
				d.sbIac = false
			default:
				// NOP、GA 等无参数命令
				d.st = stData
			}
		case stWill, stWont, stDo, stDont:
			if err := d.option(d.st, c); err != nil {
				return err
			}
			d.st = stData
		case stSB:
			if d.sbIac {
				d.sbIac = false
				if c == se {
					if err := d.sub(d.sbBuf); err != nil {
						return err
					}
					d.st = stData
					continue
				}
				if c == iac {
					d.sbBuf = append(d.sbBuf, iac)
					continue
				}
				// 非法序列，丢弃
				d.sbBuf = append(d.sbBuf, iac, c)
				continue
			}
			if c == iac {
				d.sbIac = true
				continue
			}
			d.sbBuf = append(d.sbBuf, c)
			if len(d.sbBuf) > 1024 {
				return errors.New("rfc2217: subnegotiation too long")
			}
		}
	}
	return nil
}

// escape 把数据中的 IAC 写成两个，追加到 out。
func escape(out, p []byte) []byte {
	for _, c := range p {
		if c == iac {
			out = append(out, iac)
		}
		out = append(out, c)
	}
	return out
}

// command 编码一条 COM-PORT-OPTION 子协商。
func command(cmd byte, data []byte) []byte {
	return append(escape([]byte{iac, sb, optComPort, cmd}, data), iac, se)
}
