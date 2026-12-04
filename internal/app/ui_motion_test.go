package app

import (
	"image"
	"image/color"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestRubberband(t *testing.T) {
	// 范围内保持 1:1 线性跟手
	if got := rubberband(80, 0, 400, 160); got != 80 {
		t.Fatalf("in-bounds rubberband = %v, want 80", got)
	}
	// 越过上边界（负值）应产生明显阻尼，绝不 1:1 撕裂
	gotUp := rubberband(-120, 0, 400, 160)
	if !(gotUp < 0 && gotUp > -60) {
		t.Fatalf("upward rubberband(-120) = %v, want in (-60, 0)", gotUp)
	}
	// 越过下边界也应产生对称阻尼
	gotDown := rubberband(520, 0, 400, 160)
	if !(gotDown > 400 && gotDown < 460) {
		t.Fatalf("downward rubberband(520) = %v, want in (400, 460)", gotDown)
	}
}

func TestExtractDominantAccentAndBackdrop(t *testing.T) {
	// 构造含大面积中性灰背景 + 高饱和珊瑚红主题区域的模拟封面
	img := image.NewRGBA(image.Rect(0, 0, 64, 64))
	for y := 0; y < 64; y++ {
		for x := 0; x < 64; x++ {
			if x >= 16 && x < 48 && y >= 16 && y < 48 {
				img.SetRGBA(x, y, color.RGBA{R: 230, G: 60, B: 90, A: 255})
			} else {
				img.SetRGBA(x, y, color.RGBA{R: 32, G: 32, B: 36, A: 255})
			}
		}
	}

	accent := extractDominantAccent(img)
	if accent.R < 180 || accent.R <= accent.G+80 {
		t.Fatalf("expected saturated red dominant accent, got %+v", accent)
	}

	topBg, footBg := backdropGradientColors(accent)
	if topBg == (ui.Color{}) || footBg == (ui.Color{}) {
		t.Fatalf("backdropGradientColors returned zero colors")
	}
	// 顶部色应比底部更亮，且整体保持深沉可读性
	if int(topBg.R)+int(topBg.G)+int(topBg.B) <= int(footBg.R)+int(footBg.G)+int(footBg.B) {
		t.Fatalf("expected topBg brighter than footBg: top=%+v foot=%+v", topBg, footBg)
	}

	// 纯灰封面应回退为冷炭蓝黑渐变而非发雾死灰
	grayTop, grayFoot := backdropGradientColors(ui.RGB(128, 128, 128))
	if grayTop != ui.Hex("#20222B") || grayFoot != ui.Hex("#0B0B10") {
		t.Fatalf("unexpected neutral fallback: top=%+v foot=%+v", grayTop, grayFoot)
	}

	// 模糊底图不应返回空
	if bmp := blurCoverBackdrop(img); bmp == nil {
		t.Fatalf("blurCoverBackdrop returned nil")
	}
}
