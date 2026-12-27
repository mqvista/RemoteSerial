// mkicon 从同一组几何参数生成全部图标，仓库里不放来源不明的图片。在仓库根目录运行：
//
//	go run ./tools/mkicon
//
// 标志是串口接头的轮廓，被一道信号跳变沿分成咬合的两半；凹槽同时构成字母 S。
// 每个尺寸单独计算并把凹槽与边缘对齐到像素，不由大图缩小得来，见 mark.go。
package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"

	"github.com/tc-hib/winres"
)

// Windows 在 100% 到 400% 各缩放比例下，会用到的小图标（16 起）、任务栏（24 起）、大图标（32 起）与桌面图标（48 起）。
var appSizes = []int{16, 20, 24, 28, 30, 32, 36, 40, 42, 48, 54, 56, 60, 64, 72, 80, 84, 96, 120, 128, 144, 192, 256}

// 托盘库按大图标尺寸取图，再由系统缩小一半放进托盘，所以图是两倍大小，边缘对齐到 2 个像素，缩小后仍然清晰。
var traySizes = []int{16, 20, 24, 28, 32, 36, 40, 48, 56, 64}

func main() {
	if err := run("."); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(root string) error {
	app := appICO()
	files := map[string][]byte{
		"internal/shell/icon.ico":      app,
		"internal/shell/icon_tray.ico": trayICO(),
		// 菜单栏图标是模板图：系统只用它的形状，按菜单栏深浅自动上色。16 pt 的 2 倍图。
		"internal/shell/icon_tray.png":    encode(markImage(32, 2, black, black)),
		"deploy/macos/rsagent.icns":       icns(),
		"web/public/favicon.svg":          []byte(markSVG(smallMark, trayTop, trayBottom)),
		"web/public/apple-touch-icon.png": encode(tileImage(180, 0, 0)),
		"docs/images/logo.svg":            []byte(markSVG(largeMark, green, deep)),
		"docs/images/logo-dark.svg":       []byte(markSVG(largeMark, light, green)),
		"docs/images/logo-app.svg":        []byte(tileSVG()),
	}
	syso, err := resource(app)
	if err != nil {
		return err
	}
	files["cmd/rsagent/rsrc_windows_amd64.syso"] = syso
	for name, data := range files {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(p, data, 0o644); err != nil {
			return err
		}
	}
	return nil
}

func appICO() []byte {
	var imgs []image.Image
	for _, n := range appSizes {
		imgs = append(imgs, tileImage(n, 0, tileRadius))
	}
	return ico(imgs)
}

func trayICO() []byte {
	var imgs []image.Image
	for _, n := range traySizes {
		imgs = append(imgs, markImage(2*n, 2, trayTop, trayBottom))
	}
	return ico(imgs)
}

func encode(m image.Image) []byte {
	var b bytes.Buffer
	if err := (&png.Encoder{CompressionLevel: png.BestCompression}).Encode(&b, m); err != nil {
		panic(err) // 写入内存不会失败
	}
	return b.Bytes()
}

func ico(imgs []image.Image) []byte {
	le := binary.LittleEndian
	out := le.AppendUint16(nil, 0)
	out = le.AppendUint16(out, 1)
	out = le.AppendUint16(out, uint16(len(imgs)))
	var body []byte
	for _, m := range imgs {
		data := encode(m)
		side := byte(m.Bounds().Dx()) // 256 按格式写成 0
		out = append(out, side, side, 0, 0)
		out = le.AppendUint16(out, 1)
		out = le.AppendUint16(out, 32)
		out = le.AppendUint32(out, uint32(len(data)))
		out = le.AppendUint32(out, uint32(6+16*len(imgs)+len(body)))
		body = append(body, data...)
	}
	return append(out, body...)
}

// icns 按苹果的图标网格留边：1024 的画布里图形占 824。
func icns() []byte {
	var body []byte
	for _, e := range []struct {
		kind string
		size int
	}{
		{"icp4", 16}, {"ic11", 32}, {"icp5", 32}, {"ic12", 64}, {"ic07", 128}, {"ic13", 256},
		{"ic08", 256}, {"ic14", 512}, {"ic09", 512}, {"ic10", 1024},
	} {
		data := encode(tileImage(e.size, 100.0/1024, tileRadius))
		body = append(body, e.kind...)
		body = binary.BigEndian.AppendUint32(body, uint32(8+len(data)))
		body = append(body, data...)
	}
	out := binary.BigEndian.AppendUint32([]byte("icns"), uint32(8+len(body)))
	return append(out, body...)
}

// resource 生成链接进 rsagent.exe 的图标资源，资源管理器、快捷方式与固定的任务栏图标取自这里。
func resource(app []byte) ([]byte, error) {
	icon, err := winres.LoadICO(bytes.NewReader(app))
	if err != nil {
		return nil, err
	}
	var rs winres.ResourceSet
	if err := rs.SetIcon(winres.ID(1), icon); err != nil {
		return nil, err
	}
	var b bytes.Buffer
	if err := rs.WriteObject(&b, winres.ArchAMD64); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}
