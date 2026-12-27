package main

import (
	"bytes"
	"encoding/binary"
	"image/png"
	"testing"
)

// 小尺寸下凹槽必须完全透明、两侧完全不透明，否则显示出来就是糊的。
func TestSmallMarksAreCrisp(t *testing.T) {
	for _, n := range traySizes {
		img := markImage(2*n, 2, trayTop, trayBottom)
		x := 2 * (n * 65 / 100) // 穿过右侧凹槽，避开圆角
		var last uint8
		edges := 0
		for y := 0; y < 2*n; y++ {
			a := img.NRGBAAt(x, y).A
			if a != 0 && a != 255 {
				t.Errorf("%d px: 列 %d 行 %d 边缘未对齐像素（alpha %d）", n, x, y, a)
			}
			if a != last {
				edges++
				if y%2 != 0 {
					t.Errorf("%d px: 行 %d 的边缘缩小一半后会变糊", n, y)
				}
			}
			last = a
		}
		if edges != 4 {
			t.Errorf("%d px: 应有上下两段，实际边缘 %d 处", n, edges)
		}
	}
}

func TestICOEntriesMatchTheirSize(t *testing.T) {
	data := appICO()
	if got := int(binary.LittleEndian.Uint16(data[4:])); got != len(appSizes) {
		t.Fatalf("ICO 有 %d 档，应为 %d", got, len(appSizes))
	}
	for i, n := range appSizes {
		e := data[6+16*i:]
		size, off := binary.LittleEndian.Uint32(e[8:]), binary.LittleEndian.Uint32(e[12:])
		img, err := png.Decode(bytes.NewReader(data[off : off+size]))
		if err != nil {
			t.Fatal(err)
		}
		if img.Bounds().Dx() != n || int(e[0]) != n%256 {
			t.Errorf("第 %d 档应为 %d，目录写 %d，图宽 %d", i, n, e[0], img.Bounds().Dx())
		}
	}
}
