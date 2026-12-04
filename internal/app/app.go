package app

import (
	"bytes"
	"context"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	qrcode "github.com/skip2/go-qrcode"
	_ "golang.org/x/image/webp"

	"mybilibili/internal/bilibili"
	"mybilibili/internal/cache"
	"mybilibili/internal/dashhls"
	"mybilibili/internal/library"
	"mybilibili/internal/lyrics"
	"mybilibili/internal/player"
	"mybilibili/internal/webdav"
)

// PageID 标识侧边栏与主内容区的当前视图。
type PageID string

const (
	PageDiscover    PageID = "discover"
	PageSearch      PageID = "search"
	PageFavorites   PageID = "favorites"
	PageBiliFolders PageID = "bili_folders"
	PageDownloads   PageID = "downloads"
	PagePlaylist    PageID = "playlist"
	PageHistory     PageID = "history"
	PageVideoDetail PageID = "video_detail"
	PageSettings    PageID = "settings"
)

type cachedCover struct {
	bmp    *ui.Bitmap
	accent ui.Color
	raw    []byte
}

// App 持有 MyBilibili 桌面端全部运行时状态与 UI 视图构建入口。
type App struct {
	bili     *bilibili.Client
	hls      *dashhls.Server
	cacheMgr *cache.Manager
	player   *player.Controller
	store    *library.Store
	lyrics   *lyrics.Fetcher
	desk     *deskLyrics

	winMu      sync.RWMutex
	win        *mygo.Window
	isHeadless bool

	// 页面导航与交互状态（主线程 UI 读取/修改）
	page             PageID
	prevPage         PageID
	selectedPlaylist string
	nowPlayingOpen   bool
	nowPlayingTab    int // 0 歌词, 1 待播队列
	queueDrawerOpen  bool
	volumeOpen       bool
	audioQualityOpen bool
	npQualityOpen    bool
	accountMenuOpen  bool
	mvLyricsVisible  bool
	searchInput      string
	directLinkInput  string
	newPlaylistName  string
	addToPlModalOpen bool
	addToPlTrack     *bilibili.Track
	darkMode         bool
	themePref        string // "dark" | "light" | "system"
	deskCfg          library.DeskSettings
	toastMsg         string
	toastUntil       time.Time

	// WebDAV 多端同步表单与运行状态
	webdavEndpoint  string
	webdavUsername  string
	webdavPassword  string
	webdavRemoteDir string
	webdavAutoSync  bool
	webdavBusy      bool
	webdavStatus    string
	webdavStatusErr bool
	autoSyncMu      sync.Mutex
	autoSyncTimer   *time.Timer

	// MySpotify 风格进度条、歌词自动居中滚动与视频控件自动隐藏状态
	barScrub          scrubState
	npScrub           scrubState
	lyricScroll       ui.ScrollState
	lastScrolledKey   string
	lastScrolledLine  int
	mvLastPointerMove time.Time

	// 异步数据状态（由 dataMu 保护）
	dataMu           sync.RWMutex
	discoverTracks   []bilibili.Track
	discoverLoading  bool
	discoverErr      string
	searchResults    []bilibili.Track
	searchSeq        uint64
	searchLoading    bool
	searchErr        string
	detail           *bilibili.VideoDetail
	detailLoading    bool
	detailErr        string
	user             *bilibili.UserInfo
	biliFolders      []bilibili.Folder
	biliCollected    []bilibili.Folder
	biliFolderTab    int // 0 收藏夹, 1 订阅合集, 2 稍后再看
	activeFolderID   int64
	activeFolderName string
	activeFolderList []bilibili.Track
	activeFolderMore bool
	activeFolderPage int
	activeFolderLoad bool
	toViewTracks     []bilibili.Track
	downloading      map[string]int // trackKey -> 进度 0..100

	// 扫码登录弹窗状态
	loginModalOpen bool
	loginQRBmp     *ui.Bitmap
	loginStatus    string
	loginCancel    context.CancelFunc

	// 歌词与手动搜词弹窗状态
	lyricTrackKey    string
	lyricDoc         *lyrics.Document
	lyricLoading     bool
	lyricOffset      float64
	lyricModalOpen   bool
	lyricSearchInput string
	lyricCandidates  []lyrics.Candidate
	lyricSearching   bool

	// 封面位图缓存（使用 B 站缩略图参数限制内存占用）
	coverMu      sync.RWMutex
	covers       map[string]*cachedCover
	coverLoading map[string]bool
	coverOrder   []string
}

// Options 控制应用初始化方式（支持无头测试传入独立路径与禁用系统媒体控制）。
type Options struct {
	StatePath       string
	CacheDir        string
	Headless        bool
	SkipAutoRefresh bool
}

// New 创建并初始化 MyBilibili 应用实例。
func New(opts Options) (*App, error) {
	store, err := library.Open(opts.StatePath)
	if err != nil {
		return nil, err
	}

	cacheMgr, err := cache.Open(opts.CacheDir, store.CacheMaxMB()<<20)
	if err != nil {
		return nil, err
	}

	bili := bilibili.NewClient()
	bili.SetSession(store.Session())

	var hlsSrv *dashhls.Server
	if !opts.Headless {
		hlsSrv, err = dashhls.NewServer(bili.HTTPClient())
		if err != nil {
			return nil, err
		}
	}

	sysMedia := player.NewDesktopSystemMedia(!opts.Headless)
	ctrl := player.NewController(bili, hlsSrv, player.NewDesktopAudioBackend(), player.DesktopVideoOpener{}, sysMedia)
	ctrl.SetCacheManager(cacheMgr)
	ctrl.SetVolume(store.Volume())
	ctrl.SetPreferredAudioQuality(store.AudioQualityPref())

	themePref := store.ThemeMode()
	dark := themePref != "light"
	wdCfg := store.WebDAVConfig()

	a := &App{
		bili:              bili,
		hls:               hlsSrv,
		cacheMgr:          cacheMgr,
		player:            ctrl,
		store:             store,
		lyrics:            lyrics.NewFetcher(bili),
		isHeadless:        opts.Headless,
		page:              PageDiscover,
		darkMode:          dark,
		themePref:         themePref,
		mvLyricsVisible:   store.MVLyricsVisible(),
		deskCfg:           store.DeskSettings(),
		webdavEndpoint:    wdCfg.Endpoint,
		webdavUsername:    wdCfg.Username,
		webdavPassword:    wdCfg.Password,
		webdavRemoteDir:   wdCfg.RemoteDir,
		webdavAutoSync:    wdCfg.AutoSync,
		lastScrolledLine:  -2,
		mvLastPointerMove: time.Now(),
		downloading:       make(map[string]int),
		covers:            make(map[string]*cachedCover),
		coverLoading:      make(map[string]bool),
	}

	store.SetOnLibraryChange(a.scheduleAutoSync)
	ctrl.SetCallbacks(a.invalidate, a.onTrackStarted)

	if !opts.SkipAutoRefresh {
		go a.bootstrapAsync()
	}
	return a, nil
}

// AttachWindow 绑定主窗口实例并初始化桌面悬浮歌词窗口。
func (a *App) AttachWindow(w *mygo.Window) {
	a.winMu.Lock()
	a.win = w
	a.winMu.Unlock()
	if !a.isHeadless {
		a.player.BindSystemMedia()
		a.desk = newDeskLyrics(a)
	}
}

// Close 释放播放器、桌面悬浮歌词、自动同步定时器和本地代理资源。
func (a *App) Close() {
	a.autoSyncMu.Lock()
	if a.autoSyncTimer != nil {
		a.autoSyncTimer.Stop()
		a.autoSyncTimer = nil
	}
	a.autoSyncMu.Unlock()
	if a.loginCancel != nil {
		a.loginCancel()
	}
	if a.desk != nil {
		a.desk.Close()
	}
	if a.player != nil {
		a.player.Close()
	}
	if a.hls != nil {
		_ = a.hls.Close()
	}
}

func (a *App) invalidate() {
	a.winMu.RLock()
	w := a.win
	a.winMu.RUnlock()
	if w != nil {
		w.Update(func() {})
	}
	if a.desk != nil {
		a.desk.Invalidate()
	}
}

func (a *App) showToast(msg string) {
	a.toastMsg = msg
	a.toastUntil = time.Now().Add(2500 * time.Millisecond)
	a.invalidate()
}

// SetDeskEnabled 开启或关闭桌面悬浮歌词窗。
func (a *App) SetDeskEnabled(on bool) {
	if on && !deskSupported {
		a.showToast("当前系统暂不支持桌面悬浮歌词穿透")
		return
	}
	a.deskCfg.Enabled = on
	_ = a.store.SaveDeskSettings(a.deskCfg)
	if a.desk != nil {
		a.desk.setEnabled(on)
	}
	a.invalidate()
}

// SetDeskLocked 切换桌面悬浮歌词的锁定穿透状态。
func (a *App) SetDeskLocked(locked bool) {
	a.deskCfg.Locked = locked
	_ = a.store.SaveDeskSettings(a.deskCfg)
	if a.desk != nil {
		a.desk.updatePointerState()
		a.desk.Invalidate()
	}
	a.invalidate()
}

// SetDeskFontSize 设置桌面悬浮歌词字号。
func (a *App) SetDeskFontSize(sz float32) {
	if sz < 18 {
		sz = 18
	}
	if sz > 44 {
		sz = 44
	}
	a.deskCfg.FontSize = sz
	_ = a.store.SaveDeskSettings(a.deskCfg)
	a.invalidate()
}

// SetDeskShowTrans 切换桌面悬浮歌词第二行是否优先显示翻译。
func (a *App) SetDeskShowTrans(show bool) {
	a.deskCfg.ShowTrans = show
	_ = a.store.SaveDeskSettings(a.deskCfg)
	a.invalidate()
}

// SetCacheMaxMB 调整临时缓存空间上限（自动触发 LRU 清理）。
func (a *App) SetCacheMaxMB(mb int64) {
	_ = a.store.SetCacheMaxMB(mb)
	if a.cacheMgr != nil {
		a.cacheMgr.SetMaxBytes(mb << 20)
	}
	a.showToast(fmt.Sprintf("临时缓存上限已设为 %s", formatBytes(mb<<20)))
}

// ClearTempCache 清空临时缓存（不删除已手动下载的离线曲目）。
func (a *App) ClearTempCache() {
	if a.cacheMgr != nil {
		_ = a.cacheMgr.ClearTemp()
	}
	a.showToast("已清空临时音频缓存（已下载离线歌曲已保留）")
}

func (a *App) currentWebDAVConfig() library.WebDAVConfig {
	cfg := library.WebDAVConfig{
		Endpoint:  strings.TrimSpace(a.webdavEndpoint),
		Username:  strings.TrimSpace(a.webdavUsername),
		Password:  a.webdavPassword,
		RemoteDir: strings.TrimSpace(a.webdavRemoteDir),
		AutoSync:  a.webdavAutoSync,
	}
	cfg.Enabled = cfg.Configured()
	cfg.RemoteDir = cfg.NormalizedRemoteDir()
	return cfg
}

// SaveWebDAVSettings 保存当前界面填写的 WebDAV 服务器配置。
func (a *App) SaveWebDAVSettings() {
	cfg := a.currentWebDAVConfig()
	a.webdavEndpoint = cfg.Endpoint
	a.webdavUsername = cfg.Username
	a.webdavRemoteDir = cfg.RemoteDir
	if err := a.store.SaveWebDAVConfig(cfg); err != nil {
		a.showToast("保存 WebDAV 配置失败：" + err.Error())
		return
	}
	a.showToast("WebDAV 配置已保存")
}

// ToggleWebDAVAutoSync 开关多端自动同步并持久化配置。
func (a *App) ToggleWebDAVAutoSync() {
	a.webdavAutoSync = !a.webdavAutoSync
	cfg := a.currentWebDAVConfig()
	_ = a.store.SaveWebDAVConfig(cfg)
	if a.webdavAutoSync {
		a.showToast("已开启 WebDAV 自动同步")
	} else {
		a.showToast("已关闭 WebDAV 自动同步")
	}
}

// TestWebDAVConnection 测试当前配置的 WebDAV 连通性与账号权限。
func (a *App) TestWebDAVConnection() {
	cfg := a.currentWebDAVConfig()
	a.webdavEndpoint = cfg.Endpoint
	a.webdavUsername = cfg.Username
	a.webdavRemoteDir = cfg.RemoteDir
	_ = a.store.SaveWebDAVConfig(cfg)

	a.dataMu.Lock()
	if a.webdavBusy {
		a.dataMu.Unlock()
		return
	}
	a.webdavBusy = true
	a.webdavStatus = "正在测试 WebDAV 连接…"
	a.webdavStatusErr = false
	a.dataMu.Unlock()
	a.invalidate()

	go func() {
		client, err := webdav.NewClient(cfg)
		if err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			err = client.TestConnection(ctx)
			cancel()
		}
		a.dataMu.Lock()
		a.webdavBusy = false
		if err != nil {
			a.webdavStatus = err.Error()
			a.webdavStatusErr = true
		} else {
			a.webdavStatus = "连接测试成功，可以正常同步"
			a.webdavStatusErr = false
		}
		msg := a.webdavStatus
		a.dataMu.Unlock()
		a.showToast(msg)
	}()
}

// RunWebDAVSync 执行 WebDAV 同步操作（mode: "sync" 双向合并 | "push" 上传覆盖 | "pull" 云端恢复）。
func (a *App) RunWebDAVSync(mode string, quiet bool) {
	var cfg library.WebDAVConfig
	if quiet {
		cfg = a.store.WebDAVConfig()
		if !cfg.Configured() {
			return
		}
	} else {
		cfg = a.currentWebDAVConfig()
		a.webdavEndpoint = cfg.Endpoint
		a.webdavUsername = cfg.Username
		a.webdavRemoteDir = cfg.RemoteDir
		_ = a.store.SaveWebDAVConfig(cfg)
	}

	actionLabel := "双向同步"
	switch mode {
	case "push":
		actionLabel = "上传覆盖云端"
	case "pull":
		actionLabel = "从云端恢复"
	}

	a.dataMu.Lock()
	if a.webdavBusy {
		a.dataMu.Unlock()
		return
	}
	a.webdavBusy = true
	a.webdavStatus = "正在执行" + actionLabel + "…"
	a.webdavStatusErr = false
	a.dataMu.Unlock()
	a.invalidate()

	go func() {
		client, err := webdav.NewClient(cfg)
		var res webdav.SyncResult
		if err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			switch mode {
			case "push":
				res, err = client.Push(ctx, a.store)
			case "pull":
				res, err = client.Pull(ctx, a.store)
			default:
				res, err = client.Sync(ctx, a.store)
			}
			cancel()
		}

		a.dataMu.Lock()
		a.webdavBusy = false
		if err != nil {
			a.webdavStatus = err.Error()
			a.webdavStatusErr = true
		} else {
			a.webdavStatus = res.Summary(actionLabel)
			a.webdavStatusErr = false
		}
		msg := a.webdavStatus
		a.dataMu.Unlock()

		if quiet {
			a.invalidate()
		} else {
			a.showToast(msg)
		}
	}()
}

func (a *App) scheduleAutoSync() {
	if a.isHeadless {
		return
	}
	cfg := a.store.WebDAVConfig()
	if !cfg.Configured() || !cfg.AutoSync {
		return
	}
	a.autoSyncMu.Lock()
	if a.autoSyncTimer != nil {
		a.autoSyncTimer.Stop()
	}
	a.autoSyncTimer = time.AfterFunc(5*time.Second, func() {
		a.RunWebDAVSync("sync", true)
	})
	a.autoSyncMu.Unlock()
}

// SetAudioQualityPref 保存默认偏好音质并立即同步给播放器。
func (a *App) SetAudioQualityPref(id int) {
	_ = a.store.SetAudioQualityPref(id)
	a.player.SetPreferredAudioQuality(id)
	a.showToast("默认音质已设为：" + audioPrefLabel(id))
}

// SelectTrackAudioQuality 实时切换当前播放曲目的音质档位。
func (a *App) SelectTrackAudioQuality(opt player.AudioQualityOption) {
	a.audioQualityOpen = false
	a.npQualityOpen = false
	a.player.SelectAudioQuality(opt.ID)
	a.showToast("正在切换到 " + opt.Label)
}

// SetMVLyricsVisible 切换原视频（MV）界面是否显示叠加歌词，并持久化保存。
func (a *App) SetMVLyricsVisible(on bool) {
	a.mvLyricsVisible = on
	_ = a.store.SetMVLyricsVisible(on)
	a.invalidate()
}

func audioPrefLabel(id int) string {
	switch id {
	case bilibili.AudioQualityHiRes:
		return "Hi-Res 无损"
	case bilibili.AudioQuality192K:
		return "192K 高品质"
	case bilibili.AudioQuality132K:
		return "132K 标准"
	case bilibili.AudioQuality64K:
		return "64K 流畅"
	default:
		return "自动最高"
	}
}

// DownloadTrack 将指定曲目的最佳纯音频流完整下载到固定离线区（永不被自动清理）。
func (a *App) DownloadTrack(track bilibili.Track) {
	if a.cacheMgr == nil {
		return
	}
	key := track.Key()
	if a.cacheMgr.IsPinned(key) {
		a.showToast("该曲目已离线下载")
		return
	}
	a.dataMu.Lock()
	if _, busy := a.downloading[key]; busy {
		a.dataMu.Unlock()
		return
	}
	a.downloading[key] = 1
	a.dataMu.Unlock()
	a.showToast("开始离线下载：" + track.DisplayTitle())

	go func() {
		defer func() {
			a.dataMu.Lock()
			delete(a.downloading, key)
			a.dataMu.Unlock()
			a.invalidate()
		}()

		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()

		if track.CID <= 0 {
			detail, err := a.bili.VideoDetail(ctx, track.BVID)
			if err != nil {
				a.showToast("离线下载失败：无法获取视频信息")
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
		}

		streams, err := a.bili.PlayURL(ctx, track.BVID, track.CID)
		var chosenAudio *bilibili.AudioStream
		if err == nil && streams != nil {
			chosenAudio = streams.SelectAudio(a.store.AudioQualityPref())
		}
		if err != nil || chosenAudio == nil {
			a.showToast("离线下载失败：无法获取音频流")
			return
		}

		lastPct := 0
		_, err = a.cacheMgr.DownloadPinned(ctx, a.bili.HTTPClient(), track, *chosenAudio, func(done, total int64) {
			if total <= 0 {
				return
			}
			pct := int(done * 100 / total)
			if pct >= lastPct+5 || pct == 100 {
				lastPct = pct
				a.dataMu.Lock()
				a.downloading[key] = pct
				a.dataMu.Unlock()
				a.invalidate()
			}
		})
		if err != nil {
			a.showToast("离线下载失败：" + err.Error())
			return
		}
		a.showToast("离线下载完成：" + track.DisplayTitle())
	}()
}

func (a *App) downloadPct(trackKey string) (int, bool) {
	a.dataMu.RLock()
	pct, ok := a.downloading[trackKey]
	a.dataMu.RUnlock()
	return pct, ok
}

func (a *App) bootstrapAsync() {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	_ = a.bili.EnsureGuestIdentity(ctx)
	_ = a.store.SaveSession(a.bili.Session())

	go a.LoadDiscover()
	if a.bili.Session().LoggedIn() {
		go a.RefreshAccount()
	}
	if wd := a.store.WebDAVConfig(); wd.Configured() && wd.AutoSync {
		go a.RunWebDAVSync("sync", true)
	}
}

// LoadDiscover 加载发现页的 B 站音乐区热门内容。
func (a *App) LoadDiscover() {
	a.dataMu.Lock()
	if a.discoverLoading {
		a.dataMu.Unlock()
		return
	}
	a.discoverLoading = true
	a.discoverErr = ""
	a.dataMu.Unlock()
	a.invalidate()

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	tracks, err := a.bili.MusicRanking(ctx)

	a.dataMu.Lock()
	a.discoverLoading = false
	if err != nil {
		a.discoverErr = fmt.Sprintf("加载音乐推荐失败：%v", err)
	} else {
		a.discoverTracks = tracks
	}
	a.dataMu.Unlock()
	a.invalidate()
}

// RunSearch 执行 B 站搜索。
func (a *App) RunSearch(keyword string) {
	keyword = strings.TrimSpace(keyword)
	if keyword == "" {
		return
	}
	if bv := bilibili.ExtractBVID(keyword); bv != "" {
		a.OpenVideoDetail(bv)
		return
	}

	a.searchInput = keyword
	a.page = PageSearch
	a.dataMu.Lock()
	a.searchSeq++
	seq := a.searchSeq
	a.searchLoading = true
	a.searchErr = ""
	a.dataMu.Unlock()
	a.invalidate()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		tracks, err := a.bili.SearchVideos(ctx, keyword, 1)
		a.dataMu.Lock()
		if a.searchSeq != seq {
			a.dataMu.Unlock()
			return
		}
		a.searchLoading = false
		if err != nil {
			a.searchErr = fmt.Sprintf("搜索失败：%v", err)
		} else {
			a.searchResults = tracks
		}
		a.dataMu.Unlock()
		a.invalidate()

		if err == nil && len(tracks) > 0 {
			a.enrichSearchPageCounts(seq, tracks)
		}
	}()
}

// shouldProbeMultiP 判断搜索结果中的条目是否可能是多 P 合集长视频，需要后台查询精确分 P 数。
func shouldProbeMultiP(tr bilibili.Track) bool {
	if tr.BVID == "" || tr.TotalPages > 0 {
		return false
	}
	if tr.Duration >= 8*60 {
		return true
	}
	t := strings.ToLower(tr.Title)
	for _, hint := range []string{"分p", "分集", "合集", "歌单", "专辑", "连播", "盘点", "精选"} {
		if strings.Contains(t, hint) {
			return true
		}
	}
	return false
}

// enrichSearchPageCounts 并发补齐搜索结果中长视频/疑似合集的精确分 P 数，使搜索页与收藏夹一样显示 100P/200P 展开按钮。
func (a *App) enrichSearchPageCounts(seq uint64, tracks []bilibili.Track) {
	type job struct {
		idx  int
		bvid string
	}
	jobs := make([]job, 0, len(tracks))
	for i, tr := range tracks {
		if shouldProbeMultiP(tr) {
			jobs = append(jobs, job{idx: i, bvid: tr.BVID})
		}
	}
	if len(jobs) == 0 {
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	ch := make(chan job, len(jobs))
	for _, j := range jobs {
		ch <- j
	}
	close(ch)

	workers := min(4, len(jobs))
	var wg sync.WaitGroup
	wg.Add(workers)
	for range workers {
		go func() {
			defer wg.Done()
			for j := range ch {
				a.dataMu.RLock()
				stale := a.searchSeq != seq
				a.dataMu.RUnlock()
				if stale || ctx.Err() != nil {
					return
				}
				n, err := a.bili.PageCount(ctx, j.bvid)
				if err != nil || n <= 0 {
					continue
				}
				a.dataMu.Lock()
				if a.searchSeq == seq && j.idx < len(a.searchResults) && a.searchResults[j.idx].BVID == j.bvid {
					a.searchResults[j.idx].TotalPages = n
				}
				a.dataMu.Unlock()
				a.invalidate()
			}
		}()
	}
	wg.Wait()
}

// OpenVideoDetail 打开视频多 P / 合集详情页。
func (a *App) OpenVideoDetail(bvidOrURL string) {
	bv := bilibili.ExtractBVID(bvidOrURL)
	if bv == "" {
		a.showToast("未识别到有效的 B 站 BV 号或视频链接")
		return
	}
	if a.page != PageVideoDetail {
		a.prevPage = a.page
	}
	a.page = PageVideoDetail
	a.dataMu.Lock()
	a.detailLoading = true
	a.detailErr = ""
	a.detail = nil
	a.dataMu.Unlock()
	a.invalidate()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		d, err := a.bili.VideoDetail(ctx, bv)
		a.dataMu.Lock()
		a.detailLoading = false
		if err != nil {
			a.detailErr = fmt.Sprintf("解析视频失败：%v", err)
		} else {
			a.detail = &d
		}
		a.dataMu.Unlock()
		a.invalidate()
	}()
}

// RefreshAccount 拉取当前登录用户信息、个人收藏夹、订阅合集与稍后再看。
func (a *App) RefreshAccount() {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	info, err := a.bili.FetchUserInfo(ctx)
	if err != nil {
		a.dataMu.Lock()
		a.user = nil
		a.dataMu.Unlock()
		a.invalidate()
		return
	}
	folders, _ := a.bili.UserFolders(ctx, info.MID)
	collected, _ := a.bili.CollectedFolders(ctx, info.MID)
	toView, _ := a.bili.ToView(ctx)

	a.dataMu.Lock()
	a.user = &info
	a.biliFolders = folders
	a.biliCollected = collected
	a.toViewTracks = toView
	firstID := int64(0)
	firstName := ""
	if len(folders) > 0 && a.activeFolderID == 0 {
		firstID = folders[0].ID
		firstName = folders[0].Title
	}
	a.dataMu.Unlock()
	a.invalidate()

	if firstID > 0 {
		a.LoadBiliFolder(firstID, firstName, false, true)
	}
}

// LoadBiliFolder 加载某个 B 站收藏夹或订阅合集的曲目列表（按 has_more 支持加载更多）。
func (a *App) LoadBiliFolder(id int64, name string, isSeason bool, reset bool) {
	a.dataMu.Lock()
	if a.activeFolderLoad {
		a.dataMu.Unlock()
		return
	}
	page := a.activeFolderPage + 1
	if reset {
		page = 1
		a.activeFolderID = id
		a.activeFolderName = name
		a.activeFolderList = nil
		a.activeFolderMore = false
	}
	a.activeFolderLoad = true
	a.dataMu.Unlock()
	a.invalidate()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if isSeason {
			tracks, err := a.bili.SeasonResources(ctx, id)
			a.dataMu.Lock()
			a.activeFolderLoad = false
			if err == nil && a.activeFolderID == id {
				a.activeFolderList = tracks
				a.activeFolderMore = false
			}
			a.dataMu.Unlock()
			a.invalidate()
			return
		}
		res, err := a.bili.FolderResources(ctx, id, page)
		a.dataMu.Lock()
		a.activeFolderLoad = false
		if err == nil && a.activeFolderID == id {
			a.activeFolderList = append(a.activeFolderList, res.Tracks...)
			a.activeFolderMore = res.HasMore
			a.activeFolderPage = page
		}
		a.dataMu.Unlock()
		a.invalidate()
	}()
}

// OpenLoginModal 打开 B 站扫码登录弹窗并启动二维码生成与轮询。
func (a *App) OpenLoginModal() {
	if a.loginCancel != nil {
		a.loginCancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.loginCancel = cancel
	a.loginModalOpen = true
	a.dataMu.Lock()
	a.loginQRBmp = nil
	a.loginStatus = "正在生成登录二维码…"
	a.dataMu.Unlock()
	a.invalidate()

	go func() {
		defer cancel()
		qrSess, err := a.bili.CreateQRCode(ctx)
		if err != nil {
			a.dataMu.Lock()
			a.loginStatus = fmt.Sprintf("二维码生成失败：%v", err)
			a.dataMu.Unlock()
			a.invalidate()
			return
		}
		pngBytes, err := qrcode.Encode(qrSess.URL, qrcode.Medium, 240)
		if err != nil {
			a.dataMu.Lock()
			a.loginStatus = fmt.Sprintf("二维码渲染失败：%v", err)
			a.dataMu.Unlock()
			a.invalidate()
			return
		}
		img, _, err := image.Decode(bytes.NewReader(pngBytes))
		if err != nil {
			return
		}
		bmp := ui.NewBitmap(img)
		a.dataMu.Lock()
		a.loginQRBmp = bmp
		a.loginStatus = "请打开手机 B 站客户端扫描二维码"
		a.dataMu.Unlock()
		a.invalidate()

		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				res, err := a.bili.PollQRCode(ctx, qrSess.QRCodeKey)
				if err != nil {
					continue
				}
				switch res.Status {
				case bilibili.QRCodeConfirmed:
					_ = a.store.SaveSession(res.Session)
					a.dataMu.Lock()
					a.loginStatus = "登录成功！"
					a.loginModalOpen = false
					a.dataMu.Unlock()
					a.invalidate()
					go a.RefreshAccount()
					return
				case bilibili.QRCodeExpired:
					a.dataMu.Lock()
					a.loginStatus = "二维码已过期，请点击下方刷新"
					a.dataMu.Unlock()
					a.invalidate()
					return
				default:
					a.dataMu.Lock()
					a.loginStatus = res.Message
					a.dataMu.Unlock()
					a.invalidate()
				}
			}
		}
	}()
}

// CloseLoginModal 关闭登录弹窗并停止轮询。
func (a *App) CloseLoginModal() {
	if a.loginCancel != nil {
		a.loginCancel()
		a.loginCancel = nil
	}
	a.loginModalOpen = false
	a.invalidate()
}

// Logout 退出登录并清空本地保存的登录态（保留游客指纹）。
func (a *App) Logout() {
	a.bili.ClearLogin()
	_ = a.store.SaveSession(a.bili.Session())
	a.dataMu.Lock()
	a.user = nil
	a.biliFolders = nil
	a.biliCollected = nil
	a.activeFolderList = nil
	a.toViewTracks = nil
	a.dataMu.Unlock()
	a.showToast("已退出 B 站账号")
}

func (a *App) onTrackStarted(track bilibili.Track) {
	_ = a.store.RecordHistory(track)
	a.loadLyricsForTrack(track)
	if track.CoverURL != "" {
		a.ensureCover(track.CoverURL, track.Key())
	}
}

func (a *App) loadLyricsForTrack(track bilibili.Track) {
	key := track.Key()
	offset := a.store.LyricOffset(key)

	a.dataMu.Lock()
	a.lyricTrackKey = key
	a.lyricLoading = true
	a.lyricDoc = nil
	a.lyricOffset = offset
	a.dataMu.Unlock()
	a.invalidate()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		doc, _ := a.lyrics.FetchForTrack(ctx, track, a.store.CustomNoiseWords())
		a.dataMu.Lock()
		if a.lyricTrackKey == key {
			a.lyricLoading = false
			a.lyricDoc = doc
		}
		a.dataMu.Unlock()
		a.invalidate()
	}()
}

// AdjustLyricOffset 以 0.5 秒步进微调当前单曲的歌词时间轴并落盘记住。
func (a *App) AdjustLyricOffset(delta float64) {
	snap := a.player.Snapshot()
	if snap.Track == nil {
		return
	}
	key := snap.Track.Key()
	a.dataMu.Lock()
	a.lyricOffset += delta
	off := a.lyricOffset
	a.dataMu.Unlock()
	_ = a.store.SetLyricOffset(key, off)
	a.showToast(fmt.Sprintf("歌词偏移已调整为 %+.1f 秒", off))
}

// SwitchToBilibiliSubtitle 一键将当前歌词切换回 B 站原视频自带字幕。
func (a *App) SwitchToBilibiliSubtitle() {
	snap := a.player.Snapshot()
	if snap.Track == nil {
		return
	}
	track := *snap.Track
	key := track.Key()
	a.dataMu.Lock()
	a.lyricLoading = true
	a.dataMu.Unlock()
	a.invalidate()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		doc, err := a.lyrics.FetchBilibiliSubtitle(ctx, track.BVID, track.CID)
		a.dataMu.Lock()
		if a.lyricTrackKey == key {
			a.lyricLoading = false
			if err == nil && doc != nil && len(doc.Lines) > 0 {
				a.lyricDoc = doc
			} else {
				a.toastMsg = "该视频没有可用的 B 站自带字幕"
				a.toastUntil = time.Now().Add(2500 * time.Millisecond)
			}
		}
		a.dataMu.Unlock()
		a.invalidate()
	}()
}

// SearchLyricCandidates 手动搜索替换歌词。
func (a *App) SearchLyricCandidates(keyword string) {
	keyword = strings.TrimSpace(keyword)
	if keyword == "" {
		return
	}
	a.dataMu.Lock()
	a.lyricSearching = true
	a.lyricCandidates = nil
	a.dataMu.Unlock()
	a.invalidate()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		cands, _ := a.lyrics.SearchCandidates(ctx, keyword)
		a.dataMu.Lock()
		a.lyricSearching = false
		a.lyricCandidates = cands
		a.dataMu.Unlock()
		a.invalidate()
	}()
}

// ApplyLyricCandidate 应用用户手动选择的歌词候选。
func (a *App) ApplyLyricCandidate(cand lyrics.Candidate) {
	a.lyricModalOpen = false
	a.dataMu.Lock()
	key := a.lyricTrackKey
	a.lyricLoading = true
	a.dataMu.Unlock()
	a.invalidate()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		doc, err := a.lyrics.LoadCandidate(ctx, cand)
		a.dataMu.Lock()
		if a.lyricTrackKey == key {
			a.lyricLoading = false
			if err == nil && doc != nil {
				a.lyricDoc = doc
			}
		}
		a.dataMu.Unlock()
		a.invalidate()
	}()
}

func (a *App) getCover(rawURL string) (*ui.Bitmap, ui.Color) {
	if rawURL == "" {
		return nil, ui.Hex("#2a2a30")
	}
	a.coverMu.RLock()
	if item, ok := a.covers[rawURL]; ok {
		a.coverMu.RUnlock()
		return item.bmp, item.accent
	}
	loading := a.coverLoading[rawURL]
	a.coverMu.RUnlock()

	if !loading && !a.isHeadless {
		a.ensureCover(rawURL, "")
	}
	return nil, ui.Hex("#2a2a30")
}

func (a *App) ensureCover(rawURL string, artworkTrackKey string) {
	if rawURL == "" {
		return
	}
	a.coverMu.Lock()
	if item, ok := a.covers[rawURL]; ok {
		raw := item.raw
		a.coverMu.Unlock()
		if artworkTrackKey != "" && len(raw) > 0 {
			a.player.SetArtwork(artworkTrackKey, raw)
		}
		return
	}
	if a.coverLoading[rawURL] {
		a.coverMu.Unlock()
		return
	}
	a.coverLoading[rawURL] = true
	a.coverMu.Unlock()

	go func() {
		defer func() {
			a.coverMu.Lock()
			delete(a.coverLoading, rawURL)
			a.coverMu.Unlock()
		}()

		fetchURL := rawURL
		if strings.Contains(fetchURL, "hdslb.com") && !strings.Contains(fetchURL, "@") {
			fetchURL += "@400w_250h_1c.jpg"
		}
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, fetchURL, nil)
		if err != nil {
			return
		}
		req.Header.Set("User-Agent", bilibili.DefaultUserAgent)
		req.Header.Set("Referer", bilibili.DefaultReferer)
		resp, err := a.bili.HTTPClient().Do(req)
		if err != nil {
			return
		}
		data, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
		resp.Body.Close()
		if err != nil || resp.StatusCode != http.StatusOK {
			return
		}
		img, _, err := image.Decode(bytes.NewReader(data))
		if err != nil {
			return
		}
		accent := extractAccentColor(img)
		bmp := ui.NewBitmap(img)

		a.coverMu.Lock()
		if len(a.coverOrder) >= 120 {
			evict := a.coverOrder[0]
			a.coverOrder = a.coverOrder[1:]
			delete(a.covers, evict)
		}
		a.covers[rawURL] = &cachedCover{bmp: bmp, accent: accent, raw: data}
		a.coverOrder = append(a.coverOrder, rawURL)
		a.coverMu.Unlock()

		if artworkTrackKey != "" {
			a.player.SetArtwork(artworkTrackKey, data)
		}
		a.invalidate()
	}()
}

func extractAccentColor(img image.Image) ui.Color {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return ui.Hex("#36253a")
	}
	var rSum, gSum, bSum, count uint64
	stepX := max(1, w/16)
	stepY := max(1, h/16)
	for y := b.Min.Y; y < b.Max.Y; y += stepY {
		for x := b.Min.X; x < b.Max.X; x += stepX {
			r, g, bl, _ := img.At(x, y).RGBA()
			rSum += uint64(r >> 8)
			gSum += uint64(g >> 8)
			bSum += uint64(bl >> 8)
			count++
		}
	}
	if count == 0 {
		return ui.Hex("#36253a")
	}
	return ui.RGB(uint8(rSum/count), uint8(gSum/count), uint8(bSum/count))
}
