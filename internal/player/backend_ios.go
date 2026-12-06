//go:build ios

package player

import (
	"io"
	"time"

	"mybilibili/internal/dashhls"
	"mybilibili/internal/iosmedia"
)

// NewPlatformBackends 返回 iOS 端基于 AVFoundation + MediaPlayer 原生模块的音视频与系统播控实现。
func NewPlatformBackends(hls *dashhls.Server, enableSystemMedia bool) (AudioBackend, VideoOpener, SystemMedia) {
	eng, err := iosmedia.NewAudioEngine()
	if err != nil {
		return newIOSBackends(nil, openIOSVideoView, hls, false)
	}
	return newIOSBackends(&iosNativeAudioAdapter{eng: eng}, openIOSVideoView, hls, enableSystemMedia)
}

func openIOSVideoView() (iosVideoViewClient, error) {
	v, err := iosmedia.NewVideoView()
	if err != nil {
		return nil, err
	}
	return &iosNativeVideoAdapter{view: v}, nil
}

type iosNativeAudioAdapter struct {
	eng iosmedia.AudioEngine
}

func (a *iosNativeAudioAdapter) OpenURL(url string) error     { return a.eng.OpenURL(url) }
func (a *iosNativeAudioAdapter) Play()                        { a.eng.Play() }
func (a *iosNativeAudioAdapter) Pause()                       { a.eng.Pause() }
func (a *iosNativeAudioAdapter) Stop()                        { a.eng.Stop() }
func (a *iosNativeAudioAdapter) Seek(position time.Duration)  { a.eng.Seek(position) }
func (a *iosNativeAudioAdapter) SetVolume(volume float64)     { a.eng.SetVolume(volume) }
func (a *iosNativeAudioAdapter) SetSpeed(speed float64)       { a.eng.SetSpeed(speed) }
func (a *iosNativeAudioAdapter) ClearMetadata()               { a.eng.ClearMetadata() }
func (a *iosNativeAudioAdapter) OnEnded(cb func()) io.Closer  { return a.eng.OnEnded(cb) }
func (a *iosNativeAudioAdapter) State() iosPlaybackSnapshot {
	st := a.eng.State()
	return iosPlaybackSnapshot{
		Playing:    st.Playing,
		Buffering:  st.Buffering,
		Ended:      st.Ended,
		PositionMs: st.PositionMs,
		DurationMs: st.DurationMs,
		Error:      st.Error,
	}
}
func (a *iosNativeAudioAdapter) UpdateMetadata(title, artist, album string, artwork []byte, duration, position time.Duration, rate float64, playing bool) {
	a.eng.UpdateMetadata(title, artist, album, artwork, duration, position, rate, playing)
}
func (a *iosNativeAudioAdapter) UpdatePlayback(playing bool, position time.Duration, rate float64) {
	a.eng.UpdatePlayback(playing, position, rate)
}
func (a *iosNativeAudioAdapter) OnCommand(cb func(cmd iosMediaCommand, position time.Duration)) io.Closer {
	return a.eng.OnCommand(func(cmd iosmedia.CommandType, pos time.Duration) {
		cb(iosMediaCommand(cmd), pos)
	})
}

type iosNativeVideoAdapter struct {
	view iosmedia.VideoView
}

func (v *iosNativeVideoAdapter) NativeView() uintptr         { return v.view.NativeView() }
func (v *iosNativeVideoAdapter) OpenURL(url string) error    { return v.view.OpenURL(url) }
func (v *iosNativeVideoAdapter) Play()                       { v.view.Play() }
func (v *iosNativeVideoAdapter) Pause()                      { v.view.Pause() }
func (v *iosNativeVideoAdapter) Seek(position time.Duration) { v.view.Seek(position) }
func (v *iosNativeVideoAdapter) SetRate(rate float64)        { v.view.SetRate(rate) }
func (v *iosNativeVideoAdapter) SetMuted(muted bool)         { v.view.SetMuted(muted) }
func (v *iosNativeVideoAdapter) SetVolume(volume float64)    { v.view.SetVolume(volume) }
func (v *iosNativeVideoAdapter) Close()                      { v.view.Close() }
func (v *iosNativeVideoAdapter) State() iosVideoSnapshot {
	st := v.view.State()
	return iosVideoSnapshot{
		Ready:      st.Ready,
		Playing:    st.Playing,
		Buffering:  st.Buffering,
		Ended:      st.Ended,
		PositionMs: st.PositionMs,
		DurationMs: st.DurationMs,
		Error:      st.Error,
	}
}
