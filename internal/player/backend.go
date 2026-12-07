package player

import (
	"context"
	"net/http"
	"os"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"mybilibili/internal/cache"
)

// AudioInstance 是底层纯音频播放器实例抽象。
// 桌面端由 mygo/audio 实现；Android 端由 Media3 ExoPlayer + MediaSessionService 实现；
// iOS 端由 AVFoundation (AVPlayer + AVAudioSession) 实现。
type AudioInstance interface {
	Play()
	Pause()
	Stop()
	Close()
	Playing() bool
	Position() time.Duration
	Duration() time.Duration
	Seek(d time.Duration)
	SetVolume(v float64)
	SetSpeed(s float64)
	OnEnd(fn func()) (off func())
}

// AudioBackend 抽象纯音频打开能力。
type AudioBackend interface {
	OpenURL(ctx context.Context, client *http.Client, urls []string, refresh URLRefresher, diskCache *cache.Manager, cacheKey string) (AudioInstance, error)
	OpenFile(f *os.File) (AudioInstance, error)
}

// VideoInstance 抽象跨平台硬件解码视频实例。
// 桌面端封装 mygo/ui/video，Android 端封装 Media3 ExoPlayer + TextureView，
// iOS 端封装 AVPlayer + AVPlayerLayer 原生视图。
type VideoInstance interface {
	Render(c *ui.Context) ui.Element
	Play()
	Pause()
	Close()
	SetMuted(muted bool)
	SetVolume(v float64)
	SetRate(rate float64)
	Seek(d time.Duration)
	Err() error
	Ready() bool
	Position() time.Duration
	Duration() time.Duration
	Buffering() bool
	Playing() bool
	Ended() bool
}

// VideoOpener 抽象原生视频打开能力（主线程或视图安全）。
type VideoOpener interface {
	OpenURL(url string) (VideoInstance, error)
}

// SystemMedia 抽象系统媒体控制中心与硬件媒体键。
// 桌面端由 mygo.NowPlaying 实现；Android 端由 MediaSessionService 原生模块实现；
// iOS 端由 MPNowPlayingInfoCenter + MPRemoteCommandCenter 原生模块实现。
type SystemMedia interface {
	Update(title, artist, album string, artwork []byte, duration, position time.Duration, rate float64, playing bool)
	UpdatePlayback(playing bool, position time.Duration)
	Clear()
	OnCommand(fn func(cmd mygo.MediaCommand, pos time.Duration)) func()
}
