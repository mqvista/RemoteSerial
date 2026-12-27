package link

import (
	"bufio"
	"errors"
	"fmt"
	"net"
	"net/http"
	"time"
)

// Tailscale 上的控制端连到被控端的管理端口，用 HTTP 升级换成本协议。不另开端口，已有的 ACL 与白名单照样适用。
const (
	UpgradePath  = "/api/link"
	upgradeProto = "rsagent-link"
)

// UpgradeError 是对方没有同意升级时的 HTTP 状态码。
type UpgradeError struct{ Status int }

func (e *UpgradeError) Error() string {
	return fmt.Sprintf("link: upgrade refused: %s", http.StatusText(e.Status))
}

// IsUpgrade 报告请求是否要换成本协议。浏览器不允许网页设置 Upgrade，网页发不出这种请求。
func IsUpgrade(r *http.Request) bool {
	return r.Method == http.MethodGet && r.Header.Get("Upgrade") == upgradeProto
}

// AcceptUpgrade 同意升级并接管连接。
func AcceptUpgrade(w http.ResponseWriter) (net.Conn, error) {
	c, rw, err := http.NewResponseController(w).Hijack()
	if err != nil {
		return nil, err
	}
	// 控制端收到 101 之后才会发数据，这里不该有多读到的内容
	if rw.Reader.Buffered() > 0 {
		_ = c.Close()
		return nil, errBadFrame
	}
	_ = c.SetDeadline(time.Now().Add(HandshakeTimeout))
	if _, err := fmt.Fprintf(c, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: %s\r\n\r\n", upgradeProto); err != nil {
		_ = c.Close()
		return nil, err
	}
	return c, nil
}

// Upgrade 在刚建立的连接上请求升级。失败时关闭 c；对方明确不同意时返回 *UpgradeError。
func Upgrade(c net.Conn, host string) error {
	err := upgrade(c, host)
	if err != nil {
		_ = c.Close()
	}
	return err
}

func upgrade(c net.Conn, host string) error {
	_ = c.SetDeadline(time.Now().Add(HandshakeTimeout))
	req, err := http.NewRequest(http.MethodGet, "http://"+host+UpgradePath, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", upgradeProto)
	if err := req.Write(c); err != nil {
		return err
	}
	br := bufio.NewReader(c)
	resp, err := http.ReadResponse(br, req)
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusSwitchingProtocols {
		_ = resp.Body.Close()
		return &UpgradeError{resp.StatusCode}
	}
	if br.Buffered() > 0 {
		return errors.New("link: unexpected data after the upgrade")
	}
	return c.SetDeadline(time.Time{})
}
