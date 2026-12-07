// Package iosmedia 是 MyBilibili 的 iOS 原生媒体模块，通过 AVFoundation 与 MediaPlayer
// 提供后台音频会话（AVAudioSession）、锁屏/控制中心/耳机播控（MPNowPlayingInfoCenter &
// MPRemoteCommandCenter）以及基于 AVPlayerLayer 的硬件解码原视频画轨视图。
package iosmedia

import (
	"io"
	"time"

	"github.com/egoist/mygo/native"
)

// CommandType 表示来自 iOS 锁屏、控制中心、AirPods/蓝牙耳机或音频中断的媒体控制指令。
type CommandType int32

const (
	CommandPlay CommandType = iota
	CommandPause
	CommandTogglePlayPause
	CommandNext
	CommandPrevious
	CommandSeek
)

// PlaybackState 是 AVPlayer 音频播放器的实时只读状态快照。
type PlaybackState struct {
	Playing    bool
	Buffering  bool
	Ended      bool
	PositionMs int64
	DurationMs int64
	Error      string
}

// VideoState 是 AVPlayer 静音视频画轨的实时只读状态快照。
type VideoState struct {
	Ready      bool
	Playing    bool
	Buffering  bool
	Ended      bool
	PositionMs int64
	DurationMs int64
	Error      string
}

// AudioEngine 封装 iOS AVAudioSession + AVPlayer + MPNowPlayingInfoCenter 后台音频播放引擎。
//
//mygo:native
type AudioEngine interface {
	OpenURL(url string) error
	Play()
	Pause()
	Stop()
	Seek(position time.Duration)
	SetVolume(volume float64)
	SetSpeed(speed float64)
	State() PlaybackState
	UpdateMetadata(title, artist, album string, artwork []byte, duration time.Duration, position time.Duration, rate float64, playing bool)
	UpdatePlayback(playing bool, position time.Duration, rate float64)
	ClearMetadata()
	OnCommand(cb func(cmd CommandType, position time.Duration)) io.Closer
	OnEnded(cb func()) io.Closer
	OnStateChanged(cb func(playing bool)) io.Closer
}

// VideoView 封装基于 iOS UIView + AVPlayerLayer + 静音 AVPlayer 的硬件解码视频视图，
// 可通过 ui.NativeView 嵌入 MyGo Metal 界面底层，由 Go 侧叠加播控与歌词层。
//
//mygo:native
type VideoView interface {
	native.View
	OpenURL(url string) error
	Play()
	Pause()
	Seek(position time.Duration)
	SetRate(rate float64)
	SetMuted(muted bool)
	SetVolume(volume float64)
	State() VideoState
	Close()
}
