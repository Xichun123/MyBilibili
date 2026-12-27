//go:build !android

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
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/video"

	"mybilibili/internal/cache"
	"mybilibili/internal/dashhls"
	"mybilibili/internal/diag"
)

// NewPlatformBackends 返回桌面端默认音视频解码器与系统媒体控制实现。
func NewPlatformBackends(_ *dashhls.Server, enableSystemMedia bool) (AudioBackend, VideoOpener, SystemMedia) {
	return NewDesktopAudioBackend(), DesktopVideoOpener{}, NewDesktopSystemMedia(enableSystemMedia)
}

// DesktopAudioBackend 使用 mygo/audio 原生解码器（支持 MP4/fMP4、AAC-LC 与 Hi-Res FLAC）。
type DesktopAudioBackend struct{}

func NewDesktopAudioBackend() *DesktopAudioBackend {
	audio.SetLatency(audio.LatencyPlayback)
	return &DesktopAudioBackend{}
}

type mygoAudioInstance struct {
	player *audio.Player
	// cancelStream 仅用于远程分段流（RemoteReadSeeker）：Close 时先通过 player.Close 停止解码，
	// 再主动取消在途 HTTP Range 拉流，避免慢 CDN 请求阻塞解码线程退出；
	// 本地 *os.File 由 audio.OpenStream 独占接管并在解码退出后单次关闭，避免并发读/双关 FD 风险。
	cancelStream io.Closer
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
			diag.Logger("player").Warn("audio_open_failed_invalidating_cache", "cache_key", cacheKey, "err", err)
			diskCache.InvalidateTrack(cacheKey)
			rs2, err2 := NewCachedRemoteReadSeeker(ctx, client, urls, refresh, diskCache, cacheKey)
			if err2 == nil {
				if p2, err3 := audio.OpenStream(rs2); err3 == nil {
					p2.SetPrimary(true).SetPreservesPitch(true)
					return &mygoAudioInstance{player: p2, cancelStream: rs2}, nil
				}
				_ = rs2.Close()
			}
		}
		return nil, err
	}
	p.SetPrimary(true).SetPreservesPitch(true)
	return &mygoAudioInstance{player: p, cancelStream: rs}, nil
}

func (b *DesktopAudioBackend) OpenFile(f *os.File) (AudioInstance, error) {
	p, err := audio.OpenStream(f)
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	p.SetPrimary(true).SetPreservesPitch(true)
	// audio.OpenStream 成功后即接管 f 并在解码线程结束时单次关闭，无需再外部手动 f.Close()。
	return &mygoAudioInstance{player: p}, nil
}

func (a *mygoAudioInstance) Play()                   { a.player.Play() }
func (a *mygoAudioInstance) Pause()                  { a.player.Pause() }
func (a *mygoAudioInstance) Stop()                   { a.player.Stop() }
func (a *mygoAudioInstance) Playing() bool           { return a.player.Playing() }
func (a *mygoAudioInstance) Position() time.Duration { return a.player.Position() }
func (a *mygoAudioInstance) Duration() time.Duration { return a.player.Duration() }
func (a *mygoAudioInstance) Seek(d time.Duration)    { a.player.Seek(d) }
func (a *mygoAudioInstance) SetVolume(v float64)     { a.player.SetVolume(v) }
func (a *mygoAudioInstance) SetSpeed(s float64)      { a.player.SetSpeed(s) }
func (a *mygoAudioInstance) OnEnd(fn func()) (off func()) {
	if fn == nil {
		return func() {}
	}
	return a.player.OnEnd(func() {
		if err := a.player.Err(); err != nil {
			diag.Logger("player").Warn("desktop_audio_stream_ended_with_error", "err", err)
		}
		fn()
	})
}
func (a *mygoAudioInstance) Close() {
	a.player.Close()
	if a.cancelStream != nil {
		_ = a.cancelStream.Close()
	}
}

// DesktopVideoOpener 使用 mygo/ui/video 系统原生硬件解码器。
type DesktopVideoOpener struct{}

type desktopVideoInstance struct {
	vp *ui.VideoPlayer
}

func (DesktopVideoOpener) OpenURL(url string) (VideoInstance, error) {
	vp, err := video.OpenURL(url)
	if err != nil {
		return nil, err
	}
	return &desktopVideoInstance{vp: vp}, nil
}

func (d *desktopVideoInstance) Render() ui.Element {
	return ui.Video(d.vp).Fit(ui.Contain).Style(style.Width(style.Fill), style.Height(style.Fill))
}
func (d *desktopVideoInstance) Play()                  { d.vp.Play() }
func (d *desktopVideoInstance) Pause()                 { d.vp.Pause() }
func (d *desktopVideoInstance) Close()                 { d.vp.Close() }
func (d *desktopVideoInstance) SetMuted(muted bool)    { d.vp.SetMuted(muted) }
func (d *desktopVideoInstance) SetVolume(v float64)    { d.vp.SetVolume(v) }
func (d *desktopVideoInstance) SetRate(rate float64)   { d.vp.SetRate(rate) }
func (d *desktopVideoInstance) Seek(dur time.Duration) { d.vp.Seek(dur) }
func (d *desktopVideoInstance) Err() error             { return d.vp.Err() }
func (d *desktopVideoInstance) Ready() bool            { return d.vp.Ready() }
func (d *desktopVideoInstance) Position() time.Duration {
	return d.vp.Position()
}
func (d *desktopVideoInstance) Duration() time.Duration {
	return d.vp.Duration()
}
func (d *desktopVideoInstance) Buffering() bool { return d.vp.Buffering() }
func (d *desktopVideoInstance) Playing() bool   { return d.vp.Playing() }
func (d *desktopVideoInstance) Ended() bool     { return d.vp.Ended() }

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
