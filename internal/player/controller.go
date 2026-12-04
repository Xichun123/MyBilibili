package player

import (
	"context"
	"fmt"
	"math/rand/v2"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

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

// Snapshot 是供 UI 安全读取的播放器只读快照。
type Snapshot struct {
	Track        *bilibili.Track
	Queue        []bilibili.Track
	QueueIndex   int
	Playing      bool
	Loading      bool
	Buffering    bool
	Position     time.Duration
	Duration     time.Duration
	Volume       float64
	Muted        bool
	Speed        float64
	LoopMode     LoopMode
	VideoMode    VideoMode
	HasVideo     bool
	AudioQuality string
	VideoQuality string
	StatusText   string
	LastError    string
}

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

	mu              sync.Mutex
	gen             uint64
	loadCancel      context.CancelFunc
	queue           []bilibili.Track
	index           int
	current         *bilibili.Track
	streams         *bilibili.StreamSet
	offlineQuality  string
	audioInst     AudioInstance
	audioOffEnd   func()
	hlsSessionID  string
	volume        float64
	muted         bool
	speed         float64
	loopMode      LoopMode
	videoMode     VideoMode
	loading       bool
	desiredPlay   bool
	lastPos       time.Duration
	statusText    string
	lastError     string
	artworkBytes  []byte

	// 以下字段由主线程 SyncVideoOnMainThread 独占操作 ui.VideoPlayer，满足 MyGo 线程约束。
	videoPlayer      *ui.VideoPlayer
	videoActiveGen   uint64
	pendingVideoURL  string
	pendingVideoGen  uint64
	pendingVideoSeek time.Duration
	pendingVideoPlay bool
	videoSeekApplied bool
	wantCloseVideo   bool
	pendingAction    func(*ui.VideoPlayer)
}

// NewController 创建播放器控制器。
func NewController(client *bilibili.Client, hls *dashhls.Server, audioEng AudioBackend, videoOp VideoOpener, sysMedia SystemMedia) *Controller {
	if audioEng == nil {
		audioEng = NewDesktopAudioBackend()
	}
	if videoOp == nil {
		videoOp = DesktopVideoOpener{}
	}
	if sysMedia == nil {
		sysMedia = NewDesktopSystemMedia(false)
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

// SetCallbacks 注册 UI 刷新通知与切歌通知（例如触发歌词加载与封面下载）。
func (c *Controller) SetCallbacks(onChange func(), onTrackLoad func(bilibili.Track)) {
	c.mu.Lock()
	c.onChange = onChange
	c.onTrackLoad = onTrackLoad
	c.mu.Unlock()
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
	c.stopAudioLocked()
	c.wantCloseVideo = true
	c.pendingVideoURL = ""
	if c.hlsSessionID != "" && c.hlsServer != nil {
		c.hlsServer.Remove(c.hlsSessionID)
		c.hlsSessionID = ""
	}
	c.mu.Unlock()
	c.sysMedia.Clear()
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
	c.mu.Lock()
	c.queue = append([]bilibili.Track(nil), tracks...)
	c.index = startIndex
	track := c.queue[startIndex]
	c.mu.Unlock()

	c.startTrack(track, 0, true)
}

// PlaySingle 如果曲目已在队列则切换播放，否则插入当前位置并播放。
func (c *Controller) PlaySingle(track bilibili.Track) {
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
			c.wantCloseVideo = true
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
	c.wantCloseVideo = true
	c.pendingVideoURL = ""
	if c.hlsSessionID != "" && c.hlsServer != nil {
		c.hlsServer.Remove(c.hlsSessionID)
		c.hlsSessionID = ""
	}

	tCopy := track
	c.current = &tCopy
	c.streams = nil
	c.offlineQuality = ""
	c.artworkBytes = nil
	c.loading = true
	c.desiredPlay = autoPlay
	c.lastPos = startAt
	c.lastError = ""
	c.statusText = "正在解析音视频流…"
	wantVideo := c.videoMode != VideoOff
	onTrackLoad := c.onTrackLoad
	cacheMgr := c.cacheMgr
	c.mu.Unlock()

	if onTrackLoad != nil {
		go onTrackLoad(track)
	}
	c.notify()

	go func() {
		defer cancel()

		// 纯音频模式下，若该曲目已手动离线固定下载，完全无需联网即可秒开本地播放。
		if !wantVideo && cacheMgr != nil {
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
					c.wantCloseVideo = true
					c.audioInst = inst
					label := "离线"
					if meta != nil && meta.QualityLabel != "" {
						label = "离线 · " + meta.QualityLabel
					}
					c.offlineQuality = label
					inst.SetVolume(c.effectiveVolumeLocked())
					inst.SetSpeed(c.speed)
					if startAt > 0 {
						inst.Seek(startAt)
					}
					c.audioOffEnd = inst.OnEnd(func() {
						c.handleTrackEnded(gen)
					})
					if autoPlay {
						inst.Play()
					}
					c.loading = false
					c.desiredPlay = autoPlay
					c.statusText = ""
					c.lastError = ""
					c.syncSystemMediaLocked()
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
		wantVideoNow := c.videoMode != VideoOff && streams.BestVideo != nil && c.hlsServer != nil
		c.mu.Unlock()

		if wantVideoNow || (wantVideo && streams.BestVideo != nil && c.hlsServer != nil) {
			if err := c.openVideoStream(ctx, gen, track, streams, startAt, autoPlay); err == nil {
				return
			}
			// 视频通道异常时自动回退到纯音频播放，避免中断听歌。
			c.mu.Lock()
			if c.gen == gen {
				c.videoMode = VideoOff
				c.statusText = "原视频暂不可用，已切回纯音频播放"
			}
			c.mu.Unlock()
		}

		c.openAudioStream(ctx, gen, track, streams, startAt, autoPlay)
	}()
}

func (c *Controller) openAudioStream(ctx context.Context, gen uint64, track bilibili.Track, streams *bilibili.StreamSet, startAt time.Duration, autoPlay bool) {
	if streams == nil || streams.BestAudio == nil {
		c.failLoad(gen, "未找到可用音轨")
		return
	}

	refresher := func(rctx context.Context) ([]string, error) {
		fresh, err := c.client.PlayURL(rctx, track.BVID, track.CID)
		if err != nil || fresh.BestAudio == nil {
			return nil, err
		}
		c.mu.Lock()
		if c.gen == gen {
			c.streams = fresh
		}
		c.mu.Unlock()
		return fresh.BestAudio.URLs, nil
	}

	c.mu.Lock()
	cacheMgr := c.cacheMgr
	c.mu.Unlock()
	inst, err := c.audioEngine.OpenURL(ctx, c.client.HTTPClient(), streams.BestAudio.URLs, refresher, cacheMgr, track.Key())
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
	c.stopAudioLocked()
	c.wantCloseVideo = true
	c.audioInst = inst
	inst.SetVolume(c.effectiveVolumeLocked())
	inst.SetSpeed(c.speed)
	if startAt > 0 {
		inst.Seek(startAt)
	}
	c.audioOffEnd = inst.OnEnd(func() {
		c.handleTrackEnded(gen)
	})
	if autoPlay {
		inst.Play()
	}
	c.loading = false
	c.desiredPlay = autoPlay
	c.statusText = ""
	c.lastError = ""
	c.syncSystemMediaLocked()
	c.mu.Unlock()
	c.notify()
}

func (c *Controller) openVideoStream(ctx context.Context, gen uint64, track bilibili.Track, streams *bilibili.StreamSet, startAt time.Duration, autoPlay bool) error {
	if c.hlsServer == nil || streams == nil || streams.BestVideo == nil || streams.BestAudio == nil {
		return fmt.Errorf("video stream unavailable")
	}

	refresh := func(rctx context.Context) (*bilibili.StreamSet, error) {
		fresh, err := c.client.PlayURL(rctx, track.BVID, track.CID)
		if err != nil {
			return nil, err
		}
		c.mu.Lock()
		if c.gen == gen {
			c.streams = fresh
		}
		c.mu.Unlock()
		return fresh, nil
	}

	sessID, masterURL, err := c.hlsServer.Register(ctx, streams, refresh)
	if err != nil {
		return err
	}

	c.mu.Lock()
	if c.gen != gen {
		c.mu.Unlock()
		c.hlsServer.Remove(sessID)
		return context.Canceled
	}
	c.stopAudioLocked()
	if c.hlsSessionID != "" {
		c.hlsServer.Remove(c.hlsSessionID)
	}
	c.hlsSessionID = sessID
	c.pendingVideoURL = masterURL
	c.pendingVideoGen = gen
	c.pendingVideoSeek = startAt
	c.pendingVideoPlay = autoPlay
	c.videoSeekApplied = false
	c.wantCloseVideo = false
	c.loading = true
	c.desiredPlay = autoPlay
	c.statusText = "正在加载原视频…"
	c.lastError = ""
	c.mu.Unlock()
	c.notify()
	return nil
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
	mode := c.loopMode
	cur := c.current
	c.mu.Unlock()

	if mode == LoopOne && cur != nil {
		c.startTrack(*cur, 0, true)
		return
	}
	c.Next()
}

// SetVideoMode 在纯音频与原视频三种形态间无缝切换，自动保留当前进度与播放状态。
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
		// 仅在视频内部形态切换（封面小窗 <-> 剧场 <-> 全屏），无需重开流。
		c.mu.Unlock()
		c.notify()
		return
	}

	// 读取当前精确进度与播放态用于音画无缝接力。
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
	if wantVideo {
		c.statusText = "正在切换到原视频…"
	} else {
		c.statusText = "正在切回纯音频…"
		c.wantCloseVideo = true
		c.pendingVideoURL = ""
	}
	tCopy := *track
	c.mu.Unlock()
	c.notify()

	go func() {
		defer cancel()
		// 切流前先检查直链是否距离过期不足 5 分钟，过期则先静默刷新避免 403。
		activeStreams := streams
		if activeStreams == nil || activeStreams.IsExpiringSoon(5*time.Minute) {
			fresh, err := c.client.PlayURL(ctx, tCopy.BVID, tCopy.CID)
			if err != nil {
				c.failLoad(gen, fmt.Sprintf("刷新音视频流失败：%v", err))
				return
			}
			activeStreams = fresh
			c.mu.Lock()
			if c.gen == gen {
				c.streams = fresh
			}
			c.mu.Unlock()
		}

		if wantVideo {
			if err := c.openVideoStream(ctx, gen, tCopy, activeStreams, pos, playing); err != nil {
				c.mu.Lock()
				if c.gen == gen {
					c.videoMode = VideoOff
					c.statusText = "原视频切换失败，保持纯音频播放"
				}
				c.mu.Unlock()
				c.openAudioStream(ctx, gen, tCopy, activeStreams, pos, playing)
			}
			return
		}
		c.openAudioStream(ctx, gen, tCopy, activeStreams, pos, playing)
	}()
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

// SyncVideoOnMainThread 必须在主线程（如 UI view 内）调用，安全驱动 ui.VideoPlayer 的打开、seek、播控与关闭。
func (c *Controller) SyncVideoOnMainThread() *ui.VideoPlayer {
	c.mu.Lock()
	wantClose := c.wantCloseVideo
	c.wantCloseVideo = false
	pendingURL := c.pendingVideoURL
	pendingGen := c.pendingVideoGen
	pendingPlay := c.pendingVideoPlay
	if pendingURL != "" {
		c.pendingVideoURL = ""
	}
	action := c.pendingAction
	c.pendingAction = nil
	vol := c.effectiveVolumeLocked()
	rate := c.speed
	c.mu.Unlock()

	if wantClose && c.videoPlayer != nil {
		c.videoPlayer.Close()
		c.videoPlayer = nil
		c.videoActiveGen = 0
	}

	if pendingURL != "" {
		if c.videoPlayer != nil {
			c.videoPlayer.Close()
			c.videoPlayer = nil
		}
		vp, err := c.videoOpener.OpenURL(pendingURL)
		if err != nil {
			c.mu.Lock()
			if c.gen == pendingGen {
				c.videoMode = VideoOff
				c.loading = false
				c.lastError = fmt.Sprintf("原视频打开失败：%v", err)
				c.statusText = c.lastError
			}
			c.mu.Unlock()
			return nil
		}
		vp.SetVolume(vol)
		vp.SetRate(rate)
		if !pendingPlay {
			vp.Pause()
		}
		c.videoPlayer = vp
		c.videoActiveGen = pendingGen
	}

	if c.videoPlayer != nil {
		if action != nil {
			action(c.videoPlayer)
		}
		if err := c.videoPlayer.Err(); err != nil {
			c.mu.Lock()
			if c.gen == c.videoActiveGen {
				c.lastError = fmt.Sprintf("视频播放异常：%v", err)
				c.statusText = c.lastError
			}
			c.mu.Unlock()
		}
		if c.videoPlayer.Ready() {
			c.mu.Lock()
			if c.gen == c.videoActiveGen {
				if !c.videoSeekApplied {
					c.videoSeekApplied = true
					c.loading = false
					c.statusText = ""
					seekTarget := c.pendingVideoSeek
					wantPlay := c.pendingVideoPlay
					c.mu.Unlock()
					if seekTarget > 500*time.Millisecond {
						c.videoPlayer.Seek(seekTarget)
					}
					if wantPlay {
						c.videoPlayer.Play()
					} else {
						c.videoPlayer.Pause()
					}
				} else {
					c.lastPos = c.videoPlayer.Position()
					c.mu.Unlock()
				}
			} else {
				c.mu.Unlock()
			}
		}
		if c.videoPlayer.Ended() {
			gen := c.videoActiveGen
			c.videoPlayer.Close()
			c.videoPlayer = nil
			c.videoActiveGen = 0
			go c.handleTrackEnded(gen)
		}
	}

	return c.videoPlayer
}

func (c *Controller) currentPositionLocked() time.Duration {
	if c.videoMode != VideoOff {
		if c.videoPlayer != nil && c.videoPlayer.Ready() {
			return c.videoPlayer.Position()
		}
		return c.lastPos
	}
	if c.audioInst != nil {
		return c.audioInst.Position()
	}
	return c.lastPos
}

func (c *Controller) isPlayingLocked() bool {
	if c.videoMode != VideoOff {
		if c.videoPlayer != nil {
			return c.videoPlayer.Playing()
		}
		return c.desiredPlay
	}
	if c.audioInst != nil {
		return c.audioInst.Playing()
	}
	return c.desiredPlay
}

// Play 开始或恢复播放。
func (c *Controller) Play() {
	c.mu.Lock()
	c.desiredPlay = true
	if c.videoMode != VideoOff {
		c.pendingVideoPlay = true
		c.pendingAction = func(vp *ui.VideoPlayer) { vp.Play() }
		c.syncSystemMediaLocked()
		c.mu.Unlock()
		c.notify()
		return
	}
	if c.audioInst != nil {
		c.audioInst.Play()
		c.syncSystemMediaLocked()
	}
	c.mu.Unlock()
	c.notify()
}

// Pause 暂停播放。
func (c *Controller) Pause() {
	c.mu.Lock()
	c.desiredPlay = false
	if c.videoMode != VideoOff {
		c.pendingVideoPlay = false
		c.pendingAction = func(vp *ui.VideoPlayer) { vp.Pause() }
		c.syncSystemMediaLocked()
		c.mu.Unlock()
		c.notify()
		return
	}
	if c.audioInst != nil {
		c.audioInst.Pause()
		c.syncSystemMediaLocked()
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
	c.mu.Lock()
	c.lastPos = d
	if c.videoMode != VideoOff {
		c.pendingVideoSeek = d
		c.pendingAction = func(vp *ui.VideoPlayer) { vp.Seek(d) }
		c.syncSystemMediaLocked()
		c.mu.Unlock()
		c.notify()
		return
	}
	if c.audioInst != nil {
		c.audioInst.Seek(d)
		c.syncSystemMediaLocked()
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
	if c.videoMode != VideoOff {
		c.pendingAction = func(vp *ui.VideoPlayer) { vp.SetVolume(eff) }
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
	if c.videoMode != VideoOff {
		c.pendingAction = func(vp *ui.VideoPlayer) { vp.SetVolume(eff) }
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
	c.mu.Lock()
	c.speed = s
	if c.audioInst != nil {
		c.audioInst.SetSpeed(s)
	}
	if c.videoMode != VideoOff {
		c.pendingAction = func(vp *ui.VideoPlayer) { vp.SetRate(s) }
	}
	c.mu.Unlock()
	c.notify()
}

// CycleLoopMode 循环切换播放模式：列表循环 → 单曲循环 → 随机播放。
func (c *Controller) CycleLoopMode() {
	c.mu.Lock()
	c.loopMode = (c.loopMode + 1) % 3
	c.mu.Unlock()
	c.notify()
}

// Next 切到下一首。
func (c *Controller) Next() {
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

func (c *Controller) syncSystemMediaLocked() {
	if c.current == nil {
		return
	}
	dur := time.Duration(c.current.Duration) * time.Second
	if c.audioInst != nil && c.audioInst.Duration() > 0 {
		dur = c.audioInst.Duration()
	}
	c.sysMedia.Update(
		c.current.DisplayTitle(),
		c.current.Artist,
		c.current.Title,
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
		Queue:      append([]bilibili.Track(nil), c.queue...),
		QueueIndex: c.index,
		Playing:    c.isPlayingLocked(),
		Loading:    c.loading,
		Volume:     c.volume,
		Muted:      c.muted,
		Speed:      c.speed,
		LoopMode:   c.loopMode,
		VideoMode:  c.videoMode,
		StatusText: c.statusText,
		LastError:  c.lastError,
		Position:   c.currentPositionLocked(),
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
	if c.videoMode != VideoOff && c.videoPlayer != nil {
		snap.Buffering = c.videoPlayer.Buffering()
		if d := c.videoPlayer.Duration(); d > 0 {
			snap.Duration = d
		}
	}
	if c.offlineQuality != "" {
		snap.AudioQuality = c.offlineQuality
	}
	if c.streams != nil {
		if c.streams.BestAudio != nil && snap.AudioQuality == "" {
			snap.AudioQuality = c.streams.BestAudio.QualityLabel
		}
		if c.streams.BestVideo != nil {
			snap.HasVideo = true
			snap.VideoQuality = c.streams.BestVideo.QualityLabel
		}
	}
	return snap
}
