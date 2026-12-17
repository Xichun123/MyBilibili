// Package androidmedia 是 MyBilibili 的 Android 原生媒体模块，通过 AndroidX Media3
// 提供后台媒体播放服务（MediaSessionService）、系统锁屏与蓝牙播控、音频焦点避让以及
// 基于 TextureView 的硬件解码原视频画轨视图。
package androidmedia

import (
	"io"
	"time"

	"github.com/egoist/mygo/native"
)

// CommandType 表示来自 Android 锁屏、通知栏或蓝牙耳机的媒体控制指令。
type CommandType int32

const (
	CommandPlay CommandType = iota
	CommandPause
	CommandTogglePlayPause
	CommandNext
	CommandPrevious
	CommandSeek
)

// PlaybackState 是 Media3 音频播放器的实时只读状态快照。
type PlaybackState struct {
	Playing    bool
	Buffering  bool
	Ended      bool
	PositionMs int64
	DurationMs int64
	Error      string
}

// VideoState 是 Media3 静音视频画轨的实时只读状态快照。
type VideoState struct {
	Ready      bool
	Playing    bool
	Buffering  bool
	Ended      bool
	PositionMs int64
	DurationMs int64
	Error      string
}

// AudioEngine 封装 AndroidX Media3 MediaSessionService + ExoPlayer 后台音频播放引擎。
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
	UpdateMetadata(title, artist, album string, artwork []byte, duration time.Duration)
	ClearMetadata()
	OnCommand(cb func(cmd CommandType, position time.Duration)) io.Closer
	OnEnded(cb func()) io.Closer
	OnStateChanged(cb func(playing bool)) io.Closer
}

// VideoView 封装基于 Android TextureView + 静音 ExoPlayer 的硬件解码视频视图，
// 可通过 ui.NativeView 嵌入 MyGo 界面底层，由 Go 侧叠加播控与歌词层。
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

// InstallEvent 描述 Android 原生应用安装器回传的异步状态。
type InstallEvent struct {
	Status  string
	Message string
}

// AppUpdater 封装 Android 本机 APK 路径读取、未知来源安装权限检查与 PackageInstaller 应用内安装。
//
//mygo:native
type AppUpdater interface {
	SourceAPKPath() string
	CanRequestPackageInstalls() bool
	OpenInstallPermissionSettings() error
	InstallAPK(apkPath string) error
	OnInstallEvent(cb func(event InstallEvent)) io.Closer
}
