package app

import (
	"image"
	"image/color"
	"testing"

	s "github.com/egoist/mygo/style"
)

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
	if !topBg.IsSet() || !footBg.IsSet() {
		t.Fatalf("backdropGradientColors returned unset colors")
	}
	// 顶部色应比底部更亮，且整体保持深沉可读性
	if int(topBg.R)+int(topBg.G)+int(topBg.B) <= int(footBg.R)+int(footBg.G)+int(footBg.B) {
		t.Fatalf("expected topBg brighter than footBg: top=%+v foot=%+v", topBg, footBg)
	}

	// 纯灰封面应回退为冷炭蓝黑渐变而非发雾死灰
	grayTop, grayFoot := backdropGradientColors(s.RGB(128, 128, 128))
	if grayTop != s.Hex("#20222B") || grayFoot != s.Hex("#0B0B10") {
		t.Fatalf("unexpected neutral fallback: top=%+v foot=%+v", grayTop, grayFoot)
	}

	// 模糊底图不应返回空
	if bmp := blurCoverBackdrop(img); bmp == nil {
		t.Fatalf("blurCoverBackdrop returned nil")
	}
}
