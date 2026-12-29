package web

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net/http"
	"rsagent/internal/msg"
	"time"

	"github.com/coder/websocket"

	"rsagent/internal/bridge"
)

// 网页终端协议（/ws/term/{id}?mode=rw|ro&from=<log>:<pos>）：
//   - 服务端 → 客户端：第一帧是文本 {"type":"start","log":…,"pos":…,"resumed":…,"time":…}，说明接下来的内容从哪里
//     开始；没有这一帧的是旧版本，不标缺失，也不能续传。
//     二进制帧是一条或多条流量记录，每条为
//     方向(1 字节：0 RX 设备输出，1 TX TCP 客户端写入，2 TX 网页终端写入串口，3 RX 网页终端发给 TCP 客户端，
//     4 这里缺了一段，数据是缺失的字节数，8 字节大端)
//     + 时间(8 字节，Unix 微秒，大端) + 长度(4 字节，大端) + 数据；
//     其余文本帧是 JSON 状态 {"type":"status",...}
//   - 客户端 → 服务端：二进制帧写入串口（rw 模式）；文本帧是控制命令
//     {"type":"break"} {"type":"dtr","on":true} {"type":"rts","on":false}
//     {"type":"client","data":"<base64>"} 把数据发给当前连接的 TCP 客户端（网络端）
// 位置 pos 是累计字节数：客户端把收到的数据与缺失的字节数加上去，重连时用 from 带回，就从那里接着发（resumed 为真）。
// 没有带、或历史已重新开始（log 不同）时，先发最近约 64KB 的双向历史。

const termRecordHeader = 13

// appendRecord 把一块流量编码进终端帧。
func appendRecord(dst []byte, c bridge.Chunk) []byte {
	var h [termRecordHeader]byte
	h[0] = byte(c.Dir)
	binary.BigEndian.PutUint64(h[1:9], uint64(c.Time.UnixMicro()))
	binary.BigEndian.PutUint32(h[9:13], uint32(len(c.Data)))
	return append(append(dst, h[:]...), c.Data...)
}

// termFrameLimit 是合并多条记录时单帧的大致上限。
const termFrameLimit = 32 << 10

type termControl struct {
	Type string `json:"type"`
	On   bool   `json:"on"`
	Data []byte `json:"data,omitempty"` // client：要发给 TCP 客户端的数据（base64）
}

type termStart struct {
	Type    string `json:"type"`
	Log     string `json:"log"`
	Pos     int64  `json:"pos"`
	Resumed bool   `json:"resumed"`
	Time    int64  `json:"time"` // Unix 毫秒
}

// termWriteTimeout 比卡顿长得多：断开重连也接得上，但不必要。
const termWriteTimeout = 20 * time.Second

type termStatus struct {
	Type       string `json:"type"`
	State      string `json:"state"`
	DeviceOpen bool   `json:"deviceOpen"`
	Active     string `json:"active"`
	DTR        bool   `json:"dtr"`
	RTS        bool   `json:"rts"`
	Client     string `json:"client,omitempty"`
	Viewers    int    `json:"viewers"`
	ReadWrite  bool   `json:"readWrite"`
}

func (s *Server) handleTerminal(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if s.deps.Bridges == nil {
		writeErr(w, http.StatusServiceUnavailable, msg.SerialUnavailable())
		return
	}
	b, ok := s.deps.Bridges.Get(id)
	if !ok {
		writeErr(w, http.StatusNotFound, msg.SerialNotFound())
		return
	}
	rw := r.URL.Query().Get("mode") == "rw"
	who := requesterLabel(r)

	c, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		OriginPatterns: wsOriginPatterns(),
	})
	if err != nil {
		return
	}
	defer c.CloseNow()
	c.SetReadLimit(1 << 20)

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	s.deps.Log.Info("web terminal connected", "bridge", id, "rw", rw, "by", who)
	defer s.deps.Log.Info("web terminal disconnected", "bridge", id, "by", who)

	// 改了设置，桥接会换成新的一个，每次用时重新取；历史是同一份
	current := func() (*bridge.Bridge, bool) { return s.deps.Bridges.Get(id) }
	rd := b.Follow(r.URL.Query().Get("from"))
	defer rd.Close()

	write := func(typ websocket.MessageType, p []byte) error {
		wctx, wcancel := context.WithTimeout(ctx, termWriteTimeout)
		defer wcancel()
		return c.Write(wctx, typ, p)
	}
	sendJSON := func(v any) error {
		data, _ := json.Marshal(v)
		return write(websocket.MessageText, data)
	}
	var last termStatus
	sendStatus := func() error {
		b, ok := current()
		if !ok {
			return errors.New("the serial port was removed")
		}
		st := b.Status()
		ts := termStatus{
			Type: "status", State: string(st.State), DeviceOpen: st.DeviceOpen, Active: st.Active,
			DTR: st.DTR, RTS: st.RTS, Client: st.Client, Viewers: st.Viewers, ReadWrite: rw,
		}
		if last == ts {
			return nil
		}
		last = ts
		return sendJSON(ts)
	}

	start := termStart{Type: "start", Log: rd.Log(), Pos: rd.Position(), Resumed: rd.Resumed, Time: time.Now().UnixMilli()}
	if sendJSON(start) != nil || sendStatus() != nil {
		return
	}

	// 读取客户端输入
	go func() {
		defer cancel()
		for {
			typ, data, err := c.Read(ctx)
			if err != nil {
				return
			}
			b, ok := current()
			if !ok {
				return
			}
			switch typ {
			case websocket.MessageBinary:
				if !rw {
					continue
				}
				if err := b.WriteDevice(data); err != nil {
					s.deps.Log.Debug("terminal write to the serial port failed", "bridge", id, "err", err)
				}
			case websocket.MessageText:
				var cmd termControl
				if json.Unmarshal(data, &cmd) != nil {
					continue
				}
				if !rw && cmd.Type != "status" {
					continue
				}
				switch cmd.Type {
				case "break":
					_ = b.Break(250 * time.Millisecond)
				case "dtr":
					_ = b.SetDTR(cmd.On)
					s.hub.Notify()
				case "rts":
					_ = b.SetRTS(cmd.On)
					s.hub.Notify()
				case "client":
					if err := b.WriteClient(cmd.Data); err != nil {
						s.deps.Log.Debug("terminal write to the TCP client failed", "bridge", id, "err", err)
					}
				}
			}
		}
	}()

	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		// 一直有内容时，状态也要按时发
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if sendStatus() != nil {
				return
			}
		default:
		}
		// 已经到达的多条记录合成一帧，每条仍保留自己的方向与时间
		if chunks := rd.Next(termFrameLimit); len(chunks) > 0 {
			var frame []byte
			for _, c := range chunks {
				frame = appendRecord(frame, c)
			}
			if write(websocket.MessageBinary, frame) != nil {
				return
			}
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-rd.Ready():
		case <-ticker.C:
			if sendStatus() != nil {
				return
			}
		}
	}
}
