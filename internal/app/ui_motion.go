package app

import (
	"image"
	"math"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var (
	// vaulSheetSpring 对齐 Vaul / Apple 原生底部抽屉的柔和无回弹收尾弹簧曲线。
	vaulSheetSpring = ui.SpringOptions{Duration: 340 * time.Millisecond, Bounce: 0.05}
	// segPillSpring 对齐 Motion Primitives / mygo-music 的分段滑动胶囊弹簧曲线。
	segPillSpring = ui.Animation{Spring: ui.SpringOptions{Duration: 280 * time.Millisecond, Bounce: 0.09}}
	// navPillSpring 底部导航栏激活胶囊横向滑动弹簧曲线。
	navPillSpring = ui.Animation{Spring: ui.SpringOptions{Duration: 310 * time.Millisecond, Bounce: 0.14}}
	// artFadeAnim 封面图加载完成后的柔和淡入时长，消除网络图片突然闪现感。
	artFadeAnim = ui.Animation{Duration: 280 * time.Millisecond, NonMotion: true}
)

// extractDominantAccent 借鉴 egoist/mygo-music 与 OuterTune 的饱和度加权 HSV 色相桶算法，
// 精准提取封面中最具代表性的主题色，彻底避免简单 RGB 求平均导致的灰暗偏色。
func extractDominantAccent(img image.Image) style.Color {
	small := shrinkImageRGBA(img, 24)
	if small == nil {
		return style.Hex("#36253a")
	}
	const buckets = 18
	var weight [buckets]float64
	var sum [buckets][3]float64
	var gray [3]float64
	n := len(small.Pix) / 4
	if n == 0 {
		return style.Hex("#36253a")
	}
	for i := 0; i < len(small.Pix); i += 4 {
		r := float64(small.Pix[i]) / 255
		g := float64(small.Pix[i+1]) / 255
		b := float64(small.Pix[i+2]) / 255
		h, s, v := rgbToHSV(r, g, b)
		gray[0] += r
		gray[1] += g
		gray[2] += b
		if s < 0.15 || v < 0.15 {
			continue
		}
		w := s * s * v
		k := int(h/360*buckets) % buckets
		if k < 0 {
			k += buckets
		}
		weight[k] += w
		sum[k][0] += r * w
		sum[k][1] += g * w
		sum[k][2] += b * w
	}
	best := 0
	for k := 1; k < buckets; k++ {
		if weight[k] > weight[best] {
			best = k
		}
	}
	if weight[best] < 1.2 {
		return style.RGB(
			uint8(clamp01(gray[0]/float64(n))*255),
			uint8(clamp01(gray[1]/float64(n))*255),
			uint8(clamp01(gray[2]/float64(n))*255),
		)
	}
	w := weight[best]
	return style.RGB(
		uint8(clamp01(sum[best][0]/w)*255),
		uint8(clamp01(sum[best][1]/w)*255),
		uint8(clamp01(sum[best][2]/w)*255),
	)
}

// blurCoverBackdrop 借鉴 egoist/mygo-music 的柔焦背景方案：
// 将封面缩至 48×48、提升 1.45× 饱和度模拟彩色玻璃透光感，再做 3 遍半径 5 的盒式模糊，
// GPU 线性放大铺满全屏播放页几乎零开销且如丝顺滑。
func blurCoverBackdrop(img image.Image) *ui.Bitmap {
	const n = 48
	small := shrinkImageRGBA(img, n)
	if small == nil {
		return nil
	}
	px := make([][3]float64, n*n)
	for i := range px {
		r := float64(small.Pix[4*i])
		g := float64(small.Pix[4*i+1])
		b := float64(small.Pix[4*i+2])
		l := 0.299*r + 0.587*g + 0.114*b
		px[i] = [3]float64{
			l + (r-l)*1.45,
			l + (g-l)*1.45,
			l + (b-l)*1.45,
		}
	}
	tmp := make([][3]float64, n*n)
	for range 3 {
		boxBlurRGB(px, tmp, n, 5)
	}
	out := image.NewRGBA(image.Rect(0, 0, n, n))
	for i, p := range px {
		for ch := range 3 {
			v := math.Max(0, math.Min(255, p[ch]))
			out.Pix[4*i+ch] = uint8(v)
		}
		out.Pix[4*i+3] = 255
	}
	return ui.NewBitmap(out)
}

// backdropGradientColors 依据封面主色生成深邃统一的上下渐变色，确保在任何明亮或灰暗封面下，
// 顶栏状态栏图标与白色控件始终保持高对比度且富有专辑色相氛围。
func backdropGradientColors(tint style.Color) (top, foot style.Color) {
	h, s, _ := rgbToHSV(float64(tint.R)/255, float64(tint.G)/255, float64(tint.B)/255)
	if s > 0.12 {
		s = min(max(s*1.22, 0.42), 0.64)
		return hsvToColor(h, s, 0.28), hsvToColor(h, min(s*1.05, 0.68), 0.12)
	}
	// 无彩色（黑白灰）封面回退为高级冷炭蓝黑，避免死灰发雾
	return style.Hex("#20222B"), style.Hex("#0B0B10")
}

func shrinkImageRGBA(img image.Image, size int) *image.RGBA {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 || size <= 0 {
		return nil
	}
	out := image.NewRGBA(image.Rect(0, 0, size, size))
	for y := range size {
		sy := b.Min.Y + y*h/size
		for x := range size {
			sx := b.Min.X + x*w/size
			r, g, bl, _ := img.At(sx, sy).RGBA()
			idx := (y*size + x) * 4
			out.Pix[idx] = uint8(r >> 8)
			out.Pix[idx+1] = uint8(g >> 8)
			out.Pix[idx+2] = uint8(bl >> 8)
			out.Pix[idx+3] = 255
		}
	}
	return out
}

func boxBlurRGB(px, tmp [][3]float64, n, r int) {
	clamp := func(i int) int { return max(0, min(n-1, i)) }
	d := float64(2*r + 1)
	for y := range n {
		for x := range n {
			var s [3]float64
			for k := -r; k <= r; k++ {
				p := px[y*n+clamp(x+k)]
				s[0] += p[0]
				s[1] += p[1]
				s[2] += p[2]
			}
			tmp[y*n+x] = [3]float64{s[0] / d, s[1] / d, s[2] / d}
		}
	}
	for y := range n {
		for x := range n {
			var s [3]float64
			for k := -r; k <= r; k++ {
				p := tmp[clamp(y+k)*n+x]
				s[0] += p[0]
				s[1] += p[1]
				s[2] += p[2]
			}
			px[y*n+x] = [3]float64{s[0] / d, s[1] / d, s[2] / d}
		}
	}
}

func rgbToHSV(r, g, b float64) (h, s, v float64) {
	mx := max(r, max(g, b))
	mn := min(r, min(g, b))
	v = mx
	d := mx - mn
	if mx > 0 {
		s = d / mx
	}
	if d == 0 {
		return 0, s, v
	}
	switch mx {
	case r:
		h = (g - b) / d
		if g < b {
			h += 6
		}
	case g:
		h = (b-r)/d + 2
	case b:
		h = (r-g)/d + 4
	}
	h *= 60
	return h, s, v
}

func hsvToColor(h, s, v float64) style.Color {
	c := v * s
	x := c * (1 - math.Abs(math.Mod(h/60, 2)-1))
	m := v - c
	var r, g, b float64
	switch {
	case h < 60:
		r, g = c, x
	case h < 120:
		r, g = x, c
	case h < 180:
		g, b = c, x
	case h < 240:
		g, b = x, c
	case h < 300:
		r, b = x, c
	default:
		r, b = c, x
	}
	return style.RGB(
		uint8(clamp01(r+m)*255+0.5),
		uint8(clamp01(g+m)*255+0.5),
		uint8(clamp01(b+m)*255+0.5),
	)
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// renderFadeCover 在占位底上以 280ms 柔和淡入真实封面，避免滚动列表时图片生硬闪现。
// 可通过 imgAttrs 传入 style.Radius(...) 让图片在着色器中原生圆角绘制，避免在外层叠加
// style.Overflow(style.Clip) 触发滚动/越界缩放时的 CPU 裁剪蒙版重绘。
// 占位背景色请直接放入 placeholderAttrs（或留空），封面淡入完成后会随 LiveOpacity 归零自动跳过绘制，避免无效过绘。
func renderFadeCover(getBmp func() *ui.Bitmap, iconSize float32, fallbackColor func() style.Color, imgAttrs ...style.Attr) {
	renderFadeCoverWithPlaceholder(getBmp, iconSize, fallbackColor, nil, imgAttrs...)
}

func renderFadeCoverWithPlaceholder(getBmp func() *ui.Bitmap, iconSize float32, fallbackColor func() style.Color, placeholderBg func() style.Color, imgAttrs ...style.Attr) {
	alpha := ui.AnimateTo(func() float32 {
		if getBmp() != nil {
			return 1
		}
		return 0
	}, artFadeAnim)
	phAttrs := make([]style.Attr, 0, 6+len(imgAttrs))
	phAttrs = append(phAttrs,
		style.Width(style.Fill),
		style.Height(style.Fill),
		style.Align(style.Center),
		style.Justify(style.Center),
		ui.LiveOpacity(func() float32 { return 1 - alpha.Get() }),
	)
	if placeholderBg != nil {
		phAttrs = append(phAttrs, style.Background(placeholderBg))
	}
	phAttrs = append(phAttrs, imgAttrs...)
	ui.Column().Style(phAttrs...).PassThrough(true).Children(func() {
		ui.Text("♪").Style(style.FontSize(iconSize), style.TextColor(fallbackColor))
	})
	ui.Show(func() bool { return getBmp() != nil }, func() {
		attrs := make([]style.Attr, 0, 6+len(imgAttrs))
		attrs = append(attrs,
			style.Position(style.Absolute),
			style.Top(0),
			style.Left(0),
			style.Right(0),
			style.Bottom(0),
			ui.LiveOpacity(alpha),
		)
		attrs = append(attrs, imgAttrs...)
		ui.Image(func() ui.ImageSource { return getBmp() }).Fit(ui.Cover).Style(attrs...).PassThrough(true)
	})
}
