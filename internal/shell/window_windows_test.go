package shell

import (
	"runtime"
	"testing"
	"time"
)

// 窗口没有及时回应时，任务栏用窗口类上的图标；没有的话显示成系统的灰色通用图标。
func TestWindowClassHasIcons(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	registerClass()
	hwnd := createWindow(windowClass, "", wsOverlapped, 0, 0, 100, 100, 0) // 不显示
	if hwnd == 0 {
		t.Fatal("cannot create the window")
	}
	defer procDestroyWindow.Call(hwnd)
	const gclpIcon, gclpIconSmall = -14, -34
	get := user32.NewProc("GetClassLongPtrW")
	for _, i := range []int{gclpIcon, gclpIconSmall} {
		if h, _, _ := get.Call(hwnd, uintptr(i)); h == 0 {
			t.Errorf("class value %d: no icon", i)
		}
	}
}

// 滑块一直在进度条之内，并且从左走到右。
func TestBarStaysInside(t *testing.T) {
	last := -1.0
	for ms := 0; ms < 1200; ms += 10 {
		from, to := barAt(time.Duration(ms) * time.Millisecond)
		if from < 0 || to > 1 || from > to {
			t.Fatalf("%d ms: %v to %v", ms, from, to)
		}
		if to < last {
			t.Fatalf("%d ms: moved back from %v to %v", ms, last, to)
		}
		last = to
	}
}
