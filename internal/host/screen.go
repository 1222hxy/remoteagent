package host

import (
	"bytes"
	"context"
	"image"
	"image/jpeg"
	"os"
	"runtime"
	"sync"

	"github.com/kbinani/screenshot"
	p "remoteagent/internal/protocol"
)

var screenLock sync.Mutex

func captureScreen(ctx context.Context, a mcpArgs) p.Response {
	var display int
	if !a.take("display", &display) || display < 0 || len(a) != 0 {
		return p.Fail(p.Invalid, "无效的显示器编号")
	}
	if !screenLock.TryLock() {
		return p.Fail(p.Busy, "正在截图")
	}
	defer screenLock.Unlock()
	// Avoid an unbounded portal prompt when the compositor requires interaction.
	if runtime.GOOS == "linux" && (os.Getenv("XDG_SESSION_TYPE") == "wayland" || os.Getenv("WAYLAND_DISPLAY") != "") {
		return p.Fail(p.Unsupported, "当前截图仅支持 Windows 桌面或 Linux X11 会话")
	}
	count := screenshot.NumActiveDisplays()
	if count == 0 {
		return p.Fail(p.Unsupported, "找不到可访问的桌面，请在已登录的图形会话中运行执行端")
	}
	if display >= count {
		return p.Fail(p.Invalid, "显示器编号应在 0 到 %d 之间", count-1)
	}
	bounds := screenshot.GetDisplayBounds(display)
	if bounds.Empty() || int64(bounds.Dx())*int64(bounds.Dy()) > 40_000_000 {
		return p.Fail(p.Unsupported, "无法获取显示器范围或分辨率过高")
	}
	if ctx.Err() != nil {
		return p.Fail(p.Unreachable, "截图请求已取消")
	}
	img, err := screenshot.CaptureRect(bounds)
	if err != nil {
		return p.Fail(p.Failure, "截图失败：%v", err)
	}
	return screenResult(img, display, count)
}

func screenResult(img *image.RGBA, display, count int) p.Response {
	var buf bytes.Buffer
	for {
		b := img.Bounds()
		if max(b.Dx(), b.Dy()) <= 2560 {
			buf.Reset()
			if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85}); err != nil {
				return p.Fail(p.Failure, "截图编码失败：%v", err)
			}
			if buf.Len() <= 1<<20 {
				return p.OK(map[string]any{"display": display, "display_count": count, "width": b.Dx(), "height": b.Dy(), "mime_type": "image/jpeg", "data": buf.Bytes()})
			}
		}
		// Average 2x2 pixels so that fine strokes survive downsampling.
		dst := image.NewRGBA(image.Rect(0, 0, (b.Dx()+1)/2, (b.Dy()+1)/2))
		for y := 0; y < b.Dy(); y += 2 {
			for x := 0; x < b.Dx(); x += 2 {
				i := img.PixOffset(b.Min.X+x, b.Min.Y+y)
				right, below := min(1, b.Dx()-1-x)*4, min(1, b.Dy()-1-y)*img.Stride
				for c := range 3 {
					pixels := img.Pix[i+c:]
					sum := int(pixels[0]) + int(pixels[right]) + int(pixels[below]) + int(pixels[right+below])
					dst.Pix[dst.PixOffset(x/2, y/2)+c] = byte((sum + 2) / 4)
				}
				dst.Pix[dst.PixOffset(x/2, y/2)+3] = 255
			}
		}
		img = dst
	}
}
