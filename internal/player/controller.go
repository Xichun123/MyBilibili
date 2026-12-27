package player

import (
	"context"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"

	"mybilibili/internal/bilibili"
	"mybilibili/internal/cache"
	"mybilibili/internal/dashhls"
)

// LoopMode 表示播放循环模式。
type LoopMode int

const (
	LoopList LoopMode = iota
	LoopOne
	LoopShuffle
)

func (m LoopMode) Label() string {
	switch m {
	case LoopOne:
		return "单曲循环"
	case LoopShuffle:
		return "随机播放"
	default:
		return "列表循环"
	}
}

// VideoMode 表示窗口内原视频/MV 的展示形态（参考 MySpotify 三态）。
type VideoMode int

const (
	VideoOff VideoMode = iota
	VideoCover
	VideoTheater
	VideoFullScreen
)

// AudioQualityOption 描述当前曲目可供切换的一档在线音质。
type AudioQualityOption struct {
	ID        int
	Label     string
	Bandwidth int
	IsFLAC    bool
}

// Snapshot 是供 UI 安全读取的播放器只读快照。
type Snapshot struct {
	Track              *bilibili.Track
	Queue              []bilibili.Track
	QueueIndex         int
	Playing            bool
	Loading            bool
	Buffering          bool
	Position           time.Duration
	Duration           time.Duration
	Volume             float64
	Muted              bool
	Speed              float64
	LoopMode           LoopMode
	VideoMode          VideoMode
	VideoReady         bool
	HasVideo           bool
	AudioQuality       string
	AudioQualityID     int
	PreferredAudioID   int
	OfflinePlaying     bool
	AvailableQualities []AudioQualityOption
	VideoQuality       string
	StatusText         string
	LastError          string
}

// Equal 比较两份播放器快照的所有展示与状态字段，供 MyGo 响应式 Store / 列表判等使用。
func (s Snapshot) Equal(o Snapshot) bool {
	if s.QueueIndex != o.QueueIndex ||
		s.Playing != o.Playing ||
		s.Loading != o.Loading ||
		s.Buffering != o.Buffering ||
		s.Position != o.Position ||
		s.Duration != o.Duration ||
		s.Volume != o.Volume ||
		s.Muted != o.Muted ||
		s.Speed != o.Speed ||
		s.LoopMode != o.LoopMode ||
		s.VideoMode != o.VideoMode ||
		s.VideoReady != o.VideoReady ||
		s.HasVideo != o.HasVideo ||
		s.AudioQuality != o.AudioQuality ||
		s.AudioQualityID != o.AudioQualityID ||
		s.PreferredAudioID != o.PreferredAudioID ||
		s.OfflinePlaying != o.OfflinePlaying ||
		s.VideoQuality != o.VideoQuality ||
		s.StatusText != o.StatusText ||
		s.LastError != o.LastError {
		return false
	}
	if (s.Track == nil) != (o.Track == nil) || (s.Track != nil && *s.Track != *o.Track) {
		return false
	}
	return slices.Equal(s.Queue, o.Queue) &&
		slices.Equal(s.AvailableQualities, o.AvailableQualities)
}

// RoomInterceptor 在加入「一起听」房间时拦截本地播控操作并交由房间同步引擎处理。
// 返回 true 表示房间已接管（不再执行本地直接变更）；返回 false 表示回退本地单人执行。
type RoomInterceptor interface {
	HandlePlayQueue(tracks []bilibili.Track, startIndex int) bool
	HandlePlaySingle(track bilibili.Track) bool
	HandleEnqueueNext(track bilibili.Track) bool
	HandlePlayAt(index int) bool
	HandleRemoveFromQueue(index int) bool
	HandleSetPlaying(playing bool, pos time.Duration) bool
	HandleSeek(pos time.Duration) bool
	HandleNext(autoEnded bool) bool
	HandlePrevious(pos time.Duration) bool
	HandleSetSpeed(speed float64) bool
	HandleSetLoopMode(mode LoopMode) bool
}

// RemotePlaybackTarget 描述房间同步引擎下发给本地播放器的目标播放状态。
type RemotePlaybackTarget struct {
	Queue      []bilibili.Track
	Index      int
	Playing    bool
	Position   time.Duration
	Speed      float64
	LoopMode   LoopMode
	ForceSeek  bool
	DriftLimit time.Duration
}

// Equal 比较两份远端同步目标状态的全部字段。
func (t RemotePlaybackTarget) Equal(o RemotePlaybackTarget) bool {
	return t.Index == o.Index &&
		t.Playing == o.Playing &&
		t.Position == o.Position &&
		t.Speed == o.Speed &&
		t.LoopMode == o.LoopMode &&
		t.ForceSeek == o.ForceSeek &&
		t.DriftLimit == o.DriftLimit &&
		slices.Equal(t.Queue, o.Queue)
}

// TrackDisplayFunc 将 B 站原始曲目解析为面向系统媒体控制（锁屏 / 通知栏 / 蓝牙车机）的展示标题、歌手与专辑信息。
type TrackDisplayFunc func(track bilibili.Track) (title, artist, album string)

// Controller 统筹曲目加载、队列切换、纯音频播放、原视频无缝接力与系统媒体键。
type Controller struct {
	client      *bilibili.Client
	hlsServer   *dashhls.Server
	cacheMgr    *cache.Manager
	audioEngine AudioBackend
	videoOpener VideoOpener
	sysMedia    SystemMedia
	onChange    func()
	onTrackLoad func(track bilibili.Track)

	mu                   sync.Mutex
	trackDisplayResolver TrackDisplayFunc
	roomInterceptor      RoomInterceptor
	remoteTrackStartedAt time.Time
	gen              uint64
	loadCancel       context.CancelFunc
	videoGen         uint64
	videoCancel      context.CancelFunc
	queue            []bilibili.Track
	index            int
	current          *bilibili.Track
	streams          *bilibili.StreamSet
	preferredAudioID int
	overrideAudioID  int
	activeAudioID    int
	activeAudioLabel string
	offlineQuality   string
	audioInst        AudioInstance
	audioOffEnd      func()
	hlsSessionID     string
	volume           float64
	muted            bool
	speed            float64
	loopMode         LoopMode
	videoMode        VideoMode
	loading          bool
	videoLoading     bool
	videoReady       bool
	videoSynced      bool
	videoBuffering   bool
	videoDuration    time.Duration
	desiredPlay      bool
	lastPos          time.Duration
	statusText       string
	lastError        string
	artworkBytes     []byte

	// 以下字段由主线程 SyncVideoOnMainThread 独占操作 VideoInstance，满足 UI 线程约束。
	// 视频层全程静音，仅作为画面层跟随音频主时钟实时对齐。
	videoPlayer         VideoInstance
	videoActiveGen      uint64
	pendingVideoURL     string
	pendingVideoGen     uint64
	videoSeekApplied    bool
	videoSeekStartedAt  time.Time
	wantCloseVideo      bool
	pendingVideoActions []func(VideoInstance)
	videoLastSeekAt     time.Time
	videoLastRateAt     time.Time
	videoAppliedRate    float64
}

// NewController 创建播放器控制器。
func NewController(client *bilibili.Client, hls *dashhls.Server, audioEng AudioBackend, videoOp VideoOpener, sysMedia SystemMedia) *Controller {
	if audioEng == nil || videoOp == nil || sysMedia == nil {
		defAudio, defVideo, defMedia := NewPlatformBackends(hls, false)
		if audioEng == nil {
			audioEng = defAudio
		}
		if videoOp == nil {
			videoOp = defVideo
		}
		if sysMedia == nil {
			sysMedia = defMedia
		}
	}
	c := &Controller{
		client:      client,
		hlsServer:   hls,
		audioEngine: audioEng,
		videoOpener: videoOp,
		sysMedia:    sysMedia,
		index:       -1,
		volume:      0.85,
		speed:       1.0,
		loopMode:    LoopList,
		videoMode:   VideoOff,
	}
	return c
}

// SetCacheManager 注入磁盘缓存与离线下载管理器。
func (c *Controller) SetCacheManager(m *cache.Manager) {
	c.mu.Lock()
	c.cacheMgr = m
	c.mu.Unlock()
}

// SetPreferredAudioQuality 设置默认偏好音质；若当前正播在线曲目且档位发生变化则无缝切流。
func (c *Controller) SetPreferredAudioQuality(id int) {
	c.mu.Lock()
	c.preferredAudioID = id
	c.overrideAudioID = 0
	cur := c.current
	streams := c.streams
	activeID := c.activeAudioID
	offline := c.offlineQuality != ""
	c.mu.Unlock()

	if cur != nil && !offline && streams != nil {
		if sel := streams.SelectAudio(id); sel != nil && sel.ID != activeID {
			c.switchCurrentAudioQuality(sel.ID)
			return
		}
	}
	c.notify()
}

// SelectAudioQuality 为当前曲目实时切换指定音质档位，保留当前进度与播放态。
func (c *Controller) SelectAudioQuality(id int) {
	c.mu.Lock()
	cur := c.current
	if cur == nil {
		c.mu.Unlock()
		return
	}
	if c.offlineQuality == "" && c.activeAudioID == id && !c.loading {
		c.mu.Unlock()
		return
	}
	c.overrideAudioID = id
	c.mu.Unlock()

	c.switchCurrentAudioQuality(id)
}

// EnsureStreamOptions 在当前播放本地离线文件且尚未拉取在线音轨列表时，静默获取可选在线音质列表。
func (c *Controller) EnsureStreamOptions() {
	c.mu.Lock()
	if c.current == nil || c.streams != nil {
		c.mu.Unlock()
		return
	}
	track := *c.current
	gen := c.gen
	c.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		if track.CID <= 0 {
			detail, err := c.client.VideoDetail(ctx, track.BVID)
			if err != nil {
				return
			}
			track.CID = detail.CID
		}
		streams, err := c.client.PlayURL(ctx, track.BVID, track.CID)
		if err != nil {
			return
		}
		c.mu.Lock()
		if c.gen == gen && c.streams == nil {
			c.streams = streams
		}
		c.mu.Unlock()
		c.notify()
	}()
}

func (c *Controller) targetAudioIDLocked() int {
	if c.overrideAudioID > 0 {
		return c.overrideAudioID
	}
	return c.preferredAudioID
}

func (c *Controller) switchCurrentAudioQuality(targetID int) {
	c.mu.Lock()
	if c.current == nil {
		c.mu.Unlock()
		return
	}
	track := *c.current
	streams := c.streams
	pos := c.currentPositionLocked()
	playing := c.isPlayingLocked()
	c.gen++
	gen := c.gen
	if c.loadCancel != nil {
		c.loadCancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	c.loadCancel = cancel
	c.loading = true
	c.desiredPlay = playing
	c.lastPos = pos
	c.offlineQuality = ""
	c.statusText = "正在切换音质…"
	c.lastError = ""
	c.mu.Unlock()
	c.notify()

	go func() {
		defer cancel()
		if track.CID <= 0 {
			detail, err := c.client.VideoDetail(ctx, track.BVID)
			if err != nil {
				c.failLoad(gen, fmt.Sprintf("获取视频信息失败：%v", err))
				return
			}
			track.CID = detail.CID
		}
		activeStreams := streams
		if activeStreams == nil || activeStreams.IsExpiringSoon(5*time.Minute) {
			fresh, err := c.client.PlayURL(ctx, track.BVID, track.CID)
			if err != nil {
				c.failLoad(gen, fmt.Sprintf("获取音频流失败：%v", err))
				return
			}
			activeStreams = fresh
			c.mu.Lock()
			if c.gen == gen {
				c.streams = fresh
			}
			c.mu.Unlock()
		}
		// 音画分离架构下，切音质只替换音频主实例（切流瞬间读取实时进度），视频画面层无需重启。
		c.openAudioStream(ctx, gen, track, activeStreams, targetID, pos, playing, true)
	}()
}

// SetCallbacks 注册 UI 刷新通知与切歌通知（例如触发歌词加载与封面下载）。
func (c *Controller) SetCallbacks(onChange func(), onTrackLoad func(bilibili.Track)) {
	c.mu.Lock()
	c.onChange = onChange
	c.onTrackLoad = onTrackLoad
	c.mu.Unlock()
}

// SetRoomInterceptor 挂载或卸载「一起听」房间播控拦截器。
func (c *Controller) SetRoomInterceptor(ri RoomInterceptor) {
	c.mu.Lock()
	c.roomInterceptor = ri
	c.mu.Unlock()
}

func (c *Controller) getRoomInterceptor() RoomInterceptor {
	c.mu.Lock()
	ri := c.roomInterceptor
	c.mu.Unlock()
	return ri
}

// BindSystemMedia 绑定桌面系统媒体键回调（需在 App.WhenReady 之后调用）。
func (c *Controller) BindSystemMedia() func() {
	return c.sysMedia.OnCommand(func(cmd mygo.MediaCommand, pos time.Duration) {
		switch cmd {
		case mygo.MediaPlay:
			c.Play()
		case mygo.MediaPause:
			c.Pause()
		case mygo.MediaStop:
			c.Pause()
		case mygo.MediaNext:
			c.Next()
		case mygo.MediaPrevious:
			c.Previous()
		case mygo.MediaSeek:
			c.Seek(pos)
		}
	})
}

// SetArtwork 设置当前曲目封面字节，同步给系统控制中心。
func (c *Controller) SetArtwork(trackKey string, imgBytes []byte) {
	c.mu.Lock()
	if c.current == nil || c.current.Key() != trackKey {
		c.mu.Unlock()
		return
	}
	c.artworkBytes = imgBytes
	c.syncSystemMediaLocked()
	c.mu.Unlock()
}

func (c *Controller) notify() {
	c.mu.Lock()
	fn := c.onChange
	c.mu.Unlock()
	if fn != nil {
		fn()
	}
}

// Close 停止全部播放并清理资源。
func (c *Controller) Close() {
	c.mu.Lock()
	c.gen++
	if c.loadCancel != nil {
		c.loadCancel()
		c.loadCancel = nil
	}
	c.stopVideoOverlayLocked()
	c.stopAudioLocked()
	c.mu.Unlock()
	c.sysMedia.Clear()
}

func (c *Controller) stopVideoOverlayLocked() {
	c.videoGen++
	if c.videoCancel != nil {
		c.videoCancel()
		c.videoCancel = nil
	}
	c.wantCloseVideo = true
	c.pendingVideoURL = ""
	c.pendingVideoActions = nil
	c.videoLoading = false
	c.videoReady = false
	c.videoSynced = false
	c.videoBuffering = false
	c.videoDuration = 0
	if c.hlsSessionID != "" && c.hlsServer != nil {
		c.hlsServer.Remove(c.hlsSessionID)
		c.hlsSessionID = ""
	}
}

func (c *Controller) stopAudioLocked() {
	if c.audioOffEnd != nil {
		c.audioOffEnd()
		c.audioOffEnd = nil
	}
	if c.audioInst != nil {
		c.audioInst.Close()
		c.audioInst = nil
	}
}

func (c *Controller) effectiveVolumeLocked() float64 {
	if c.muted {
		return 0
	}
	return c.volume
}

// PlayQueue 用新列表替换待播队列并立即播放指定下标曲目。
func (c *Controller) PlayQueue(tracks []bilibili.Track, startIndex int) {
	if len(tracks) == 0 {
		return
	}
	if startIndex < 0 || startIndex >= len(tracks) {
		startIndex = 0
	}
	if ri := c.getRoomInterceptor(); ri != nil && ri.HandlePlayQueue(tracks, startIndex) {
		return
	}
	c.mu.Lock()
	c.queue = append([]bilibili.Track(nil), tracks...)
	c.index = startIndex
	track := c.queue[startIndex]
	c.mu.Unlock()

	c.startTrack(track, 0, true)
}

// PlaySingle 如果曲目已在队列则切换播放，否则插入当前位置并播放。
func (c *Controller) PlaySingle(track bilibili.Track) {
	if ri := c.getRoomInterceptor(); ri != nil && ri.HandlePlaySingle(track) {
		return
	}
	c.mu.Lock()
	for i, existing := range c.queue {
		if existing.Key() == track.Key() {
			c.index = i
			t := c.queue[i]
			c.mu.Unlock()
			c.startTrack(t, 0, true)
			return
		}
	}
	insertAt := c.index + 1
	if insertAt < 0 || insertAt > len(c.queue) {
		insertAt = len(c.queue)
	}
	c.queue = append(c.queue, bilibili.Track{})
	copy(c.queue[insertAt+1:], c.queue[insertAt:])
	c.queue[insertAt] = track
	c.index = insertAt
	c.mu.Unlock()

	c.startTrack(track, 0, true)
}

// EnqueueNext 将曲目加入“下一首播放”。
func (c *Controller) EnqueueNext(track bilibili.Track) {
	if ri := c.getRoomInterceptor(); ri != nil && ri.HandleEnqueueNext(track) {
		return
	}
	c.mu.Lock()
	if len(c.queue) == 0 {
		c.queue = []bilibili.Track{track}
		c.index = 0
		c.mu.Unlock()
		c.startTrack(track, 0, true)
		return
	}
	insertAt := c.index + 1
	if insertAt > len(c.queue) {
		insertAt = len(c.queue)
	}
	c.queue = append(c.queue, bilibili.Track{})
	copy(c.queue[insertAt+1:], c.queue[insertAt:])
	c.queue[insertAt] = track
	c.statusText = "已添加到下一首播放"
	c.mu.Unlock()
	c.notify()
}

// PlayAt 播放当前队列中指定索引的曲目。
func (c *Controller) PlayAt(index int) {
	if ri := c.getRoomInterceptor(); ri != nil && ri.HandlePlayAt(index) {
		return
	}
	c.mu.Lock()
	if index < 0 || index >= len(c.queue) {
		c.mu.Unlock()
		return
	}
	c.index = index
	track := c.queue[index]
	c.mu.Unlock()
	c.startTrack(track, 0, true)
}

// RemoveFromQueue 从待播队列移除一项。
func (c *Controller) RemoveFromQueue(index int) {
	if ri := c.getRoomInterceptor(); ri != nil && ri.HandleRemoveFromQueue(index) {
		return
	}
	c.mu.Lock()
	if index < 0 || index >= len(c.queue) {
		c.mu.Unlock()
		return
	}
	wasCurrent := index == c.index
	c.queue = append(c.queue[:index], c.queue[index+1:]...)
	if index < c.index {
		c.index--
	} else if wasCurrent {
		if len(c.queue) == 0 {
			c.index = -1
			c.current = nil
			c.stopAudioLocked()
			c.stopVideoOverlayLocked()
			c.mu.Unlock()
			c.notify()
			return
		}
		if c.index >= len(c.queue) {
			c.index = 0
		}
		next := c.queue[c.index]
		c.mu.Unlock()
		c.startTrack(next, 0, true)
		return
	}
	c.mu.Unlock()
	c.notify()
}

func (c *Controller) startTrack(track bilibili.Track, startAt time.Duration, autoPlay bool) {
	c.mu.Lock()
	c.gen++
	gen := c.gen
	if c.loadCancel != nil {
		c.loadCancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	c.loadCancel = cancel

	c.stopAudioLocked()
	c.stopVideoOverlayLocked()

	tCopy := track
	c.current = &tCopy
	c.streams = nil
	c.overrideAudioID = 0
	c.activeAudioID = 0
	c.activeAudioLabel = ""
	c.offlineQuality = ""
	c.artworkBytes = nil
	c.loading = true
	c.desiredPlay = autoPlay
	c.lastPos = startAt
	c.lastError = ""
	c.statusText = "正在解析音视频流…"
	onTrackLoad := c.onTrackLoad
	cacheMgr := c.cacheMgr
	c.mu.Unlock()

	if onTrackLoad != nil {
		go onTrackLoad(track)
	}
	c.notify()

	go func() {
		defer cancel()

		// 若该曲目已手动离线固定下载，优先秒开本地音频；若当前处于 MV 模式则后台叠加静音视频画面。
		if cacheMgr != nil {
			if f, meta, ok := cacheMgr.OpenPinned(track.Key()); ok {
				inst, err := c.audioEngine.OpenFile(f)
				if err == nil {
					c.mu.Lock()
					if c.gen != gen {
						c.mu.Unlock()
						inst.Close()
						return
					}
					c.stopAudioLocked()
					c.audioInst = inst
					label := "离线"
					if meta != nil && meta.QualityLabel != "" {
						label = "离线 · " + meta.QualityLabel
					}
					c.offlineQuality = label
					inst.SetVolume(c.effectiveVolumeLocked())
					inst.SetSpeed(c.speed)
					effPos := c.lastPos
					effPlay := c.desiredPlay
					if effPos > 0 {
						inst.Seek(effPos)
					}
					c.audioOffEnd = inst.OnEnd(func() {
						c.handleTrackEnded(gen)
					})
					if effPlay {
						inst.Play()
					}
					c.loading = false
					c.desiredPlay = effPlay
					c.statusText = ""
					c.lastError = ""
					c.syncSystemMediaLocked()
					if c.videoMode != VideoOff && c.hlsServer != nil {
						c.launchVideoOverlayLocked()
					}
					c.mu.Unlock()
					c.notify()
					return
				}
			}
		}

		// 若曲目缺少 CID（如搜索结果或收藏夹列表），先解析详情拿到准确分 P 信息。
		if track.CID <= 0 {
			detail, err := c.client.VideoDetail(ctx, track.BVID)
			if err != nil {
				c.failLoad(gen, fmt.Sprintf("获取视频信息失败：%v", err))
				return
			}
			track.CID = detail.CID
			if track.Duration <= 0 {
				track.Duration = detail.Duration
			}
			if track.CoverURL == "" {
				track.CoverURL = detail.CoverURL
			}
			if track.Artist == "" {
				track.Artist = detail.Artist
			}
			if len(detail.Pages) > 1 {
				track.TotalPages = len(detail.Pages)
				if track.PartTitle == "" {
					track.PartTitle = detail.Pages[0].Part
				}
			}
			c.mu.Lock()
			if c.gen == gen {
				tUpdated := track
				c.current = &tUpdated
				if c.index >= 0 && c.index < len(c.queue) && c.queue[c.index].BVID == track.BVID && c.queue[c.index].CID == 0 {
					c.queue[c.index] = tUpdated
				}
			}
			c.mu.Unlock()
		}

		streams, err := c.client.PlayURL(ctx, track.BVID, track.CID)
		if err != nil {
			c.failLoad(gen, fmt.Sprintf("获取音频流失败：%v", err))
			return
		}
		if ctx.Err() != nil {
			return
		}

		c.mu.Lock()
		if c.gen != gen {
			c.mu.Unlock()
			return
		}
		c.streams = streams
		if c.current != nil && c.current.Duration <= 0 && streams.Duration > 0 {
			c.current.Duration = streams.Duration
		}
		targetAudioID := c.targetAudioIDLocked()
		// 若已处于 MV 模式，与纯音频并行启动静音原视频画轨，首帧更快且声音不中断。
		if c.videoMode != VideoOff && c.hlsServer != nil {
			if streams.BestVideo != nil {
				c.launchVideoOverlayLocked()
			} else {
				c.videoMode = VideoOff
			}
		}
		c.mu.Unlock()

		c.openAudioStream(ctx, gen, track, streams, targetAudioID, startAt, autoPlay, false)
	}()
}

func (c *Controller) openAudioStream(ctx context.Context, gen uint64, track bilibili.Track, streams *bilibili.StreamSet, targetAudioID int, startAt time.Duration, autoPlay bool, resumeLive bool) {
	selected := streams.SelectAudio(targetAudioID)
	if selected == nil {
		c.failLoad(gen, "未找到可用音轨")
		return
	}
	selectedID := selected.ID
	selectedLabel := selected.QualityLabel

	refresher := func(rctx context.Context) ([]string, error) {
		fresh, err := c.client.PlayURL(rctx, track.BVID, track.CID)
		if err != nil {
			return nil, err
		}
		refSel := fresh.SelectAudio(selectedID)
		if refSel == nil {
			return nil, fmt.Errorf("audio stream unavailable after refresh")
		}
		c.mu.Lock()
		if c.gen == gen {
			c.streams = fresh
		}
		c.mu.Unlock()
		return refSel.URLs, nil
	}

	c.mu.Lock()
	cacheMgr := c.cacheMgr
	c.mu.Unlock()
	cacheKey := fmt.Sprintf("%s:q%d", track.Key(), selectedID)
	inst, err := c.audioEngine.OpenURL(ctx, c.client.HTTPClient(), selected.URLs, refresher, cacheMgr, cacheKey)
	if err != nil {
		if ctx.Err() != nil {
			return
		}
		c.failLoad(gen, fmt.Sprintf("解码音频流失败：%v", err))
		return
	}

	c.mu.Lock()
	if c.gen != gen {
		c.mu.Unlock()
		inst.Close()
		return
	}
	// 同曲目切音质时在交棒前一刻读取实时播放进度与状态，避免音频倒退；
	// 常规加载完成时采用最新的 desiredPlay/lastPos，以兼容加载期间的远程同步暂停/跳转。
	effectivePos := c.lastPos
	effectivePlay := c.desiredPlay
	if resumeLive && c.audioInst != nil {
		effectivePos = c.audioInst.Position()
		effectivePlay = c.audioInst.Playing()
	}
	c.stopAudioLocked()
	c.audioInst = inst
	c.offlineQuality = ""
	c.activeAudioID = selectedID
	c.activeAudioLabel = selectedLabel
	inst.SetVolume(c.effectiveVolumeLocked())
	inst.SetSpeed(c.speed)
	if effectivePos > 0 {
		inst.Seek(effectivePos)
	}
	c.audioOffEnd = inst.OnEnd(func() {
		c.handleTrackEnded(gen)
	})
	if effectivePlay {
		inst.Play()
	}
	c.loading = false
	c.desiredPlay = effectivePlay
	c.lastPos = effectivePos
	c.statusText = ""
	c.lastError = ""
	c.syncSystemMediaLocked()
	c.mu.Unlock()
	c.notify()
}

// launchVideoOverlayLocked 在保持纯音频完全不中断的前提下，异步拉起静音视频画轨并同步到音频时钟。
// 调用方必须持有 c.mu。
func (c *Controller) launchVideoOverlayLocked() {
	if c.current == nil || c.hlsServer == nil {
		return
	}
	c.videoGen++
	videoGen := c.videoGen
	trackGen := c.gen
	if c.videoCancel != nil {
		c.videoCancel()
	}
	vctx, vcancel := context.WithCancel(context.Background())
	c.videoCancel = vcancel
	c.videoLoading = true
	c.videoReady = false
	c.videoSynced = false
	c.wantCloseVideo = false
	track := *c.current
	streams := c.streams

	go c.openVideoOverlay(vctx, trackGen, videoGen, track, streams)
}

func (c *Controller) openVideoOverlay(ctx context.Context, trackGen, videoGen uint64, track bilibili.Track, streams *bilibili.StreamSet) {
	defer func() {
		c.mu.Lock()
		if c.videoGen == videoGen && c.videoCancel != nil {
			c.videoCancel = nil
		}
		c.mu.Unlock()
	}()

	if track.CID <= 0 {
		detail, err := c.client.VideoDetail(ctx, track.BVID)
		if err != nil {
			c.failVideoOverlay(trackGen, videoGen, "原视频信息获取失败，保持纯音频播放")
			return
		}
		track.CID = detail.CID
	}

	activeStreams := streams
	if activeStreams == nil || activeStreams.IsExpiringSoon(5*time.Minute) {
		fresh, err := c.client.PlayURL(ctx, track.BVID, track.CID)
		if err != nil {
			c.failVideoOverlay(trackGen, videoGen, "原视频暂不可用，保持纯音频播放")
			return
		}
		activeStreams = fresh
		c.mu.Lock()
		if c.gen == trackGen {
			c.streams = fresh
		}
		c.mu.Unlock()
	}
	if ctx.Err() != nil {
		return
	}
	if activeStreams == nil || activeStreams.BestVideo == nil {
		c.failVideoOverlay(trackGen, videoGen, "当前曲目没有可用的视频画面")
		return
	}

	refresh := func(rctx context.Context) (*bilibili.StreamSet, error) {
		fresh, err := c.client.PlayURL(rctx, track.BVID, track.CID)
		if err != nil {
			return nil, err
		}
		c.mu.Lock()
		if c.gen == trackGen {
			c.streams = fresh
		}
		c.mu.Unlock()
		return fresh, nil
	}

	c.mu.Lock()
	hintPos := c.currentPositionLocked()
	c.mu.Unlock()

	sessID, masterURL, err := c.hlsServer.Register(ctx, activeStreams, hintPos, refresh)
	if err != nil {
		if ctx.Err() != nil {
			return
		}
		c.failVideoOverlay(trackGen, videoGen, "原视频加载失败，保持纯音频播放")
		return
	}

	c.mu.Lock()
	if c.gen != trackGen || c.videoGen != videoGen || c.videoMode == VideoOff {
		c.mu.Unlock()
		c.hlsServer.Remove(sessID)
		return
	}
	if c.hlsSessionID != "" {
		c.hlsServer.Remove(c.hlsSessionID)
	}
	c.hlsSessionID = sessID
	c.pendingVideoURL = masterURL
	c.pendingVideoGen = videoGen
	c.videoSeekApplied = false
	c.wantCloseVideo = false
	c.mu.Unlock()
	c.notify()
}

func (c *Controller) failVideoOverlay(trackGen, videoGen uint64, msg string) {
	c.mu.Lock()
	if c.gen != trackGen || c.videoGen != videoGen {
		c.mu.Unlock()
		return
	}
	c.videoMode = VideoOff
	c.videoLoading = false
	c.wantCloseVideo = true
	c.pendingVideoURL = ""
	c.statusText = msg
	c.mu.Unlock()
	c.notify()
}

func (c *Controller) failLoad(gen uint64, msg string) {
	c.mu.Lock()
	if c.gen != gen {
		c.mu.Unlock()
		return
	}
	c.loading = false
	c.desiredPlay = false
	c.lastError = msg
	c.statusText = msg
	c.mu.Unlock()
	c.notify()
}

func (c *Controller) handleTrackEnded(gen uint64) {
	c.mu.Lock()
	if c.gen != gen {
		c.mu.Unlock()
		return
	}
	ri := c.roomInterceptor
	mode := c.loopMode
	cur := c.current
	c.mu.Unlock()

	if ri != nil && ri.HandleNext(true) {
		return
	}
	if mode == LoopOne && cur != nil {
		c.startTrack(*cur, 0, true)
		return
	}
	c.Next()
}

// SetVideoMode 在纯音频与原视频三种形态间零中断切换：
// 纯音频实例始终作为主时钟持续发声，原视频仅作为静音画面层按需叠加上来并自动对齐音频进度。
func (c *Controller) SetVideoMode(mode VideoMode) {
	c.mu.Lock()
	prev := c.videoMode
	if prev == mode {
		c.mu.Unlock()
		return
	}
	track := c.current
	streams := c.streams
	wasVideo := prev != VideoOff
	wantVideo := mode != VideoOff
	if wantVideo && streams != nil && streams.BestVideo == nil {
		c.statusText = "当前曲目没有可用的视频画面"
		c.mu.Unlock()
		c.notify()
		return
	}

	c.videoMode = mode
	if track == nil || wasVideo == wantVideo {
		// 仅在视频内部形态切换（封面小窗 <-> 剧场 <-> 全屏），音频和视频均无需重启。
		c.mu.Unlock()
		c.notify()
		return
	}

	if !wantVideo {
		// MV -> 纯音频：直接卸载静音视频层，音频实例纹丝不动，零中断。
		c.stopVideoOverlayLocked()
		c.mu.Unlock()
		c.notify()
		return
	}

	// 纯音频 -> MV：音频实例继续播放，后台仅拉起静音视频画轨并对齐到实时音频进度。
	if c.hlsServer == nil {
		c.videoMode = VideoOff
		c.statusText = "当前环境不支持原视频播放"
		c.mu.Unlock()
		c.notify()
		return
	}
	c.launchVideoOverlayLocked()
	c.mu.Unlock()
	c.notify()
}

// ToggleVideo 一键在纯音频和剧场模式原视频间切换。
func (c *Controller) ToggleVideo() {
	c.mu.Lock()
	mode := c.videoMode
	c.mu.Unlock()
	if mode == VideoOff {
		c.SetVideoMode(VideoTheater)
	} else {
		c.SetVideoMode(VideoOff)
	}
}

type videoSyncAction struct {
	wantPlay   bool
	wantPause  bool
	shouldSeek bool
	seekTarget time.Duration
	shouldRate bool
	targetRate float64
}

const (
	videoSyncDeadband     = 45 * time.Millisecond
	videoSyncHardDrift    = 450 * time.Millisecond
	videoSyncSeekCooldown = 800 * time.Millisecond
	videoSyncRateCooldown = 200 * time.Millisecond
	videoSyncSeekLead     = 50 * time.Millisecond
	videoSyncPauseDrift   = 200 * time.Millisecond
	videoSyncPauseSeekGap = 250 * time.Millisecond
)

func absFloat(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}

// computeVideoSync 根据音频主时钟与静音视频画轨的实时偏差，输出平滑追赶速率或硬对齐动作。
func computeVideoSync(
	audioPos, videoPos time.Duration,
	audioPlaying, videoPlaying, videoBuffering, videoEnded bool,
	baseSpeed, appliedRate float64,
	sinceLastSeek, sinceLastRate time.Duration,
) videoSyncAction {
	var act videoSyncAction
	if baseSpeed <= 0 {
		baseSpeed = 1.0
	}
	if appliedRate <= 0 {
		appliedRate = baseSpeed
	}

	if !audioPlaying {
		if videoPlaying {
			act.wantPause = true
		}
		drift := audioPos - videoPos
		if drift < 0 {
			drift = -drift
		}
		if drift > videoSyncPauseDrift && sinceLastSeek >= videoSyncPauseSeekGap {
			act.shouldSeek = true
			act.seekTarget = audioPos
		}
		return act
	}

	if videoEnded {
		// 视频轨可能略短于音轨，默认停留在尾帧等待音频自然结束；若用户回拖进度条则重新对齐并续播。
		if videoPos-audioPos > videoSyncHardDrift && sinceLastSeek >= videoSyncSeekCooldown {
			act.shouldSeek = true
			act.seekTarget = audioPos + videoSyncSeekLead
			act.wantPlay = true
			act.shouldRate = true
			act.targetRate = baseSpeed
		}
		return act
	}

	if !videoPlaying {
		act.wantPlay = true
	}
	if videoBuffering {
		return act
	}

	drift := audioPos - videoPos
	absDrift := drift
	if absDrift < 0 {
		absDrift = -absDrift
	}

	if absDrift > videoSyncHardDrift && sinceLastSeek >= videoSyncSeekCooldown {
		act.shouldSeek = true
		target := audioPos + videoSyncSeekLead
		if target < 0 {
			target = 0
		}
		act.seekTarget = target
		if absFloat(appliedRate-baseSpeed) >= 0.005 {
			act.shouldRate = true
			act.targetRate = baseSpeed
		}
		return act
	}

	if absDrift <= videoSyncDeadband {
		if absFloat(appliedRate-baseSpeed) >= 0.005 && sinceLastRate >= videoSyncRateCooldown {
			act.shouldRate = true
			act.targetRate = baseSpeed
		}
		return act
	}

	adj := drift.Seconds() * 0.25
	if adj > 0.08 {
		adj = 0.08
	} else if adj < -0.08 {
		adj = -0.08
	}
	targetRate := baseSpeed * (1.0 + adj)
	if targetRate < 0.5 {
		targetRate = 0.5
	} else if targetRate > 2.5 {
		targetRate = 2.5
	}
	if absFloat(targetRate-appliedRate) >= 0.01 && sinceLastRate >= videoSyncRateCooldown {
		act.shouldRate = true
		act.targetRate = targetRate
	}
	return act
}

type videoSnapshotState struct {
	mode      VideoMode
	loading   bool
	ready     bool
	synced    bool
	buffering bool
	duration  time.Duration
	status    string
	lastErr   string
}

func (c *Controller) videoSnapshotStateLocked() videoSnapshotState {
	return videoSnapshotState{
		mode:      c.videoMode,
		loading:   c.videoLoading,
		ready:     c.videoReady,
		synced:    c.videoSynced,
		buffering: c.videoBuffering,
		duration:  c.videoDuration,
		status:    c.statusText,
		lastErr:   c.lastError,
	}
}

// SyncVideoOnMainThread 必须在主线程（如 UI view 内）调用，安全驱动静音 VideoInstance 的打开、对齐与关闭。
// 当快照可见的视频状态发生变化（如首帧就绪、对齐揭幕、缓冲切换或异常回退）时，会自动触发 onChange 通知界面刷新。
func (c *Controller) SyncVideoOnMainThread() VideoInstance {
	c.mu.Lock()
	before := c.videoSnapshotStateLocked()
	wantClose := c.wantCloseVideo
	c.wantCloseVideo = false
	pendingURL := c.pendingVideoURL
	pendingGen := c.pendingVideoGen
	if pendingURL != "" {
		c.pendingVideoURL = ""
	}
	actions := c.pendingVideoActions
	c.pendingVideoActions = nil
	rate := c.speed
	audioPos := c.currentPositionLocked()
	audioPlaying := c.isPlayingLocked()
	hasAudio := c.audioInst != nil
	c.mu.Unlock()

	notifyIfChanged := func() {
		c.mu.Lock()
		changed := c.videoSnapshotStateLocked() != before
		c.mu.Unlock()
		if changed {
			c.notify()
		}
	}

	if wantClose && c.videoPlayer != nil {
		c.videoPlayer.Close()
		c.videoPlayer = nil
		c.videoActiveGen = 0
		c.videoSeekApplied = false
		c.videoSeekStartedAt = time.Time{}
		c.videoAppliedRate = 0
		c.mu.Lock()
		c.videoReady = false
		c.videoSynced = false
		c.videoBuffering = false
		c.videoDuration = 0
		c.mu.Unlock()
	}

	if pendingURL != "" {
		if c.videoPlayer != nil {
			c.videoPlayer.Close()
			c.videoPlayer = nil
		}
		vp, err := c.videoOpener.OpenURL(pendingURL)
		if err != nil {
			c.mu.Lock()
			if c.videoGen == pendingGen {
				c.videoMode = VideoOff
				c.videoLoading = false
				c.lastError = fmt.Sprintf("原视频打开失败：%v", err)
				c.statusText = "原视频打开失败，保持纯音频播放"
			}
			c.mu.Unlock()
			notifyIfChanged()
			return nil
		}
		// 视频画轨全程静音，音频始终由纯音频主实例输出。
		vp.SetMuted(true)
		vp.SetVolume(0)
		vp.SetRate(rate)
		if !audioPlaying {
			vp.Pause()
		}
		c.videoPlayer = vp
		c.videoActiveGen = pendingGen
		c.videoSeekApplied = false
		c.videoSeekStartedAt = time.Time{}
		c.videoAppliedRate = rate
		c.videoLastSeekAt = time.Time{}
		c.videoLastRateAt = time.Time{}
	}

	if c.videoPlayer != nil {
		now := time.Now()
		for _, action := range actions {
			if action != nil {
				action(c.videoPlayer)
			}
		}
		if err := c.videoPlayer.Err(); err != nil {
			activeGen := c.videoActiveGen
			c.videoPlayer.Close()
			c.videoPlayer = nil
			c.videoActiveGen = 0
			c.videoSeekApplied = false
			c.videoSeekStartedAt = time.Time{}
			c.videoAppliedRate = 0
			c.mu.Lock()
			c.videoReady = false
			c.videoSynced = false
			c.videoBuffering = false
			c.videoDuration = 0
			if c.videoGen == activeGen {
				c.videoMode = VideoOff
				c.videoLoading = false
				c.lastError = fmt.Sprintf("视频播放异常：%v", err)
				c.statusText = "原视频播放异常，保持纯音频播放"
				if c.hlsSessionID != "" && c.hlsServer != nil {
					c.hlsServer.Remove(c.hlsSessionID)
					c.hlsSessionID = ""
				}
			}
			c.mu.Unlock()
			notifyIfChanged()
			return nil
		}
		if c.videoPlayer.Ready() {
			vPos := c.videoPlayer.Position()
			vBuf := c.videoPlayer.Buffering()
			vDur := c.videoPlayer.Duration()
			// 在执行首次对齐或持续追赶前，重新采样最新音频主时钟。
			c.mu.Lock()
			c.videoReady = true
			c.videoBuffering = vBuf
			if vDur > 0 {
				c.videoDuration = vDur
			}
			activeMatch := c.videoGen == c.videoActiveGen && c.videoMode != VideoOff
			if activeMatch {
				audioPos = c.currentPositionLocked()
				audioPlaying = c.isPlayingLocked()
				rate = c.speed
				hasAudio = c.audioInst != nil
				if !c.videoSeekApplied {
					c.videoSeekApplied = true
					c.videoLoading = false
					initDrift := audioPos - vPos
					if initDrift < 0 {
						initDrift = -initDrift
					}
					// 若靠 HLS EXT-X-START 已直接落在当前音频附近，立即可展示画面；否则先后台精准定位完毕再揭幕，避免闪现第 0 秒第一帧。
					needSeek := audioPos > 200*time.Millisecond && initDrift > videoSyncHardDrift
					if !needSeek {
						c.videoSynced = true
					}
					c.mu.Unlock()

					c.videoPlayer.SetMuted(true)
					c.videoPlayer.SetVolume(0)
					c.videoPlayer.SetRate(rate)
					if needSeek {
						target := audioPos
						if audioPlaying {
							target += videoSyncSeekLead
						}
						c.videoPlayer.Seek(target)
						c.videoSeekStartedAt = now
						c.videoLastSeekAt = now
					}
					if audioPlaying {
						c.videoPlayer.Play()
					} else {
						c.videoPlayer.Pause()
					}
					c.videoLastRateAt = now
					c.videoAppliedRate = rate
				} else {
					syncedNow := c.videoSynced
					if !syncedNow {
						curDrift := audioPos - vPos
						if curDrift < 0 {
							curDrift = -curDrift
						}
						// 等画面真正到达音频进度附近（或超过 1.5s 兜底上限）后再揭幕显示视频。
						if (curDrift <= 550*time.Millisecond && !vBuf) || (!c.videoSeekStartedAt.IsZero() && now.Sub(c.videoSeekStartedAt) >= 1500*time.Millisecond) {
							c.videoSynced = true
							syncedNow = true
						}
					}
					c.mu.Unlock()
					if hasAudio && syncedNow {
						sinceSeek := time.Hour
						if !c.videoLastSeekAt.IsZero() {
							sinceSeek = now.Sub(c.videoLastSeekAt)
						}
						sinceRate := time.Hour
						if !c.videoLastRateAt.IsZero() {
							sinceRate = now.Sub(c.videoLastRateAt)
						}
						act := computeVideoSync(
							audioPos,
							vPos,
							audioPlaying,
							c.videoPlayer.Playing(),
							vBuf,
							c.videoPlayer.Ended(),
							rate,
							c.videoAppliedRate,
							sinceSeek,
							sinceRate,
						)
						if act.shouldSeek {
							c.videoPlayer.Seek(act.seekTarget)
							c.videoLastSeekAt = now
						}
						if act.shouldRate {
							c.videoPlayer.SetRate(act.targetRate)
							c.videoAppliedRate = act.targetRate
							c.videoLastRateAt = now
						}
						if act.wantPlay {
							c.videoPlayer.Play()
						} else if act.wantPause {
							c.videoPlayer.Pause()
						}
					}
				}
			} else {
				c.mu.Unlock()
			}
		}
	}

	notifyIfChanged()
	return c.videoPlayer
}

func (c *Controller) currentPositionLocked() time.Duration {
	if c.audioInst != nil {
		return c.audioInst.Position()
	}
	return c.lastPos
}

func (c *Controller) isPlayingLocked() bool {
	if c.audioInst != nil {
		return c.audioInst.Playing()
	}
	return c.desiredPlay
}

// ApplyRemoteState 由「一起听」同步引擎直接驱动本地播放器对齐房间权威状态（绕过 RoomInterceptor 避免回环）。
func (c *Controller) ApplyRemoteState(target RemotePlaybackTarget) {
	if target.Speed < 0.5 || target.Speed > 2.0 {
		target.Speed = 1.0
	}
	switch target.LoopMode {
	case LoopList, LoopOne, LoopShuffle:
	default:
		target.LoopMode = LoopList
	}
	if target.Position < 0 {
		target.Position = 0
	}
	driftLimit := target.DriftLimit
	if driftLimit <= 0 {
		driftLimit = 2 * time.Second
	}

	c.mu.Lock()
	changed := false
	if !sameTrackSlice(c.queue, target.Queue) {
		c.queue = append([]bilibili.Track(nil), target.Queue...)
		changed = true
	}
	if c.loopMode != target.LoopMode {
		c.loopMode = target.LoopMode
		changed = true
	}
	if c.speed != target.Speed {
		c.speed = target.Speed
		if c.audioInst != nil {
			c.audioInst.SetSpeed(target.Speed)
		}
		if c.videoMode != VideoOff {
			sp := target.Speed
			c.pendingVideoActions = append(c.pendingVideoActions, func(vp VideoInstance) {
				vp.SetRate(sp)
				c.videoAppliedRate = sp
				c.videoLastRateAt = time.Now()
			})
		}
		changed = true
	}

	// 房间队列清空时停止本地播放。
	if target.Index < 0 || target.Index >= len(target.Queue) {
		if c.index != -1 || c.current != nil || c.audioInst != nil {
			c.index = -1
			c.current = nil
			c.loading = false
			c.desiredPlay = false
			c.lastPos = 0
			c.stopAudioLocked()
			c.stopVideoOverlayLocked()
			changed = true
		}
		c.mu.Unlock()
		if changed {
			c.notify()
		}
		return
	}

	if c.index != target.Index {
		c.index = target.Index
		changed = true
	}

	wantTrack := target.Queue[target.Index]
	sameTrack := c.current != nil && (c.current.Key() == wantTrack.Key() || (wantTrack.CID == 0 && c.current.BVID == wantTrack.BVID))

	if !sameTrack {
		c.remoteTrackStartedAt = time.Now()
		c.mu.Unlock()
		c.startTrack(wantTrack, target.Position, target.Playing)
		return
	}

	// 同一首歌：如果当前正在加载，仅更新期望状态与起始位置，加载完成后自动生效。
	if c.loading {
		if c.desiredPlay != target.Playing {
			c.desiredPlay = target.Playing
			changed = true
		}
		if target.ForceSeek {
			c.lastPos = target.Position
			changed = true
		}
		c.mu.Unlock()
		if changed {
			c.notify()
		}
		return
	}

	// 若当前曲目在本机加载失败（例如会员受限），不要反复重试同一首，等房内切到下一首自动恢复。
	if c.audioInst == nil {
		c.mu.Unlock()
		if changed {
			c.notify()
		}
		return
	}

	// 同步播放/暂停态。
	curPlaying := c.audioInst.Playing()
	if target.Playing && !curPlaying {
		c.desiredPlay = true
		c.audioInst.Play()
		if c.videoMode != VideoOff {
			c.pendingVideoActions = append(c.pendingVideoActions, func(vp VideoInstance) { vp.Play() })
		}
		c.syncSystemMediaLocked()
		changed = true
	} else if !target.Playing && curPlaying {
		c.desiredPlay = false
		c.audioInst.Pause()
		if c.videoMode != VideoOff {
			c.pendingVideoActions = append(c.pendingVideoActions, func(vp VideoInstance) { vp.Pause() })
		}
		c.syncSystemMediaLocked()
		changed = true
	}

	// 同步进度：起播缓冲 3 秒保护期内跳过常规漂移校准；仅 ForceSeek 或偏差超限时 Seek。
	curPos := c.audioInst.Position()
	drift := curPos - target.Position
	if drift < 0 {
		drift = -drift
	}
	inGrace := !target.ForceSeek && !c.remoteTrackStartedAt.IsZero() && time.Since(c.remoteTrackStartedAt) < 3*time.Second
	needSeek := false
	if target.ForceSeek && drift > 350*time.Millisecond {
		needSeek = true
	} else if !inGrace && drift > driftLimit {
		needSeek = true
	}
	if needSeek {
		c.lastPos = target.Position
		c.audioInst.Seek(target.Position)
		if c.videoMode != VideoOff {
			pos := target.Position
			c.pendingVideoActions = append(c.pendingVideoActions, func(vp VideoInstance) {
				vp.Seek(pos)
				c.videoLastSeekAt = time.Now()
			})
		}
		c.syncSystemMediaLocked()
		changed = true
	}

	c.mu.Unlock()
	if changed {
		c.notify()
	}
}

func sameTrackSlice(a, b []bilibili.Track) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Key() != b[i].Key() || a[i].Title != b[i].Title {
			return false
		}
	}
	return true
}

// Play 开始或恢复播放。
func (c *Controller) Play() {
	c.mu.Lock()
	ri := c.roomInterceptor
	pos := c.currentPositionLocked()
	c.mu.Unlock()
	if ri != nil && ri.HandleSetPlaying(true, pos) {
		return
	}
	c.mu.Lock()
	c.desiredPlay = true
	if c.audioInst != nil {
		c.audioInst.Play()
		c.syncSystemMediaLocked()
	}
	if c.videoMode != VideoOff {
		c.pendingVideoActions = append(c.pendingVideoActions, func(vp VideoInstance) { vp.Play() })
	}
	c.mu.Unlock()
	c.notify()
}

// Pause 暂停播放。
func (c *Controller) Pause() {
	c.mu.Lock()
	ri := c.roomInterceptor
	pos := c.currentPositionLocked()
	c.mu.Unlock()
	if ri != nil && ri.HandleSetPlaying(false, pos) {
		return
	}
	c.mu.Lock()
	c.desiredPlay = false
	if c.audioInst != nil {
		c.audioInst.Pause()
		c.syncSystemMediaLocked()
	}
	if c.videoMode != VideoOff {
		c.pendingVideoActions = append(c.pendingVideoActions, func(vp VideoInstance) { vp.Pause() })
	}
	c.mu.Unlock()
	c.notify()
}

// TogglePlayPause 切换播放与暂停。
func (c *Controller) TogglePlayPause() {
	c.mu.Lock()
	playing := c.isPlayingLocked()
	hasTrack := c.current != nil
	c.mu.Unlock()
	if !hasTrack {
		return
	}
	if playing {
		c.Pause()
	} else {
		c.Play()
	}
}

// Seek 跳转到指定时间位置。
func (c *Controller) Seek(d time.Duration) {
	if d < 0 {
		d = 0
	}
	if ri := c.getRoomInterceptor(); ri != nil && ri.HandleSeek(d) {
		return
	}
	c.mu.Lock()
	c.lastPos = d
	if c.audioInst != nil {
		c.audioInst.Seek(d)
		c.syncSystemMediaLocked()
	}
	if c.videoMode != VideoOff {
		target := d
		c.pendingVideoActions = append(c.pendingVideoActions, func(vp VideoInstance) {
			vp.Seek(target)
			c.videoLastSeekAt = time.Now()
		})
	}
	c.mu.Unlock()
	c.notify()
}

// SetVolume 设置音量（0.0 - 1.0）。
func (c *Controller) SetVolume(v float64) {
	if v < 0 {
		v = 0
	}
	if v > 1 {
		v = 1
	}
	c.mu.Lock()
	c.volume = v
	if v > 0 {
		c.muted = false
	}
	eff := c.effectiveVolumeLocked()
	if c.audioInst != nil {
		c.audioInst.SetVolume(eff)
	}
	c.mu.Unlock()
	c.notify()
}

// ToggleMute 切换静音。
func (c *Controller) ToggleMute() {
	c.mu.Lock()
	c.muted = !c.muted
	eff := c.effectiveVolumeLocked()
	if c.audioInst != nil {
		c.audioInst.SetVolume(eff)
	}
	c.mu.Unlock()
	c.notify()
}

// SetSpeed 设置播放倍速（0.5x - 2.0x，保持音调不变）。
func (c *Controller) SetSpeed(s float64) {
	if s < 0.5 {
		s = 0.5
	}
	if s > 2.0 {
		s = 2.0
	}
	if ri := c.getRoomInterceptor(); ri != nil && ri.HandleSetSpeed(s) {
		return
	}
	c.mu.Lock()
	c.speed = s
	if c.audioInst != nil {
		c.audioInst.SetSpeed(s)
	}
	if c.videoMode != VideoOff {
		sp := s
		c.pendingVideoActions = append(c.pendingVideoActions, func(vp VideoInstance) {
			vp.SetRate(sp)
			c.videoAppliedRate = sp
			c.videoLastRateAt = time.Now()
		})
	}
	c.mu.Unlock()
	c.notify()
}

// CycleLoopMode 循环切换播放模式：列表循环 → 单曲循环 → 随机播放。
func (c *Controller) CycleLoopMode() {
	c.mu.Lock()
	next := (c.loopMode + 1) % 3
	ri := c.roomInterceptor
	c.mu.Unlock()
	if ri != nil && ri.HandleSetLoopMode(next) {
		return
	}
	c.mu.Lock()
	c.loopMode = next
	c.mu.Unlock()
	c.notify()
}

// SetLoopMode 直接设置播放循环模式。
func (c *Controller) SetLoopMode(mode LoopMode) {
	switch mode {
	case LoopList, LoopOne, LoopShuffle:
	default:
		mode = LoopList
	}
	if ri := c.getRoomInterceptor(); ri != nil && ri.HandleSetLoopMode(mode) {
		return
	}
	c.mu.Lock()
	changed := c.loopMode != mode
	c.loopMode = mode
	c.mu.Unlock()
	if changed {
		c.notify()
	}
}

// Next 切到下一首。
func (c *Controller) Next() {
	if ri := c.getRoomInterceptor(); ri != nil && ri.HandleNext(false) {
		return
	}
	c.mu.Lock()
	if len(c.queue) == 0 {
		c.mu.Unlock()
		return
	}
	var nextIdx int
	if c.loopMode == LoopShuffle && len(c.queue) > 1 {
		nextIdx = rand.IntN(len(c.queue) - 1)
		if nextIdx >= c.index {
			nextIdx++
		}
	} else {
		nextIdx = (c.index + 1) % len(c.queue)
	}
	c.index = nextIdx
	track := c.queue[nextIdx]
	c.mu.Unlock()
	c.startTrack(track, 0, true)
}

// Previous 切到上一首（若当前已播超过 5 秒则先回到本曲开头）。
func (c *Controller) Previous() {
	c.mu.Lock()
	ri := c.roomInterceptor
	pos := c.currentPositionLocked()
	c.mu.Unlock()
	if ri != nil && ri.HandlePrevious(pos) {
		return
	}
	c.mu.Lock()
	if len(c.queue) == 0 {
		c.mu.Unlock()
		return
	}
	if c.currentPositionLocked() > 5*time.Second {
		c.mu.Unlock()
		c.Seek(0)
		return
	}
	prevIdx := c.index - 1
	if prevIdx < 0 {
		prevIdx = len(c.queue) - 1
	}
	c.index = prevIdx
	track := c.queue[prevIdx]
	c.mu.Unlock()
	c.startTrack(track, 0, true)
}

// SetTrackDisplayResolver 注册系统媒体控制展示信息解析器（用于将自定义歌名、导入原歌名或精简标题同步至锁屏/通知栏/车机）。
func (c *Controller) SetTrackDisplayResolver(fn TrackDisplayFunc) {
	c.mu.Lock()
	c.trackDisplayResolver = fn
	c.syncSystemMediaLocked()
	c.mu.Unlock()
}

// RefreshSystemMedia 主动刷新系统媒体控制元数据（当用户切换标题精简开关或编辑当前歌曲名时调用）。
func (c *Controller) RefreshSystemMedia() {
	c.mu.Lock()
	c.syncSystemMediaLocked()
	c.mu.Unlock()
}

func (c *Controller) syncSystemMediaLocked() {
	if c.current == nil {
		return
	}
	dur := time.Duration(c.current.Duration) * time.Second
	if c.audioInst != nil && c.audioInst.Duration() > 0 {
		dur = c.audioInst.Duration()
	}
	title := c.current.DisplayTitle()
	artist := c.current.Artist
	album := c.current.Title
	if c.trackDisplayResolver != nil {
		if t, ar, al := c.trackDisplayResolver(*c.current); strings.TrimSpace(t) != "" {
			title = t
			if strings.TrimSpace(ar) != "" {
				artist = ar
			}
			if strings.TrimSpace(al) != "" {
				album = al
			}
		}
	}
	c.sysMedia.Update(
		title,
		artist,
		album,
		c.artworkBytes,
		dur,
		c.currentPositionLocked(),
		c.speed,
		c.isPlayingLocked(),
	)
}

// Snapshot 返回当前播放器状态的线程安全副本。
func (c *Controller) Snapshot() Snapshot {
	c.mu.Lock()
	defer c.mu.Unlock()

	snap := Snapshot{
		Queue:            append([]bilibili.Track(nil), c.queue...),
		QueueIndex:       c.index,
		Playing:          c.isPlayingLocked(),
		Loading:          c.loading,
		Volume:           c.volume,
		Muted:            c.muted,
		Speed:            c.speed,
		LoopMode:         c.loopMode,
		VideoMode:        c.videoMode,
		PreferredAudioID: c.preferredAudioID,
		StatusText:       c.statusText,
		LastError:        c.lastError,
		Position:         c.currentPositionLocked(),
	}
	if c.current != nil {
		tCopy := *c.current
		snap.Track = &tCopy
		if tCopy.Duration > 0 {
			snap.Duration = time.Duration(tCopy.Duration) * time.Second
		}
	}
	if c.audioInst != nil && c.audioInst.Duration() > 0 {
		snap.Duration = c.audioInst.Duration()
	}
	if c.videoMode != VideoOff {
		snap.VideoReady = c.videoReady && c.videoSynced
		if c.videoLoading || !c.videoReady || !c.videoSynced || c.videoBuffering {
			snap.Buffering = true
		}
		if snap.Duration <= 0 && c.videoDuration > 0 {
			snap.Duration = c.videoDuration
		}
	}
	if c.offlineQuality != "" {
		snap.AudioQuality = c.offlineQuality
		snap.OfflinePlaying = true
	} else if c.activeAudioLabel != "" {
		snap.AudioQuality = c.activeAudioLabel
		snap.AudioQualityID = c.activeAudioID
	}
	if c.streams != nil {
		if snap.AudioQuality == "" {
			if sel := c.streams.SelectAudio(c.targetAudioIDLocked()); sel != nil {
				snap.AudioQuality = sel.QualityLabel
				snap.AudioQualityID = sel.ID
			}
		}
		opts := c.streams.AudioOptions()
		if len(opts) > 0 {
			snap.AvailableQualities = make([]AudioQualityOption, 0, len(opts))
			for _, a := range opts {
				snap.AvailableQualities = append(snap.AvailableQualities, AudioQualityOption{
					ID:        a.ID,
					Label:     a.QualityLabel,
					Bandwidth: a.Bandwidth,
					IsFLAC:    a.IsFLAC,
				})
			}
		}
		if c.streams.BestVideo != nil {
			snap.HasVideo = true
			snap.VideoQuality = c.streams.BestVideo.QualityLabel
		}
	}
	return snap
}
