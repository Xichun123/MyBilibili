package player

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/native"
	"github.com/egoist/mygo/ui"

	"mybilibili/internal/cache"
	"mybilibili/internal/dashhls"
)

type iosMediaCommand int32

const (
	iosCmdPlay iosMediaCommand = iota
	iosCmdPause
	iosCmdTogglePlayPause
	iosCmdNext
	iosCmdPrevious
	iosCmdSeek
)

type iosPlaybackSnapshot struct {
	Playing    bool
	Buffering  bool
	Ended      bool
	PositionMs int64
	DurationMs int64
	Error      string
}

type iosVideoSnapshot struct {
	Ready      bool
	Playing    bool
	Buffering  bool
	Ended      bool
	PositionMs int64
	DurationMs int64
	Error      string
}

// iosAudioEngineClient 抽象 iOS 原生音频引擎能力，便于在非 iOS 宿主上用假实现跑全量单测，
// 同时让桌面端与 Android 构建完全不引入 internal/iosmedia。
type iosAudioEngineClient interface {
	OpenURL(url string) error
	Play()
	Pause()
	Stop()
	Seek(position time.Duration)
	SetVolume(volume float64)
	SetSpeed(speed float64)
	State() iosPlaybackSnapshot
	UpdateMetadata(title, artist, album string, artwork []byte, duration, position time.Duration, rate float64, playing bool)
	UpdatePlayback(playing bool, position time.Duration, rate float64)
	ClearMetadata()
	OnCommand(cb func(cmd iosMediaCommand, position time.Duration)) io.Closer
	OnEnded(cb func()) io.Closer
}

// iosVideoViewClient 抽象 iOS 原生 AVPlayerLayer 静音视频视图能力。
type iosVideoViewClient interface {
	native.View
	OpenURL(url string) error
	Play()
	Pause()
	Seek(position time.Duration)
	SetRate(rate float64)
	SetMuted(muted bool)
	SetVolume(volume float64)
	State() iosVideoSnapshot
	Close()
}

func newIOSBackends(
	eng iosAudioEngineClient,
	openVideo func() (iosVideoViewClient, error),
	hls *dashhls.Server,
	enableSystemMedia bool,
) (AudioBackend, VideoOpener, SystemMedia) {
	ab := &iosAudioBackend{
		engine: eng,
		hls:    hls,
	}
	vo := &iosVideoOpener{openView: openVideo}
	sm := &iosSystemMedia{
		engine:  eng,
		enabled: enableSystemMedia,
		rate:    1.0,
	}
	return ab, vo, sm
}

type iosAudioBackend struct {
	engine iosAudioEngineClient
	hls    *dashhls.Server

	mu          sync.Mutex
	activeToken uint64
	currentInst *iosAudioInstance
}

func (b *iosAudioBackend) openViaLocalHLS(rs io.ReadSeeker) (AudioInstance, error) {
	if b.engine == nil {
		if c, ok := rs.(io.Closer); ok {
			_ = c.Close()
		}
		return nil, errors.New("iOS media engine unavailable")
	}
	if b.hls == nil {
		if c, ok := rs.(io.Closer); ok {
			_ = c.Close()
		}
		return nil, errors.New("local audio proxy unavailable")
	}
	audioID, localURL, err := b.hls.RegisterAudioHLS(rs, "audio/mp4")
	if err != nil {
		if c, ok := rs.(io.Closer); ok {
			_ = c.Close()
		}
		return nil, err
	}

	b.mu.Lock()
	// 在替换全局 AVPlayer 的 currentItem 之前先采样旧实例的实时进度与播放态；
	// 仅在 engine.OpenURL 成功后才冻结旧实例，避免打开失败把旧实例永久锁死在 frozen 状态。
	prev := b.currentInst
	var (
		prevSnap  iosFrozenState
		hasPrevOK bool
	)
	if prev != nil {
		prevSnap, hasPrevOK = prev.captureLiveState()
	}
	if err := b.engine.OpenURL(localURL); err != nil {
		b.mu.Unlock()
		b.hls.RemoveAudio(audioID)
		return nil, err
	}
	if prev != nil && hasPrevOK {
		prev.applyFrozen(prevSnap)
	}
	b.activeToken++
	inst := &iosAudioInstance{
		backend: b,
		engine:  b.engine,
		hls:     b.hls,
		audioID: audioID,
		token:   b.activeToken,
	}
	inst.active.Store(true)
	b.currentInst = inst
	b.mu.Unlock()
	return inst, nil
}

func (b *iosAudioBackend) OpenURL(ctx context.Context, client *http.Client, urls []string, refresh URLRefresher, diskCache *cache.Manager, cacheKey string) (AudioInstance, error) {
	if b.engine == nil {
		return nil, errors.New("iOS media engine unavailable")
	}
	if b.hls == nil {
		return nil, errors.New("local audio proxy unavailable")
	}
	rs, err := NewCachedRemoteReadSeeker(ctx, client, urls, refresh, diskCache, cacheKey)
	if err != nil {
		return nil, err
	}
	return b.openViaLocalHLS(rs)
}

func (b *iosAudioBackend) OpenFile(f *os.File) (AudioInstance, error) {
	if f == nil {
		return nil, errors.New("iOS audio file is nil")
	}
	// iOS AVURLAsset 无法直接识别 .m4s 扩展名及单文件 fMP4 离线分片，
	// 通过本机回环虚拟 HLS（零重封装、不走外网）播放可完美支持离线播放与精确 Seek。
	return b.openViaLocalHLS(f)
}

type iosAudioInstance struct {
	backend *iosAudioBackend
	engine  iosAudioEngineClient
	hls     *dashhls.Server
	audioID string
	token   uint64

	active      atomic.Bool
	desiredPlay atomic.Bool
	seenPlaying atomic.Bool

	mu            sync.Mutex
	endCloser     io.Closer
	frozen        bool
	frozenPlaying bool
	frozenPos     time.Duration
	frozenDur     time.Duration
}

type iosFrozenState struct {
	playing bool
	pos     time.Duration
	dur     time.Duration
}

func (a *iosAudioInstance) captureLiveState() (iosFrozenState, bool) {
	if !a.active.Load() {
		return iosFrozenState{}, false
	}
	st := a.engine.State()
	playing := st.Playing
	if !playing && !st.Ended && st.Error == "" && !a.seenPlaying.Load() && a.desiredPlay.Load() {
		playing = true
	}
	return iosFrozenState{
		playing: playing,
		pos:     time.Duration(st.PositionMs) * time.Millisecond,
		dur:     time.Duration(st.DurationMs) * time.Millisecond,
	}, true
}

func (a *iosAudioInstance) applyFrozen(snap iosFrozenState) {
	a.mu.Lock()
	if !a.frozen {
		a.frozen = true
		a.frozenPlaying = snap.playing
		a.frozenPos = snap.pos
		a.frozenDur = snap.dur
	}
	a.mu.Unlock()
}

func (a *iosAudioInstance) isControlAllowed() bool {
	if !a.active.Load() {
		return false
	}
	a.mu.Lock()
	frozen := a.frozen
	a.mu.Unlock()
	return !frozen
}

func (a *iosAudioInstance) Play() {
	if !a.isControlAllowed() {
		return
	}
	a.desiredPlay.Store(true)
	a.engine.Play()
}

func (a *iosAudioInstance) Pause() {
	if !a.isControlAllowed() {
		return
	}
	a.desiredPlay.Store(false)
	a.seenPlaying.Store(true)
	a.engine.Pause()
}

func (a *iosAudioInstance) Stop() {
	if !a.isControlAllowed() {
		return
	}
	a.desiredPlay.Store(false)
	a.engine.Stop()
}

func (a *iosAudioInstance) Close() {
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

	shouldStopEngine := false
	if a.backend != nil {
		a.backend.mu.Lock()
		if a.backend.activeToken == a.token {
			shouldStopEngine = true
			if a.backend.currentInst == a {
				a.backend.currentInst = nil
			}
		}
		a.backend.mu.Unlock()
	}
	if shouldStopEngine && a.engine != nil {
		a.engine.Stop()
	}
	if a.hls != nil && a.audioID != "" {
		a.hls.RemoveAudio(a.audioID)
	}
}

func (a *iosAudioInstance) Playing() bool {
	if !a.active.Load() {
		return false
	}
	a.mu.Lock()
	if a.frozen {
		v := a.frozenPlaying
		a.mu.Unlock()
		return v
	}
	a.mu.Unlock()

	st := a.engine.State()
	if st.Playing {
		a.seenPlaying.Store(true)
		return true
	}
	if st.Ended || st.Error != "" {
		return false
	}
	// AVPlayer 初次加载、恢复起播或中途缓冲时保留期望播放态，避免播放键闪烁与锁屏状态回写旧值。
	if (st.Buffering || !a.seenPlaying.Load()) && a.desiredPlay.Load() {
		return true
	}
	return false
}

func (a *iosAudioInstance) Position() time.Duration {
	if !a.active.Load() {
		return 0
	}
	a.mu.Lock()
	if a.frozen {
		p := a.frozenPos
		a.mu.Unlock()
		return p
	}
	a.mu.Unlock()
	return time.Duration(a.engine.State().PositionMs) * time.Millisecond
}

func (a *iosAudioInstance) Duration() time.Duration {
	if !a.active.Load() {
		return 0
	}
	a.mu.Lock()
	if a.frozen {
		d := a.frozenDur
		a.mu.Unlock()
		return d
	}
	a.mu.Unlock()
	return time.Duration(a.engine.State().DurationMs) * time.Millisecond
}

func (a *iosAudioInstance) Seek(d time.Duration) {
	if !a.isControlAllowed() {
		return
	}
	a.engine.Seek(d)
}

func (a *iosAudioInstance) SetVolume(v float64) {
	if !a.isControlAllowed() {
		return
	}
	a.engine.SetVolume(v)
}

func (a *iosAudioInstance) SetSpeed(s float64) {
	if !a.isControlAllowed() {
		return
	}
	a.engine.SetSpeed(s)
}

func (a *iosAudioInstance) OnEnd(fn func()) func() {
	if !a.active.Load() || fn == nil {
		return func() {}
	}
	closer := a.engine.OnEnded(func() {
		if a.isControlAllowed() {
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

type iosVideoOpener struct {
	openView func() (iosVideoViewClient, error)
}

type iosVideoInstance struct {
	view iosVideoViewClient
}

func (o *iosVideoOpener) OpenURL(rawURL string) (VideoInstance, error) {
	if o == nil || o.openView == nil {
		return nil, errors.New("iOS video view unavailable")
	}
	v, err := o.openView()
	if err != nil {
		return nil, err
	}
	if err := v.OpenURL(rawURL); err != nil {
		v.Close()
		return nil, err
	}
	return &iosVideoInstance{view: v}, nil
}

func (v *iosVideoInstance) Render(c *ui.Context) ui.Element {
	return ui.NativeView(c, v.view).Fill()
}
func (v *iosVideoInstance) Play()                  { v.view.Play() }
func (v *iosVideoInstance) Pause()                 { v.view.Pause() }
func (v *iosVideoInstance) Close()                 { v.view.Close() }
func (v *iosVideoInstance) SetMuted(muted bool)    { v.view.SetMuted(muted) }
func (v *iosVideoInstance) SetVolume(vol float64)  { v.view.SetVolume(vol) }
func (v *iosVideoInstance) SetRate(rate float64)   { v.view.SetRate(rate) }
func (v *iosVideoInstance) Seek(dur time.Duration) { v.view.Seek(dur) }
func (v *iosVideoInstance) Err() error {
	if msg := v.view.State().Error; msg != "" {
		return fmt.Errorf("%s", msg)
	}
	return nil
}
func (v *iosVideoInstance) Ready() bool { return v.view.State().Ready }
func (v *iosVideoInstance) Position() time.Duration {
	return time.Duration(v.view.State().PositionMs) * time.Millisecond
}
func (v *iosVideoInstance) Duration() time.Duration {
	return time.Duration(v.view.State().DurationMs) * time.Millisecond
}
func (v *iosVideoInstance) Buffering() bool { return v.view.State().Buffering }
func (v *iosVideoInstance) Playing() bool   { return v.view.State().Playing }
func (v *iosVideoInstance) Ended() bool     { return v.view.State().Ended }

type iosSystemMedia struct {
	engine  iosAudioEngineClient
	enabled bool

	mu   sync.Mutex
	rate float64
}

func (m *iosSystemMedia) Update(title, artist, album string, artwork []byte, duration, position time.Duration, rate float64, playing bool) {
	if !m.enabled || m.engine == nil {
		return
	}
	if rate <= 0 {
		rate = 1.0
	}
	m.mu.Lock()
	m.rate = rate
	m.mu.Unlock()
	m.engine.UpdateMetadata(title, artist, album, artwork, duration, position, rate, playing)
}

func (m *iosSystemMedia) UpdatePlayback(playing bool, position time.Duration) {
	if !m.enabled || m.engine == nil {
		return
	}
	m.mu.Lock()
	rate := m.rate
	m.mu.Unlock()
	if rate <= 0 {
		rate = 1.0
	}
	m.engine.UpdatePlayback(playing, position, rate)
}

func (m *iosSystemMedia) Clear() {
	if !m.enabled || m.engine == nil {
		return
	}
	m.engine.ClearMetadata()
}

func (m *iosSystemMedia) OnCommand(fn func(cmd mygo.MediaCommand, pos time.Duration)) func() {
	if !m.enabled || m.engine == nil || fn == nil {
		return func() {}
	}
	closer := m.engine.OnCommand(func(cmd iosMediaCommand, pos time.Duration) {
		var mapped mygo.MediaCommand
		switch cmd {
		case iosCmdPlay:
			mapped = mygo.MediaPlay
		case iosCmdPause:
			mapped = mygo.MediaPause
		case iosCmdTogglePlayPause:
			if m.engine.State().Playing {
				mapped = mygo.MediaPause
			} else {
				mapped = mygo.MediaPlay
			}
		case iosCmdNext:
			mapped = mygo.MediaNext
		case iosCmdPrevious:
			mapped = mygo.MediaPrevious
		case iosCmdSeek:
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
