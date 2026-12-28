//go:build windows || darwin

package deploy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"rsagent/internal/msg"
	"rsagent/internal/netproxy"
)

// 下载与安装分开：下载由发起的进程做，才能报告进度与取消；安装在 Windows 上由提权的子进程做，
// 两者以数据目录里的文件交接，安装前总是重新核对。

const stallLimit = 60 * time.Second // 这么久没有收到数据就放弃

// USBIPURL 是驱动的下载地址，供使用者改用浏览器下载。
func USBIPURL() string { return usbipURL }

func usbipPackage(o Options) string { return filepath.Join(o.DataDir, "usbip-download"+usbipExt) }

// FetchUSBIP 下载虚拟串口的驱动，供随后的 ActionUSBIPInstall 使用。
func FetchUSBIP(ctx context.Context, o Options, progress func(received, total int64)) error {
	path := usbipPackage(o)
	if f, err := os.Open(path); err == nil { // 上次下载好而没有装成的，例如取消了管理员授权
		err = checkSum(f, usbipSHA256)
		f.Close()
		if err == nil {
			return nil
		}
	}
	err := download(ctx, usbipURL, path, progress)
	if err == nil {
		var f *os.File
		if f, err = os.Open(path); err == nil {
			err = checkSum(f, usbipSHA256)
			f.Close()
		}
	}
	if err != nil {
		_ = os.Remove(path)
		if ctx.Err() != nil {
			return msg.UpdateCanceled()
		}
	}
	return err
}

// download 从作者的发布页下载虚拟串口的驱动。
func download(ctx context.Context, url, path string, progress func(received, total int64)) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	stall := time.AfterFunc(stallLimit, func() { cancel(errors.New("no data received")) })
	defer stall.Stop()
	fail := func(err error) error {
		if ctx.Err() != nil {
			err = context.Cause(ctx)
		}
		return msg.UpdateDownloadFailed().With(err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	client := &http.Client{Transport: &http.Transport{Proxy: netproxy.ForUpdate, ForceAttemptHTTP2: true}}
	defer client.CloseIdleConnections()
	resp, err := client.Do(req)
	if err != nil {
		return fail(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fail(fmt.Errorf("HTTP %d", resp.StatusCode))
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	total := max(resp.ContentLength, 0)
	progress(0, total)
	buf := make([]byte, 64<<10)
	for received := int64(0); ; {
		n, err := resp.Body.Read(buf)
		if n > 0 {
			stall.Reset(stallLimit)
			if _, err := f.Write(buf[:n]); err != nil {
				f.Close()
				return err
			}
			received += int64(n)
			progress(received, total)
		}
		if err == io.EOF {
			return f.Close()
		}
		if err != nil {
			f.Close()
			return fail(err)
		}
	}
}

// checkSum 核对下载的文件就是验证过的那一份。
func checkSum(r io.Reader, want string) error {
	sum := sha256.New()
	if _, err := io.Copy(sum, r); err != nil {
		return err
	}
	if hex.EncodeToString(sum.Sum(nil)) != want {
		return msg.VirtualBadInstaller()
	}
	return nil
}
