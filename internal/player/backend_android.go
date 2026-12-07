//go:build android

package player

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"mybilibili/internal/androidmedia"
	"mybilibili/internal/cache"
	"mybilibili/internal/dashhls"
)

// NewPlatformBackends 返回 Android 端基于 Media3 ExoPlayer + MediaSessionService 的音视频与媒体控制实现。
func NewPlatformBackends(hls *dashhls.Server, enableSystemMedia bool) (AudioBackend, VideoOpener, SystemMedia) {
	eng, err := androidmedia.NewAudioEngine()
	if err != nil {
		return &androidAudioBackend{hls: hls}, androidVideoOpener{}, &androidSystemMedia{}
	}
	return &androidAudioBackend{engine: eng, hls: hls},
		androidVideoOpener{},
		&androidSystemMedia{engine: eng, enabled: enableSystemMedia}
}

type androidAudioBackend struct {
	engine androidmedia.AudioEngine
	hls    *dashhls.Server
}

func (b *androidAudioBackend) OpenURL(ctx context.Context, client *http.Client, urls []string, refresh URLRefresher, diskCache *cache.Manager, cacheKey string) (AudioInstance, error) {
	if b.engine == nil {
		return nil, errors.New("android media engine unavailable")
	}
	if b.hls == nil {
		return nil, errors.New("local audio proxy unavailable")
	}
	rs, err := NewCachedRemoteReadSeeker(ctx, client, urls, refresh, diskCache, cacheKey)
	if err != nil {
		return nil, err
	}
	audioID, localURL, err := b.hls.RegisterAudio(rs, "audio/mp4")
	if err != nil {
		_ = rs.Close()
		return nil, err
	}
	if err := b.engine.OpenURL(localURL); err != nil {
		b.hls.RemoveAudio(audioID)
		return nil, err
	}
	inst := &androidAudioInstance{
		engine:  b.engine,
		hls:     b.hls,
		audioID: audioID,
	}
	inst.active.Store(true)
	return inst, nil
}

func (b *androidAudioBackend) OpenFile(f *os.File) (AudioInstance, error) {
	if b.engine == nil {
		_ = f.Close()
		return nil, errors.New("android media engine unavailable")
	}
	filePath := f.Name()
	if filePath != "" {
		_ = f.Close()
		fileURL := (&url.URL{Scheme: "file", Path: filePath}).String()
		if err := b.engine.OpenURL(fileURL); err != nil {
			return nil, err
		}
		inst := &androidAudioInstance{engine: b.engine}
		inst.active.Store(true)
		return inst, nil
	}
	if b.hls == nil {
		_ = f.Close()
		return nil, errors.New("local audio proxy unavailable")
	}
	audioID, localURL, err := b.hls.RegisterAudio(f, "audio/mp4")
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	if err := b.engine.OpenURL(localURL); err != nil {
		b.hls.RemoveAudio(audioID)
		return nil, err
	}
	inst := &androidAudioInstance{
		engine:  b.engine,
		hls:     b.hls,
		audioID: audioID,
	}
	inst.active.Store(true)
	return inst, nil
}

type androidAudioInstance struct {
	engine  androidmedia.AudioEngine
	hls     *dashhls.Server
	audioID string

	active      atomic.Bool
	desiredPlay atomic.Bool
	seenPlaying atomic.Bool

	mu        sync.Mutex
	endCloser io.Closer
}

func (a *androidAudioInstance) Play() {
	if !a.active.Load() {
		return
	}
	a.desiredPlay.Store(true)
	a.engine.Play()
}

func (a *androidAudioInstance) Pause() {
	if !a.active.Load() {
		return
	}
	a.desiredPlay.Store(false)
	a.seenPlaying.Store(true)
	a.engine.Pause()
}

func (a *androidAudioInstance) Stop() {
	if !a.active.Load() {
		return
	}
	a.desiredPlay.Store(false)
	a.engine.Stop()
}

func (a *androidAudioInstance) Close() {
	if !a.active.Swap(false) {
		return
	}
	a.mu.Lock()
	c := a.endCloser
	a.endCloser = nil
	a.mu.Unlock()
	if c != nil {
		_ = c.Close()
	}
	if a.hls != nil && a.audioID != "" {
		a.hls.RemoveAudio(a.audioID)
	}
}

func (a *androidAudioInstance) Playing() bool {
	if !a.active.Load() {
		return false
	}
	st := a.engine.State()
	if st.Playing {
		a.seenPlaying.Store(true)
		return true
	}
	if st.Ended || st.Error != "" {
		return false
	}
	// ExoPlayer 刚发起 prepare 时尚未进入 Playing，保留期望播放态避免界面按钮闪烁。
	if !a.seenPlaying.Load() && a.desiredPlay.Load() {
		return true
	}
	return false
}

func (a *androidAudioInstance) Position() time.Duration {
	if !a.active.Load() {
		return 0
	}
	return time.Duration(a.engine.State().PositionMs) * time.Millisecond
}

func (a *androidAudioInstance) Duration() time.Duration {
	if !a.active.Load() {
		return 0
	}
	return time.Duration(a.engine.State().DurationMs) * time.Millisecond
}

func (a *androidAudioInstance) Seek(d time.Duration) {
	if !a.active.Load() {
		return
	}
	a.engine.Seek(d)
}

func (a *androidAudioInstance) SetVolume(v float64) {
	if !a.active.Load() {
		return
	}
	a.engine.SetVolume(v)
}

func (a *androidAudioInstance) SetSpeed(s float64) {
	if !a.active.Load() {
		return
	}
	a.engine.SetSpeed(s)
}

func (a *androidAudioInstance) OnEnd(fn func()) func() {
	if !a.active.Load() || fn == nil {
		return func() {}
	}
	closer := a.engine.OnEnded(func() {
		if a.active.Load() {
			go fn()
		}
	})
	a.mu.Lock()
	if a.endCloser != nil {
		_ = a.endCloser.Close()
	}
	a.endCloser = closer
	a.mu.Unlock()
	return func() {
		a.mu.Lock()
		if a.endCloser == closer {
			a.endCloser = nil
		}
		a.mu.Unlock()
		if closer != nil {
			_ = closer.Close()
		}
	}
}

type androidVideoOpener struct{}

type androidVideoInstance struct {
	view androidmedia.VideoView
}

func (androidVideoOpener) OpenURL(rawURL string) (VideoInstance, error) {
	v, err := androidmedia.NewVideoView()
	if err != nil {
		return nil, err
	}
	if err := v.OpenURL(rawURL); err != nil {
		v.Close()
		return nil, err
	}
	return &androidVideoInstance{view: v}, nil
}

func (v *androidVideoInstance) Render() ui.Element {
	return ui.NativeView(v.view).Style(style.Width(style.Fill), style.Height(style.Fill))
}
func (v *androidVideoInstance) Play()                  { v.view.Play() }
func (v *androidVideoInstance) Pause()                 { v.view.Pause() }
func (v *androidVideoInstance) Close()                 { v.view.Close() }
func (v *androidVideoInstance) SetMuted(muted bool)    { v.view.SetMuted(muted) }
func (v *androidVideoInstance) SetVolume(vol float64)  { v.view.SetVolume(vol) }
func (v *androidVideoInstance) SetRate(rate float64)   { v.view.SetRate(rate) }
func (v *androidVideoInstance) Seek(dur time.Duration) { v.view.Seek(dur) }
func (v *androidVideoInstance) Err() error {
	if msg := v.view.State().Error; msg != "" {
		return fmt.Errorf("%s", msg)
	}
	return nil
}
func (v *androidVideoInstance) Ready() bool { return v.view.State().Ready }
func (v *androidVideoInstance) Position() time.Duration {
	return time.Duration(v.view.State().PositionMs) * time.Millisecond
}
func (v *androidVideoInstance) Duration() time.Duration {
	return time.Duration(v.view.State().DurationMs) * time.Millisecond
}
func (v *androidVideoInstance) Buffering() bool { return v.view.State().Buffering }
func (v *androidVideoInstance) Playing() bool   { return v.view.State().Playing }
func (v *androidVideoInstance) Ended() bool     { return v.view.State().Ended }

type androidSystemMedia struct {
	engine  androidmedia.AudioEngine
	enabled bool
}

func (m *androidSystemMedia) Update(title, artist, album string, artwork []byte, duration, position time.Duration, rate float64, playing bool) {
	if !m.enabled || m.engine == nil {
		return
	}
	m.engine.UpdateMetadata(title, artist, album, artwork, duration)
}

func (m *androidSystemMedia) UpdatePlayback(playing bool, position time.Duration) {
	// MediaSession 直接绑定 ExoPlayer 实时进度与播放状态，无需重复推送。
}

func (m *androidSystemMedia) Clear() {
	if !m.enabled || m.engine == nil {
		return
	}
	m.engine.ClearMetadata()
}

func (m *androidSystemMedia) OnCommand(fn func(cmd mygo.MediaCommand, pos time.Duration)) func() {
	if !m.enabled || m.engine == nil || fn == nil {
		return func() {}
	}
	closer := m.engine.OnCommand(func(cmd androidmedia.CommandType, pos time.Duration) {
		var mapped mygo.MediaCommand
		switch cmd {
		case androidmedia.CommandPlay:
			mapped = mygo.MediaPlay
		case androidmedia.CommandPause:
			mapped = mygo.MediaPause
		case androidmedia.CommandTogglePlayPause:
			if m.engine.State().Playing {
				mapped = mygo.MediaPause
			} else {
				mapped = mygo.MediaPlay
			}
		case androidmedia.CommandNext:
			mapped = mygo.MediaNext
		case androidmedia.CommandPrevious:
			mapped = mygo.MediaPrevious
		case androidmedia.CommandSeek:
			mapped = mygo.MediaSeek
		default:
			return
		}
		go fn(mapped, pos)
	})
	return func() {
		if closer != nil {
			_ = closer.Close()
		}
	}
}
