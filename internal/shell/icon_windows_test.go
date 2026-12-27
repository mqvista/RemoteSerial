package shell

import (
	"bytes"
	"image/png"
	"testing"
)

// 每个缩放比例都要取到同样大小或更大的图，不能把小图放大。
func TestIcoEntryNeverUpscales(t *testing.T) {
	for _, size := range []int{16, 20, 24, 28, 32, 36, 40, 48, 56, 64, 80, 96, 112, 128} {
		img, err := png.Decode(bytes.NewReader(icoEntry(iconICO, size)))
		if err != nil {
			t.Fatalf("%d px: %v", size, err)
		}
		if w := img.Bounds().Dx(); w < size || w > size*5/4 {
			t.Errorf("需要 %d px，取到 %d px", size, w)
		}
	}
	if img, err := png.Decode(bytes.NewReader(icoEntry(iconICO, 512))); err != nil || img.Bounds().Dx() != 256 {
		t.Errorf("超出范围时应取最大一档: %v", err)
	}
}
