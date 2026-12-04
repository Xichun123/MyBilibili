package player

import (
	"context"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/audio"
	_ "github.com/egoist/mygo/audio/aac"
	_ "github.com/egoist/mygo/audio/flac"
	_ "github.com/egoist/mygo/audio/mp4"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/video"

	"mybilibili/internal/cache"
)

// AudioInstance 是底层纯音频播放器实例抽象。
// 桌面端由 mygo/audio 实现；未来扩展 Android 时可无侵入替换为 AndroidX Media3/ExoPlayer 实现。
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

// VideoOpener 抽象原生视频打开能力（主线程或视图安全）。
type VideoOpener interface {
	OpenURL(url string) (*ui.VideoPlayer, error)
}

// SystemMedia 抽象系统媒体控制中心与硬件媒体键。
// 桌面端由 mygo.NowPlaying 实现；未来扩展 Android 时可替换为 MediaSessionService 原生插件。
type SystemMedia interface {
	Update(title, artist, album string, artwork []byte, duration, position time.Duration, rate float64, playing bool)
	UpdatePlayback(playing bool, position time.Duration)
	Clear()
	OnCommand(fn func(cmd mygo.MediaCommand, pos time.Duration)) func()
}

// DesktopAudioBackend 使用 mygo/audio 原生解码器（支持 MP4/fMP4、AAC-LC 与 Hi-Res FLAC）。
type DesktopAudioBackend struct{}

func NewDesktopAudioBackend() *DesktopAudioBackend {
	audio.SetLatency(audio.LatencyPlayback)
	return &DesktopAudioBackend{}
}

type mygoAudioInstance struct {
	player *audio.Player
	stream io.Closer
}

func (b *DesktopAudioBackend) OpenURL(ctx context.Context, client *http.Client, urls []string, refresh URLRefresher, diskCache *cache.Manager, cacheKey string) (AudioInstance, error) {
	rs, err := NewCachedRemoteReadSeeker(ctx, client, urls, refresh, diskCache, cacheKey)
	if err != nil {
		return nil, err
	}
	p, err := audio.OpenStream(rs)
	if err != nil {
		_ = rs.Close()
		// 坏缓存自愈：若因磁盘缓存分片异常导致解封装失败，清除该曲目临时缓存并回源重试一次。
		if diskCache != nil && cacheKey != "" {
			diskCache.InvalidateTrack(cacheKey)
			rs2, err2 := NewCachedRemoteReadSeeker(ctx, client, urls, refresh, diskCache, cacheKey)
			if err2 == nil {
				if p2, err3 := audio.OpenStream(rs2); err3 == nil {
					p2.SetPreservesPitch(true)
					return &mygoAudioInstance{player: p2, stream: rs2}, nil
				}
				_ = rs2.Close()
			}
		}
		return nil, err
	}
	p.SetPreservesPitch(true)
	return &mygoAudioInstance{player: p, stream: rs}, nil
}

func (b *DesktopAudioBackend) OpenFile(f *os.File) (AudioInstance, error) {
	p, err := audio.OpenStream(f)
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	p.SetPreservesPitch(true)
	return &mygoAudioInstance{player: p, stream: f}, nil
}

func (a *mygoAudioInstance) Play()                           { a.player.Play() }
func (a *mygoAudioInstance) Pause()                          { a.player.Pause() }
func (a *mygoAudioInstance) Stop()                           { a.player.Stop() }
func (a *mygoAudioInstance) Playing() bool                   { return a.player.Playing() }
func (a *mygoAudioInstance) Position() time.Duration         { return a.player.Position() }
func (a *mygoAudioInstance) Duration() time.Duration         { return a.player.Duration() }
func (a *mygoAudioInstance) Seek(d time.Duration)            { a.player.Seek(d) }
func (a *mygoAudioInstance) SetVolume(v float64)             { a.player.SetVolume(v) }
func (a *mygoAudioInstance) SetSpeed(s float64)              { a.player.SetSpeed(s) }
func (a *mygoAudioInstance) OnEnd(fn func()) (off func())    { return a.player.OnEnd(fn) }
func (a *mygoAudioInstance) Close() {
	a.player.Close()
	if a.stream != nil {
		_ = a.stream.Close()
	}
}

// DesktopVideoOpener 使用 mygo/ui/video 系统原生硬件解码器。
type DesktopVideoOpener struct{}

func (DesktopVideoOpener) OpenURL(url string) (*ui.VideoPlayer, error) {
	return video.OpenURL(url)
}

// DesktopSystemMedia 封装 mygo.NowPlaying，用于桌面系统媒体控制中心与硬件媒体键。
type DesktopSystemMedia struct {
	enabled bool
}

func NewDesktopSystemMedia(enabled bool) *DesktopSystemMedia {
	return &DesktopSystemMedia{enabled: enabled}
}

func (m *DesktopSystemMedia) Update(title, artist, album string, artwork []byte, duration, position time.Duration, rate float64, playing bool) {
	if !m.enabled {
		return
	}
	state := mygo.PlaybackPaused
	if playing {
		state = mygo.PlaybackPlaying
	}
	mygo.NowPlaying.Set(mygo.NowPlayingInfo{
		Title:    title,
		Artist:   artist,
		Album:    album,
		Artwork:  artwork,
		Duration: duration,
		Position: position,
		Rate:     rate,
		State:    state,
		Commands: mygo.MediaPlay | mygo.MediaPause | mygo.MediaNext | mygo.MediaPrevious | mygo.MediaSeek,
	})
}

func (m *DesktopSystemMedia) UpdatePlayback(playing bool, position time.Duration) {
	if !m.enabled {
		return
	}
	state := mygo.PlaybackPaused
	if playing {
		state = mygo.PlaybackPlaying
	}
	mygo.NowPlaying.SetPlayback(state, position)
}

func (m *DesktopSystemMedia) Clear() {
	if !m.enabled {
		return
	}
	mygo.NowPlaying.Clear()
}

func (m *DesktopSystemMedia) OnCommand(fn func(cmd mygo.MediaCommand, pos time.Duration)) func() {
	if !m.enabled {
		return func() {}
	}
	return mygo.NowPlaying.OnCommand(fn)
}
