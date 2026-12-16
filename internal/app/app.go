package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	qrcode "github.com/skip2/go-qrcode"
	_ "golang.org/x/image/webp"

	"mybilibili/internal/bilibili"
	"mybilibili/internal/cache"
	"mybilibili/internal/comments"
	"mybilibili/internal/dashhls"
	"mybilibili/internal/library"
	"mybilibili/internal/lyrics"
	"mybilibili/internal/player"
	"mybilibili/internal/updater"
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
	bmp      *ui.Bitmap
	backdrop *ui.Bitmap
	accent   ui.Color
	raw      []byte
}

// App 持有 MyBilibili 桌面端全部运行时状态与 UI 视图构建入口。
type App struct {
	bili     *bilibili.Client
	hls      *dashhls.Server
	cacheMgr *cache.Manager
	player   *player.Controller
	store       *library.Store
	lyrics      *lyrics.Fetcher
	commentsSvc *comments.Service
	desk        *deskLyrics
	// trayPlayer 是迷你播控浮层使用的播放器能力（运行时即 player），便于无头测试注入假实现。
	trayPlayer trayPlayer

	winMu      sync.RWMutex
	win        *mygo.Window
	tray       *trayController // 系统状态栏图标与迷你播控浮层（由 winMu 保护）
	isHeadless bool

	// 页面导航与交互状态（主线程 UI 读取/修改）
	page             PageID
	prevPage         PageID
	selectedPlaylist string
	nowPlayingOpen   bool
	nowPlayingTab    int // 0 歌词, 1 评论, 2 待播队列
	mobileLibTab         int    // 0 喜欢, 1 B站收藏, 2 歌单, 3 离线, 4 历史
	mobileSettingsSub    string // "" 概览 | "appearance" | "playback" | "cache" | "webdav"
	mobileNPLyrics       bool
	mobileNewPlSheetOpen bool
	lastBarStyle         mygo.BarStyle
	discoverRefresh      ui.RefreshState
	// Vaul 风格跟手拖拽抽屉与全屏播放页下拉手势状态
	mobSheetDrag vaulDragState
	mobNPDrag    vaulDragState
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
	// 本地歌单重命名弹窗（桌面端居中弹窗 / 移动端底部抽屉共用）
	renamePlModalOpen    bool
	renamePlID           string
	renamePlInput        string
	renamePlFocus        ui.Handle
	renamePlFocusPending bool
	darkMode         bool
	themePref        string // "dark" | "light" | "system"
	deskCfg          library.DeskSettings
	toastMsg         string
	toastUntil       time.Time
	bgVideoMode      player.VideoMode
	suspended        atomic.Bool

	// WebDAV 多端同步表单与运行状态
	webdavEndpoint  string
	webdavUsername  string
	webdavPassword  string
	webdavRemoteDir string
	webdavAutoSync    bool
	webdavBusy        bool
	webdavPendingSync bool
	webdavStatus      string
	webdavStatusErr   bool
	autoSyncMu      sync.Mutex
	autoSyncTimer   *time.Timer

	// MySpotify 风格进度条、歌词自动居中滚动与视频控件自动隐藏状态
	barScrub          scrubState
	npScrub           scrubState
	trayScrub         scrubState
	traySubPanel      int // 迷你播控浮层展开区：traySubNone / traySubQuality / traySubQueue
	lyricScroll       ui.ScrollState
	lastScrolledKey   string
	lastScrolledLine  int
	mvLastPointerMove time.Time

	// 异步数据状态（由 dataMu 保护）
	dataMu           sync.RWMutex
	discoverTracks   []bilibili.Track
	discoverLoading  bool
	discoverErr      string
	searchResults     []bilibili.Track
	searchKeyword     string
	searchOrder       bilibili.SearchOrder
	searchPage        int
	searchTotal       int
	searchHasMore     bool
	searchLoadingMore bool
	searchSeq         uint64
	searchLoading     bool
	searchErr         string
	pendingUIActions  []func()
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

	// 登录弹窗状态（支持扫码登录与移动端粘贴 Cookie 快捷登录）
	loginModalOpen bool
	loginTab       int // 0 扫码, 1 粘贴 Cookie
	loginQRBmp     *ui.Bitmap
	loginQRURL     string
	loginStatus    string
	cookieStatus   string
	loginCancel    context.CancelFunc
	cookieInput    string
	cookieBusy     bool

	// 歌词与手动搜词弹窗状态
	lyricTrackKey    string
	lyricDoc         *lyrics.Document
	lyricLoading     bool
	lyricOffset      float64
	lyricModalOpen        bool
	lyricModalNetEaseOnly bool
	lyricSearchInput      string
	lyricCandidates       []lyrics.Candidate
	lyricSearching        bool

	// 双源评论界面与异步状态（UI 展开态由主线程读写，异步拉取态由 dataMu 保护）
	commentSheetOpen     bool
	commentExpanded      map[string]bool
	commentFloorOpen     map[string]bool
	commentMobileFloorID string
	commentVisible       bool
	commentTrackKey      string
	commentSource        comments.Source
	commentSourceManual  bool
	commentSort          comments.SortMode
	commentMatchSongID   string
	commentMatchTitle    string
	commentMatchArtist   string
	commentMatchManual   bool
	commentMatchChecked  bool
	commentBiliAID       int64
	commentLoading       bool
	commentLoadingMore   bool
	commentErr           string
	commentTotal         int
	commentHasMore       bool
	commentNextCursor    string
	commentNextPage      int
	commentGuestLimited  bool
	commentItems         []comments.Comment
	commentFloors        map[string]*commentFloorState
	commentSeq           uint64
	commentDebounceTimer *time.Timer

	// 应用内检查更新状态（由 dataMu 保护，支持桌面原生自动更新与 GitHub Releases 双轨）
	updaterSvc           *updater.Service
	updateChecking       bool
	updateInstalling     bool
	updateReadyToRestart bool
	updateProgress       float64
	updateDownloaded     int64
	updateTotal          int64
	updateInfo           *updater.ReleaseInfo
	updateLastChecked    time.Time
	updateStatusText     string
	updateStatusErr      bool
	updateModalOpen      bool
	autoCheckUpdate      bool
	ignoredUpdateVer     string
	updateCancel         context.CancelFunc
	startupUpdateTimer   *time.Timer
	openExternalFn       func(string) error
	relaunchFn           func()

	// 封面位图缓存（使用 B 站缩略图参数限制内存占用，最多 4 并发拉取/解码）
	coverMu      sync.RWMutex
	covers       map[string]*cachedCover
	coverLoading map[string]bool
	coverOrder   []string
	coverSem     chan struct{}

	// 评论头像独立有界 LRU 缓存（最多 80 张缩略图，最多 4 并发拉取，避免撑爆内存）
	avatarMu      sync.RWMutex
	avatars       map[string]*ui.Bitmap
	avatarLoading map[string]bool
	avatarOrder   []string
	avatarSem     chan struct{}
}

// Options 控制应用初始化方式（支持无头测试传入独立路径与禁用系统媒体控制）。
type Options struct {
	StatePath       string
	CacheDir        string
	AppVersion      string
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

	audioEng, videoOp, sysMedia := player.NewPlatformBackends(hlsSrv, !opts.Headless)
	ctrl := player.NewController(bili, hlsSrv, audioEng, videoOp, sysMedia)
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
		trayPlayer:        ctrl,
		store:             store,
		lyrics:            lyrics.NewFetcher(bili),
		commentsSvc:       comments.NewService(bili),
		commentSource:     comments.SourceNetEase,
		commentSort:       comments.SortHot,
		commentExpanded:   make(map[string]bool),
		commentFloorOpen:  make(map[string]bool),
		commentFloors:     make(map[string]*commentFloorState),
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
		updaterSvc:        updater.NewService(opts.AppVersion),
		autoCheckUpdate:   store.AutoCheckUpdate(),
		ignoredUpdateVer:  store.IgnoredUpdateVersion(),
		openExternalFn:    mygo.Shell.OpenExternal,
		relaunchFn:        func() { mygo.App.Relaunch() },
		lastScrolledLine:  -2,
		mvLastPointerMove: time.Now(),
		downloading:       make(map[string]int),
		covers:            make(map[string]*cachedCover),
		coverLoading:      make(map[string]bool),
		coverSem:          make(chan struct{}, 4),
		avatars:           make(map[string]*ui.Bitmap),
		avatarLoading:     make(map[string]bool),
		avatarSem:         make(chan struct{}, 4),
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

// HandleSuspend 在移动端切入后台或锁屏时暂停静音原视频画轨解码，
// 同时保持后台音频（Android MediaSessionService / iOS AVAudioSession）持续播放，降低电量消耗。
func (a *App) HandleSuspend() {
	a.suspended.Store(true)
	if a.player == nil {
		return
	}
	snap := a.player.Snapshot()
	if snap.VideoMode != player.VideoOff {
		a.bgVideoMode = snap.VideoMode
		a.player.SetVideoMode(player.VideoOff)
	}
}

// HandleResume 在移动端回到前台时按需恢复此前打开的原视频画轨。
func (a *App) HandleResume() {
	a.suspended.Store(false)
	if a.player == nil || a.bgVideoMode == player.VideoOff {
		return
	}
	mode := a.bgVideoMode
	a.bgVideoMode = player.VideoOff
	if mode == player.VideoFullScreen {
		mode = player.VideoTheater
	}
	a.player.SetVideoMode(mode)
	a.invalidate()
}

// HandleMemoryWarning 在移动端（尤其 iOS 后台保活期间）收到系统低内存警告时，
// 释放非必要封面与评论头像位图缓存：后台仅保留当前曲目封面以防被 Jetsam 终止，
// 前台额外保留少量近期封面/头像避免下一帧全部可见卡片并发重拉反而推高内存。
func (a *App) HandleMemoryWarning() {
	const foregroundKeepRecent = 12
	inBackground := a.suspended.Load()

	keepCoverURL := ""
	if a.player != nil {
		if snap := a.player.Snapshot(); snap.Track != nil {
			keepCoverURL = snap.Track.CoverURL
		}
	}

	a.coverMu.Lock()
	nextCovers := make(map[string]*cachedCover)
	var nextCoverOrder []string
	addCover := func(u string) {
		if u == "" {
			return
		}
		if _, exists := nextCovers[u]; exists {
			return
		}
		if item, ok := a.covers[u]; ok {
			nextCovers[u] = item
			nextCoverOrder = append(nextCoverOrder, u)
		}
	}
	if !inBackground && len(a.coverOrder) > 0 {
		start := len(a.coverOrder) - foregroundKeepRecent
		if start < 0 {
			start = 0
		}
		for _, u := range a.coverOrder[start:] {
			addCover(u)
		}
	}
	addCover(keepCoverURL)
	a.covers = nextCovers
	a.coverOrder = nextCoverOrder
	a.coverMu.Unlock()

	a.avatarMu.Lock()
	if inBackground || len(a.avatarOrder) == 0 {
		a.avatars = make(map[string]*ui.Bitmap)
		a.avatarOrder = nil
	} else {
		nextAvatars := make(map[string]*ui.Bitmap)
		var nextAvatarOrder []string
		start := len(a.avatarOrder) - foregroundKeepRecent
		if start < 0 {
			start = 0
		}
		for _, u := range a.avatarOrder[start:] {
			if bmp, ok := a.avatars[u]; ok {
				if _, exists := nextAvatars[u]; !exists {
					nextAvatars[u] = bmp
					nextAvatarOrder = append(nextAvatarOrder, u)
				}
			}
		}
		a.avatars = nextAvatars
		a.avatarOrder = nextAvatarOrder
	}
	a.avatarMu.Unlock()
}

// Close 释放状态栏图标与迷你播控浮层、播放器、桌面悬浮歌词、自动同步定时器和本地代理资源。
func (a *App) Close() {
	a.winMu.RLock()
	tray := a.tray
	a.winMu.RUnlock()
	tray.Destroy()

	a.autoSyncMu.Lock()
	if a.autoSyncTimer != nil {
		a.autoSyncTimer.Stop()
		a.autoSyncTimer = nil
	}
	a.autoSyncMu.Unlock()
	a.dataMu.Lock()
	if a.startupUpdateTimer != nil {
		a.startupUpdateTimer.Stop()
		a.startupUpdateTimer = nil
	}
	if a.commentDebounceTimer != nil {
		a.commentDebounceTimer.Stop()
		a.commentDebounceTimer = nil
	}
	updCancel := a.updateCancel
	a.updateCancel = nil
	a.dataMu.Unlock()
	if updCancel != nil {
		updCancel()
	}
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
	tray := a.tray
	a.winMu.RUnlock()
	if w != nil {
		// 借主窗口的主线程刷新顺带同步托盘悬停提示（tray 为空时 sync 直接返回）。
		w.Update(func() { tray.sync() })
	}
	if a.desk != nil {
		a.desk.Invalidate()
	}
	tray.invalidatePanel()
}

func (a *App) showToast(msg string) {
	a.dataMu.Lock()
	a.toastMsg = msg
	a.toastUntil = time.Now().Add(2500 * time.Millisecond)
	a.dataMu.Unlock()
	a.invalidate()
}

// openRenamePlaylist 打开歌单重命名弹窗（移动端为底部抽屉），并预填当前名称。
func (a *App) openRenamePlaylist(pl library.Playlist) {
	a.renamePlID = pl.ID
	a.renamePlInput = pl.Name
	a.renamePlModalOpen = true
	a.renamePlFocusPending = true
}

func (a *App) closeRenamePlaylist() {
	a.renamePlModalOpen = false
	a.renamePlFocusPending = false
}

// submitRenamePlaylist 保存重命名：空名或保存失败时提示错误并保留弹窗，成功后关闭弹窗。
func (a *App) submitRenamePlaylist() bool {
	if _, err := a.store.RenamePlaylist(a.renamePlID, a.renamePlInput); err != nil {
		a.showToast(err.Error())
		a.renamePlFocusPending = true // 焦点回到输入框，方便直接重新输入
		return false
	}
	a.closeRenamePlaylist()
	a.showToast("已重命名歌单")
	return true
}

// renamePlaylistTarget 返回当前正在重命名的歌单；歌单已不存在（如被其他设备同步删除）时返回 false。
func (a *App) renamePlaylistTarget() (library.Playlist, bool) {
	return a.playlistByID(a.renamePlID)
}

func (a *App) playlistByID(id string) (library.Playlist, bool) {
	for _, pl := range a.store.Playlists() {
		if pl.ID == id {
			return pl, true
		}
	}
	return library.Playlist{}, false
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
		// 同步进行期间收到新的双向同步请求时标记补同步，待本轮结束后自动续跑，避免改动被丢弃
		if mode == "" || mode == "sync" {
			a.webdavPendingSync = true
		}
		a.dataMu.Unlock()
		return
	}
	a.webdavBusy = true
	a.webdavPendingSync = false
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
		needFollowUp := a.webdavPendingSync
		a.webdavPendingSync = false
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
		if needFollowUp && err == nil {
			a.RunWebDAVSync("sync", true)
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
	if a.store.AutoCheckUpdate() {
		a.dataMu.Lock()
		a.startupUpdateTimer = time.AfterFunc(4*time.Second, func() {
			a.CheckForUpdates(true)
		})
		a.dataMu.Unlock()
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

type searchOrderOption struct {
	order bilibili.SearchOrder
	label string
}

var searchOrderOptions = []searchOrderOption{
	{order: bilibili.SearchOrderDefault, label: "综合"},
	{order: bilibili.SearchOrderClick, label: "最多播放"},
	{order: bilibili.SearchOrderPubdate, label: "最新发布"},
	{order: bilibili.SearchOrderStow, label: "最多收藏"},
	{order: bilibili.SearchOrderDM, label: "最多弹幕"},
}

func (a *App) runOnUI(fn func()) {
	if fn == nil {
		return
	}
	a.dataMu.Lock()
	a.pendingUIActions = append(a.pendingUIActions, fn)
	a.dataMu.Unlock()
	a.invalidate()
}

func (a *App) drainPendingUIActions() {
	a.dataMu.Lock()
	if len(a.pendingUIActions) == 0 {
		a.dataMu.Unlock()
		return
	}
	actions := a.pendingUIActions
	a.pendingUIActions = nil
	a.dataMu.Unlock()
	for _, fn := range actions {
		fn()
	}
}

// ClearSearchResults 清空当前搜索结果并作废在途搜索请求。
func (a *App) ClearSearchResults() {
	a.searchInput = ""
	a.dataMu.Lock()
	a.searchSeq++
	a.searchKeyword = ""
	a.searchOrder = bilibili.SearchOrderDefault
	a.searchResults = nil
	a.searchPage = 0
	a.searchTotal = 0
	a.searchHasMore = false
	a.searchLoading = false
	a.searchLoadingMore = false
	a.searchErr = ""
	a.dataMu.Unlock()
	a.invalidate()
}

// SetSearchOrder 切换 B 站搜索排序方式并在已有关键词时自动重新拉取第 1 页。
func (a *App) SetSearchOrder(order bilibili.SearchOrder) {
	a.dataMu.Lock()
	changed := a.searchOrder != order
	a.searchOrder = order
	kw := a.searchKeyword
	a.dataMu.Unlock()
	if !changed {
		return
	}
	if kw == "" {
		kw = strings.TrimSpace(a.searchInput)
	}
	if kw != "" && !bilibili.HasResolvableVideoLink(kw) {
		a.runSearchQuery(kw, order, false)
		return
	}
	a.invalidate()
}

// RunSearch 执行 B 站搜索，支持 BV 号、b23.tv 短链与 av 号自动直达视频详情。
func (a *App) RunSearch(keyword string) {
	keyword = strings.TrimSpace(keyword)
	if keyword == "" {
		return
	}
	if bv := bilibili.ExtractBVID(keyword); bv != "" {
		a.OpenVideoDetail(bv)
		return
	}

	a.dataMu.RLock()
	order := a.searchOrder
	a.dataMu.RUnlock()

	if bilibili.HasResolvableVideoLink(keyword) {
		a.searchInput = keyword
		a.page = PageSearch
		a.dataMu.Lock()
		a.searchSeq++
		seq := a.searchSeq
		a.searchKeyword = ""
		a.searchResults = nil
		a.searchPage = 0
		a.searchTotal = 0
		a.searchHasMore = false
		a.searchLoadingMore = false
		a.searchLoading = true
		a.searchErr = ""
		a.dataMu.Unlock()
		a.invalidate()

		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
			defer cancel()
			bv, err := a.bili.ResolveBVID(ctx, keyword)
			a.dataMu.Lock()
			if a.searchSeq != seq {
				a.dataMu.Unlock()
				return
			}
			a.searchLoading = false
			a.dataMu.Unlock()

			if err == nil && bv != "" {
				a.runOnUI(func() {
					a.dataMu.RLock()
					stale := a.searchSeq != seq
					a.dataMu.RUnlock()
					if stale {
						return
					}
					a.OpenVideoDetail(bv)
				})
				return
			}
			// 仅当短链正常落到非视频页面时，清理链接并用残留标题兜底搜索；超时/取消/拦截错误直接透出。
			if errors.Is(err, bilibili.ErrNoVideoID) {
				if fallback := bilibili.CleanShareFallbackKeyword(keyword); fallback != "" {
					a.runOnUI(func() {
						a.dataMu.RLock()
						stale := a.searchSeq != seq
						a.dataMu.RUnlock()
						if stale {
							return
						}
						a.runSearchQuery(fallback, order, true)
					})
					return
				}
			}
			a.dataMu.Lock()
			if a.searchSeq == seq {
				a.searchErr = fmt.Sprintf("链接解析失败：%v", err)
			}
			a.dataMu.Unlock()
			a.invalidate()
		}()
		return
	}

	a.runSearchQuery(keyword, order, true)
}

func (a *App) runSearchQuery(keyword string, order bilibili.SearchOrder, recordHistory bool) {
	keyword = strings.TrimSpace(keyword)
	if keyword == "" {
		return
	}
	if recordHistory {
		_ = a.store.RecordSearchHistory(keyword)
	}

	a.searchInput = keyword
	a.page = PageSearch
	a.dataMu.Lock()
	a.searchSeq++
	seq := a.searchSeq
	a.searchKeyword = keyword
	a.searchOrder = order
	a.searchPage = 0
	a.searchTotal = 0
	a.searchHasMore = false
	a.searchLoadingMore = false
	a.searchLoading = true
	a.searchErr = ""
	a.dataMu.Unlock()
	a.invalidate()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 18*time.Second)
		defer cancel()
		res, err := a.bili.SearchVideosPage(ctx, keyword, 1, order)
		a.dataMu.Lock()
		if a.searchSeq != seq {
			a.dataMu.Unlock()
			return
		}
		a.searchLoading = false
		if err != nil {
			a.searchErr = fmt.Sprintf("搜索失败：%v", err)
		} else {
			a.searchResults = res.Tracks
			a.searchPage = res.Page
			a.searchTotal = res.NumResults
			a.searchHasMore = res.HasMore
		}
		a.dataMu.Unlock()
		a.invalidate()

		if err == nil && len(res.Tracks) > 0 {
			a.enrichSearchPageCounts(seq, 0, res.Tracks)
		}
	}()
}

// LoadMoreSearch 加载当前搜索词的下一页结果并按 BVID 去重追加。
func (a *App) LoadMoreSearch() {
	a.dataMu.Lock()
	if a.searchLoading || a.searchLoadingMore || !a.searchHasMore || a.searchKeyword == "" {
		a.dataMu.Unlock()
		return
	}
	seq := a.searchSeq
	keyword := a.searchKeyword
	order := a.searchOrder
	nextPage := a.searchPage + 1
	if nextPage < 2 {
		nextPage = 2
	}
	a.searchLoadingMore = true
	a.dataMu.Unlock()
	a.invalidate()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 18*time.Second)
		defer cancel()
		res, err := a.bili.SearchVideosPage(ctx, keyword, nextPage, order)
		a.dataMu.Lock()
		if a.searchSeq != seq {
			a.dataMu.Unlock()
			return
		}
		a.searchLoadingMore = false
		if err != nil {
			a.dataMu.Unlock()
			a.showToast(fmt.Sprintf("加载更多失败：%v", err))
			a.invalidate()
			return
		}

		seen := make(map[string]struct{}, len(a.searchResults))
		for _, tr := range a.searchResults {
			seen[tr.BVID] = struct{}{}
		}
		startIdx := len(a.searchResults)
		added := make([]bilibili.Track, 0, len(res.Tracks))
		for _, tr := range res.Tracks {
			if tr.BVID == "" {
				continue
			}
			if _, ok := seen[tr.BVID]; ok {
				continue
			}
			seen[tr.BVID] = struct{}{}
			added = append(added, tr)
		}
		a.searchResults = append(a.searchResults, added...)
		a.searchPage = res.Page
		if res.NumResults > a.searchTotal {
			a.searchTotal = res.NumResults
		}
		a.searchHasMore = res.HasMore && len(added) > 0
		a.dataMu.Unlock()
		a.invalidate()

		if len(added) > 0 {
			a.enrichSearchPageCounts(seq, startIdx, added)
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
func (a *App) enrichSearchPageCounts(seq uint64, startIdx int, tracks []bilibili.Track) {
	type job struct {
		idx  int
		bvid string
	}
	jobs := make([]job, 0, len(tracks))
	for i, tr := range tracks {
		if shouldProbeMultiP(tr) {
			jobs = append(jobs, job{idx: startIdx + i, bvid: tr.BVID})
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
	a.loginQRURL = ""
	a.loginStatus = "正在生成登录二维码…"
	a.cookieStatus = ""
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
		a.loginQRURL = qrSess.URL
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
					if a.commentsSvc != nil {
						a.commentsSvc.InvalidateCache()
					}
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

// LoginWithCookie 使用粘贴的 B 站 Cookie 或 SESSDATA 完成登录校验并保存会话。
func (a *App) LoginWithCookie(raw string) {
	parsed := bilibili.ParseCookieSession(raw)
	if parsed.SESSDATA == "" {
		a.dataMu.Lock()
		a.cookieStatus = "未识别到有效的 SESSDATA，请粘贴完整 Cookie 或 SESSDATA 值"
		a.dataMu.Unlock()
		a.invalidate()
		return
	}
	a.dataMu.Lock()
	if a.cookieBusy {
		a.dataMu.Unlock()
		return
	}
	a.cookieBusy = true
	a.cookieStatus = "正在校验 B 站账号凭据…"
	a.dataMu.Unlock()
	a.invalidate()

	go func() {
		prev := a.bili.Session()
		merged := prev
		merged.SESSDATA = parsed.SESSDATA
		if parsed.BiliJCT != "" {
			merged.BiliJCT = parsed.BiliJCT
		}
		if parsed.DedeUserID != "" {
			merged.DedeUserID = parsed.DedeUserID
		}
		if parsed.DedeUserIDCkMd5 != "" {
			merged.DedeUserIDCkMd5 = parsed.DedeUserIDCkMd5
		}
		a.bili.SetSession(merged)

		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		info, err := a.bili.FetchUserInfo(ctx)
		if err != nil {
			a.bili.SetSession(prev)
			a.dataMu.Lock()
			a.cookieBusy = false
			a.cookieStatus = fmt.Sprintf("Cookie 校验失败：%v", err)
			a.dataMu.Unlock()
			a.invalidate()
			return
		}

		_ = a.store.SaveSession(a.bili.Session())
		if a.commentsSvc != nil {
			a.commentsSvc.InvalidateCache()
		}
		a.dataMu.Lock()
		a.cookieBusy = false
		a.cookieInput = ""
		a.cookieStatus = "登录成功：" + info.Name
		a.loginModalOpen = false
		a.dataMu.Unlock()
		if a.loginCancel != nil {
			a.loginCancel()
			a.loginCancel = nil
		}
		a.showToast("已登录 B 站账号：" + info.Name)
		go a.RefreshAccount()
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
	if a.commentsSvc != nil {
		a.commentsSvc.InvalidateCache()
	}
	a.showToast("已退出 B 站账号")
}

func (a *App) onTrackStarted(track bilibili.Track) {
	_ = a.store.RecordHistory(track)
	a.loadLyricsForTrack(track)
	a.scheduleCommentsForTrack(track)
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
		var doc *lyrics.Document
		if binding, ok := a.store.NetEaseBinding(key); ok {
			if boundDoc, err := a.lyrics.FetchNetEaseLyricByID(ctx, binding.SongID, binding.Title, binding.Artist); err == nil && boundDoc != nil && len(boundDoc.Lines) > 0 {
				doc = boundDoc
			}
		}
		if doc == nil {
			doc, _ = a.lyrics.FetchForTrack(ctx, track, a.store.CustomNoiseWords())
		}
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

	neteaseOnly := a.lyricModalNetEaseOnly
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		var cands []lyrics.Candidate
		if neteaseOnly {
			cands, _ = a.lyrics.SearchNetEase(ctx, keyword, 12)
		} else {
			cands, _ = a.lyrics.SearchCandidates(ctx, keyword)
		}
		a.dataMu.Lock()
		a.lyricSearching = false
		a.lyricCandidates = cands
		a.dataMu.Unlock()
		a.invalidate()
	}()
}

// cleanLyricQuery 生成适合填入「手搜歌词」输入框的干净默认搜索词（自动剔除序号、噪声词与泛搬运 UP 名）。
func cleanLyricQuery(tr bilibili.Track) string {
	song, artist := lyrics.CleanTitle(tr.DisplayTitle(), tr.Artist, nil)
	q := strings.TrimSpace(song)
	if artist != "" && artist != strings.TrimSpace(tr.Artist) && !strings.Contains(strings.ToLower(q), strings.ToLower(artist)) {
		q = strings.TrimSpace(q + " " + artist)
	}
	if q == "" {
		return strings.TrimSpace(tr.DisplayTitle())
	}
	return q
}

// ApplyLyricCandidate 应用用户手动选择的歌曲/歌词候选（命中网易云时自动持久化绑定，供歌词与评论共用）。
func (a *App) ApplyLyricCandidate(cand lyrics.Candidate) {
	fromComments := a.lyricModalNetEaseOnly
	a.lyricModalOpen = false
	a.lyricModalNetEaseOnly = false

	snap := a.player.Snapshot()
	a.dataMu.Lock()
	key := a.lyricTrackKey
	if key == "" && snap.Track != nil {
		key = snap.Track.Key()
	}
	if !fromComments {
		a.lyricLoading = true
	}
	a.dataMu.Unlock()
	a.invalidate()

	// 若选中了网易云歌曲，持久化绑定到当前曲目（并随 WebDAV 同步），使歌词与网易云评论共享同一准确绑定。
	if cand.Source == "网易云音乐" && strings.TrimSpace(cand.ID) != "" && key != "" {
		_ = a.store.SetNetEaseBinding(key, library.NetEaseBinding{
			SongID: strings.TrimSpace(cand.ID),
			Title:  strings.TrimSpace(cand.Title),
			Artist: strings.TrimSpace(cand.Artist),
		})
		if a.commentsSvc != nil {
			a.commentsSvc.InvalidateCache()
		}
		if snap.Track != nil && snap.Track.Key() == key {
			a.dataMu.Lock()
			a.commentMatchSongID = strings.TrimSpace(cand.ID)
			a.commentMatchTitle = strings.TrimSpace(cand.Title)
			a.commentMatchArtist = strings.TrimSpace(cand.Artist)
			a.commentMatchManual = true
			a.commentMatchChecked = true
			sort := a.commentSort
			visible := a.commentVisible || fromComments
			a.dataMu.Unlock()
			if visible {
				a.loadCommentsForTrack(*snap.Track, comments.SourceNetEase, sort, true)
			}
		}
	}

	if fromComments {
		a.showToast("已绑定网易云歌曲：" + cand.Title)
		// 静默同步该网易云歌曲的歌词（仅在有同步歌词时替换，不打断用户当前阅读评论）。
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			doc, err := a.lyrics.LoadCandidate(ctx, cand)
			if err != nil || doc == nil || len(doc.Lines) == 0 {
				return
			}
			a.dataMu.Lock()
			if a.lyricTrackKey == key {
				a.lyricDoc = doc
			}
			a.dataMu.Unlock()
			a.invalidate()
		}()
		return
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		doc, err := a.lyrics.LoadCandidate(ctx, cand)
		a.dataMu.Lock()
		if a.lyricTrackKey == key {
			a.lyricLoading = false
			if err == nil && doc != nil {
				a.lyricDoc = doc
				if len(doc.Lines) > 0 {
					a.toastMsg = "已切换歌词：" + cand.Title
					a.toastUntil = time.Now().Add(2200 * time.Millisecond)
				} else {
					a.toastMsg = "该版本暂无滚动歌词，可换选其他候选"
					a.toastUntil = time.Now().Add(2600 * time.Millisecond)
				}
			}
		}
		a.dataMu.Unlock()
		a.invalidate()
	}()
}

func (a *App) getCover(rawURL string) (*ui.Bitmap, ui.Color) {
	bmp, _, accent := a.getCoverFull(rawURL)
	return bmp, accent
}

func (a *App) getCoverFull(rawURL string) (*ui.Bitmap, *ui.Bitmap, ui.Color) {
	if rawURL == "" {
		return nil, nil, ui.Hex("#2a2a30")
	}
	a.coverMu.RLock()
	if item, ok := a.covers[rawURL]; ok {
		a.coverMu.RUnlock()
		return item.bmp, item.backdrop, item.accent
	}
	loading := a.coverLoading[rawURL]
	a.coverMu.RUnlock()

	if !loading && !a.isHeadless {
		a.ensureCover(rawURL, "")
	}
	return nil, nil, ui.Hex("#2a2a30")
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
		if a.coverSem != nil {
			a.coverSem <- struct{}{}
			defer func() { <-a.coverSem }()
		}

		fetchURL := rawURL
		if strings.HasPrefix(fetchURL, "http://") {
			fetchURL = "https://" + strings.TrimPrefix(fetchURL, "http://")
		}
		if strings.Contains(fetchURL, "hdslb.com") && !strings.Contains(fetchURL, "@") {
			if strings.Contains(fetchURL, "/bfs/face/") {
				fetchURL += "@160w_160h_1c.jpg"
			} else {
				fetchURL += "@400w_250h_1c.jpg"
			}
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
		accent := extractDominantAccent(img)
		bmp := ui.NewBitmap(img)
		backdrop := blurCoverBackdrop(img)

		a.coverMu.Lock()
		if len(a.coverOrder) >= 120 {
			evict := a.coverOrder[0]
			a.coverOrder = a.coverOrder[1:]
			delete(a.covers, evict)
		}
		a.covers[rawURL] = &cachedCover{bmp: bmp, backdrop: backdrop, accent: accent, raw: data}
		a.coverOrder = append(a.coverOrder, rawURL)
		a.coverMu.Unlock()

		if artworkTrackKey != "" {
			a.player.SetArtwork(artworkTrackKey, data)
		}
		a.invalidate()
	}()
}
