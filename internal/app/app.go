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
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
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
	"mybilibili/internal/plimport"
	"mybilibili/internal/room"
	"mybilibili/internal/roomproto"
	"mybilibili/internal/updater"
	"mybilibili/internal/webdav"
)

// PageID 标识侧边栏与主内容区的当前视图。
type PageID string

// SearchMode 表示搜索页的检索类型（单曲 / 歌单）。
type SearchMode int

const (
	SearchModeTracks    SearchMode = iota // 单曲
	SearchModePlaylists                   // 歌单
)

var searchModeLabels = []string{"单曲", "歌单"}

// searchProvider 抽象搜索页依赖的 B 站检索接口；运行时即 *bilibili.Client，便于单测注入假源。
type searchProvider interface {
	SearchVideosPage(ctx context.Context, keyword string, page int) ([]bilibili.Track, bool, error)
	SearchPlaylistsPage(ctx context.Context, keyword string, page int) ([]bilibili.PlaylistItem, bool, error)
	PageCount(ctx context.Context, bvid string) (int, error)
}

const (
	PageDiscover    PageID = "discover"
	PageSearch      PageID = "search"
	PageFavorites   PageID = "favorites"
	PageBiliFolders PageID = "bili_folders"
	PageDownloads   PageID = "downloads"
	PagePlaylist    PageID = "playlist"
	PageImport      PageID = "import"
	PageHistory     PageID = "history"
	PageVideoDetail PageID = "video_detail"
	PageSettings    PageID = "settings"
)

type cachedCover struct {
	bmp             *ui.Bitmap
	backdrop        *ui.Bitmap
	backdropLoading bool
	accent          s.Color
	raw             []byte
}

// App 持有 MyBilibili 全部运行时状态与 MyGo 1.0 响应式视图构建入口。
type App struct {
	bili        *bilibili.Client
	hls         *dashhls.Server
	cacheMgr    *cache.Manager
	player      *player.Controller
	room        *room.Manager
	store       *library.Store
	lyrics      *lyrics.Fetcher
	commentsSvc *comments.Service
	desk        *deskLyrics
	// trayPlayer 是迷你播控浮层使用的播放器能力（运行时即 player），便于无头测试注入假实现。
	trayPlayer  trayPlayer
	discoverSvc discoverProvider
	searchSvc   searchProvider
	importParser       *plimport.Parser
	importMatcher      *plimport.Matcher
	importSwapSearcher plimport.BiliSearcher

	winMu         sync.RWMutex
	win           *mygo.Window
	mainCtx       *ui.Context
	pendingToasts []ui.Toast
	uiCtxs        []*ui.Context
	tray          *trayController // 系统状态栏图标与迷你播控浮层（由 winMu 保护）
	isHeadless    bool

	// 响应式页面导航与交互状态信号（仅在 UI 主线程读写）
	page                 *ui.Signal[PageID]
	prevPage             PageID
	selectedPlaylist     *ui.Signal[string]
	nowPlayingOpen       *ui.Signal[bool]
	nowPlayingTab        *ui.Signal[int]    // 0 歌词, 1 评论, 2 待播队列
	mobileLibTab           *ui.Signal[int]    // 0 喜欢, 1 B站收藏, 2 歌单, 3 离线, 4 历史
	mobileSettingsSub      *ui.Signal[string] // "" 概览 | "appearance" | "playback" | "cache" | "webdav" | "update"
	mobileNPLyrics         *ui.Signal[bool]
	mobileNewPlSheetOpen   *ui.Signal[bool]
	mobileTrackSheetOpen   *ui.Signal[bool]
	mobileTrackSheetTarget *ui.Signal[*mobileTrackSheetContext]
	mobileTrackRemoveArm   *ui.Signal[bool]
	mobileConfirmOpen      *ui.Signal[bool]
	mobileConfirmPending   *ui.Signal[*mobileConfirmContext]
	lastBarStyle         mygo.BarStyle
	discoverTab        *ui.Signal[DiscoverTab]
	discoverRefreshing *ui.Signal[bool]
	playlistCat        *ui.Signal[bilibili.PlaylistCategory]
	mobSheetDepth        *ui.Signal[float32] // 0..1 底部抽屉可见进度，用于驱动 Vaul 背景微缩景深
	mobNPDepth           *ui.Signal[float32] // 0..1 移动端全屏播放页可见进度
	queueDrawerOpen      *ui.Signal[bool]
	volumeOpen           *ui.Signal[bool]
	barLoopMenuOpen      *ui.Signal[bool]
	npLoopMenuOpen       *ui.Signal[bool]
	mobileLoopSheetOpen  *ui.Signal[bool]
	audioQualityOpen     *ui.Signal[bool]
	npQualityOpen        *ui.Signal[bool]
	accountMenuOpen      *ui.Signal[bool]
	mvLyricsVisible      *ui.Signal[bool]
	mvControlsVisible    *ui.Signal[bool]
	favoriteDedup        *ui.Signal[bool]
	smartTitleClean      *ui.Signal[bool]
	searchInput          *ui.Signal[string]
	searchMode           *ui.Signal[SearchMode]
	directLinkInput      *ui.Signal[string]
	newPlaylistName      *ui.Signal[string]
	addToPlModalOpen     *ui.Signal[bool]
	addToPlTrack         *ui.Signal[*bilibili.Track]
	dedupModalOpen       *ui.Signal[bool]
	dedupPending         *ui.Signal[*dedupPrompt]
	renamePlModalOpen    *ui.Signal[bool]
	renamePlID           *ui.Signal[string]
	renamePlInput        *ui.Signal[string]
	renamePlInputEl      *ui.TextInputElement
	editTrackModalOpen    *ui.Signal[bool]
	editTrackTarget       *ui.Signal[*bilibili.Track]
	editTrackTitleInput   *ui.Signal[string]
	editTrackArtistInput  *ui.Signal[string]
	editTrackTitleInputEl *ui.TextInputElement
	darkMode             *ui.Signal[bool]
	themePref            *ui.Signal[string] // "dark" | "light" | "system"
	deskCfg              *ui.Signal[library.DeskSettings]
	mobileExitArmed      *ui.Signal[bool]
	mobileExitSeq        *ui.Signal[int]
	bgVideoMode          player.VideoMode

	// WebDAV 多端同步表单信号与运行状态
	webdavEndpoint    *ui.Signal[string]
	webdavUsername    *ui.Signal[string]
	webdavPassword    *ui.Signal[string]
	webdavRemoteDir   *ui.Signal[string]
	webdavAutoSync    *ui.Signal[bool]
	webdavBusy        bool
	webdavPendingSync bool
	webdavStatus      string
	webdavStatusErr   bool
	autoSyncMu        sync.Mutex
	autoSyncTimer     *time.Timer
	closeOnce         sync.Once

	// 托盘面板折叠区与歌词滚动状态
	traySubPanel     *ui.Signal[int] // traySubNone / traySubQuality / traySubQueue
	lyricScroll      *ui.ScrollState
	pageScrolls      map[string]*ui.ScrollState
	lastScrolledKey  string
	lastScrolledLine int

	// 细粒度数据版本信号（后台写入 dataMu 后通过 postMain 递增，精确驱动对应局部视图更新）
	playerVer   *ui.Signal[int]
	playTick    *ui.Signal[int]
	libraryVer   *ui.Signal[int]
	titleMetaVer *ui.Signal[int]
	cacheVer     *ui.Signal[int]
	coverVer    *ui.Signal[int]
	avatarVer   *ui.Signal[int]
	discoverVer    *ui.Signal[int]
	searchVer      *ui.Signal[int]
	searchPagesVer *ui.Signal[int]
	detailVer      *ui.Signal[int]
	accountVer  *ui.Signal[int]
	lyricsVer   *ui.Signal[int]
	commentsVer *ui.Signal[int]
	updateVer   *ui.Signal[int]
	webdavVer   *ui.Signal[int]
	roomVer     *ui.Signal[int]
	importVer   *ui.Signal[int]
	importSwapVer *ui.Signal[int]

	// 跨平台歌单导入界面状态信号
	importInput           *ui.Signal[string]
	importNumericPlat     *ui.Signal[plimport.Platform]
	importSwapArtist      *ui.Signal[bool]
	importClipDetected    *ui.Signal[string]
	importTargetMode      *ui.Signal[int] // 0 新建歌单, 1 添加到已有歌单
	importTargetPlID      *ui.Signal[string]
	importPlaylistName    *ui.Signal[string]
	importFilter          *ui.Signal[int]
	importSwapModalOpen   *ui.Signal[bool]
	importSwapSearchInput *ui.Signal[string]

	// 一起听房间界面状态信号
	roomModalOpen      *ui.Signal[bool]
	roomCodeInput      *ui.Signal[string]
	roomNickInput      *ui.Signal[string]
	roomClipCode       *ui.Signal[string]
	roomEditNick       *ui.Signal[bool]
	roomCreateMode     *ui.Signal[int] // 0 自由共控, 1 房主主控
	roomBusy           *ui.Signal[bool]
	roomErrMsg         *ui.Signal[string]
	roomServerOverride string // 仅测试覆盖房间服务地址，生产环境固定使用官方默认服务
	lastCopiedRoomCode string

	// 异步数据状态（由 dataMu 保护）
	dataMu               sync.RWMutex
	discoverTabs         [discoverTabCount]discoverTabState
	playlistTabs         map[bilibili.PlaylistCategory]playlistTabState
	playlistStartingBVID string
	searchResults             []bilibili.Track
	searchPageCounts          map[string]int
	searchSeq                 uint64
	searchLoading             bool
	searchLoadingMore         bool
	searchErr                 string
	searchTracksQuery         string
	searchTracksLoaded        bool
	searchPage                int
	searchHasMore             bool
	searchPlaylists           []bilibili.PlaylistItem
	searchPlaylistSeq         uint64
	searchPlaylistLoading     bool
	searchPlaylistLoadingMore bool
	searchPlaylistErr         string
	searchPlaylistQuery       string
	searchPlaylistLoaded      bool
	searchPlaylistPage        int
	searchPlaylistHasMore     bool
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

	// 跨平台歌单导入异步任务状态（由 dataMu 保护）
	importParseSeq          uint64
	importParsing           bool
	importParseErr          string
	importSource            *plimport.SourcePlaylist
	importItems             []importRowState
	importMatching          bool
	importPausedByRateLimit bool
	importPauseNote         string
	importMatchCancel       context.CancelFunc
	importMatchStartedAt    time.Time
	importMatchDoneInRun    int
	importSwapIndex         int
	importSwapSeq           uint64
	importSwapSearching     bool
	importSwapErr           string
	importSwapCandidates    []plimport.MatchCandidate
	importSwapPartBVID      string
	importSwapParts         []bilibili.Track
	importSwapPartsLoading  bool

	// 登录弹窗状态（支持扫码登录与移动端粘贴 Cookie 快捷登录）
	loginModalOpen *ui.Signal[bool]
	loginTab       *ui.Signal[int] // 0 扫码, 1 粘贴 Cookie
	cookieInput    *ui.Signal[string]
	loginQRBmp     *ui.Bitmap
	loginQRURL     string
	loginStatus    string
	cookieStatus   string
	loginCancel    context.CancelFunc
	cookieBusy     bool

	// 歌词与手动搜词弹窗状态
	lyricTrackKey         string
	lyricDoc              *lyrics.Document
	lyricLoading          bool
	lyricOffset           float64
	lyricModalOpen        *ui.Signal[bool]
	lyricModalNetEaseOnly *ui.Signal[bool]
	lyricSearchInput      *ui.Signal[string]
	lyricCandidates       []lyrics.Candidate
	lyricSearching        bool

	// 双源评论界面与异步状态
	commentSheetOpen     *ui.Signal[bool]
	commentMobileFloorID *ui.Signal[string]
	commentExpanded      map[string]bool
	commentFloorOpen     map[string]bool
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

	// 应用内检查更新状态（由 dataMu 保护，支持桌面原生自动更新、Android 签名增量更新与 GitHub Releases 多轨）
	updaterSvc           *updater.Service
	updateChecking       bool
	updateInstalling     bool
	updateReadyToRestart bool
	updateAwaitingPerm   bool
	updateSystemPending  bool
	updateProgress       float64
	updateDownloaded     int64
	updateTotal          int64
	updateInfo           *updater.ReleaseInfo
	updateLastChecked    time.Time
	updateStatusText     string
	updateStatusErr      bool
	updateModalOpen       *ui.Signal[bool]
	updateModalAllowClose bool
	autoCheckUpdate      bool
	ignoredUpdateVer     string
	updateCancel         context.CancelFunc
	updateEventCloser    io.Closer
	startupUpdateTimer   *time.Timer
	openExternalFn       func(string) error
	shareFn              func(mygo.ShareOptions) error
	resolveShortURLFn    func(context.Context, string) (string, error)
	relaunchFn           func()

	// 封面位图缓存（使用 B 站缩略图参数限制内存占用，并发限流并合并刷新通知）
	coverMu        sync.RWMutex
	covers         map[string]*cachedCover
	coverLoading   map[string]bool
	coverOrder     []string
	coverSem       chan struct{}
	coverBumpTimer *time.Timer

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
	ctrl.SetLoopMode(player.LoopMode(store.LoopMode()))

	themePref := store.ThemeMode()
	dark := themePref != "light"
	wdCfg := store.WebDAVConfig()
	roomCfg := store.RoomConfig()
	roomClientID := store.EnsureRoomClientID(room.GenerateClientID())
	roomMgr := room.NewManager(ctrl, roomClientID)

	initialDiscoverTab := defaultDiscoverTab(len(store.Favorites()) > 0 || len(store.History()) > 0)

	a := &App{
		bili:                  bili,
		hls:                   hlsSrv,
		cacheMgr:              cacheMgr,
		player:                ctrl,
		room:                  roomMgr,
		trayPlayer:            ctrl,
		discoverSvc:           bili,
		searchSvc:             bili,
		importParser:          plimport.NewParser(),
		importMatcher:         plimport.NewMatcher(bili, nil),
		importSwapIndex:       -1,
		store:                 store,
		lyrics:                lyrics.NewFetcher(bili),
		commentsSvc:           comments.NewService(bili),
		commentSource:         comments.SourceNetEase,
		commentSort:           comments.SortHot,
		commentExpanded:       make(map[string]bool),
		commentFloorOpen:      make(map[string]bool),
		commentFloors:         make(map[string]*commentFloorState),
		isHeadless:            opts.Headless,
		page:                  ui.NewSignal(PageDiscover),
		selectedPlaylist:      ui.NewSignal(""),
		nowPlayingOpen:        ui.NewSignal(false),
		nowPlayingTab:         ui.NewSignal(0),
		mobileLibTab:           ui.NewSignal(0),
		mobileSettingsSub:      ui.NewSignal(""),
		mobileNPLyrics:         ui.NewSignal(false),
		mobileNewPlSheetOpen:   ui.NewSignal(false),
		mobileTrackSheetOpen:   ui.NewSignal(false),
		mobileTrackSheetTarget: ui.NewSignalFunc[*mobileTrackSheetContext](nil, nil),
		mobileTrackRemoveArm:   ui.NewSignal(false),
		mobileConfirmOpen:      ui.NewSignal(false),
		mobileConfirmPending:   ui.NewSignalFunc[*mobileConfirmContext](nil, nil),
		discoverTab:           ui.NewSignal(initialDiscoverTab),
		discoverRefreshing:    ui.NewSignal(false),
		playlistCat:           ui.NewSignal(bilibili.PlaylistCatFeatured),
		mobSheetDepth:         ui.NewSignal(float32(0)),
		mobNPDepth:            ui.NewSignal(float32(0)),
		queueDrawerOpen:       ui.NewSignal(false),
		volumeOpen:            ui.NewSignal(false),
		barLoopMenuOpen:       ui.NewSignal(false),
		npLoopMenuOpen:        ui.NewSignal(false),
		mobileLoopSheetOpen:   ui.NewSignal(false),
		audioQualityOpen:      ui.NewSignal(false),
		npQualityOpen:         ui.NewSignal(false),
		accountMenuOpen:       ui.NewSignal(false),
		mvLyricsVisible:       ui.NewSignal(store.MVLyricsVisible()),
		mvControlsVisible:     ui.NewSignal(true),
		favoriteDedup:         ui.NewSignal(store.FavoriteDedupEnabled()),
		smartTitleClean:       ui.NewSignal(store.SmartTitleCleanEnabled()),
		searchInput:           ui.NewSignal(""),
		searchMode:            ui.NewSignal(SearchModeTracks),
		directLinkInput:       ui.NewSignal(""),
		newPlaylistName:       ui.NewSignal(""),
		addToPlModalOpen:      ui.NewSignal(false),
		addToPlTrack:          ui.NewSignalFunc[*bilibili.Track](nil, nil),
		dedupModalOpen:        ui.NewSignal(false),
		dedupPending:          ui.NewSignalFunc[*dedupPrompt](nil, nil),
		renamePlModalOpen:     ui.NewSignal(false),
		renamePlID:            ui.NewSignal(""),
		renamePlInput:         ui.NewSignal(""),
		editTrackModalOpen:    ui.NewSignal(false),
		editTrackTarget:       ui.NewSignalFunc[*bilibili.Track](nil, nil),
		editTrackTitleInput:   ui.NewSignal(""),
		editTrackArtistInput:  ui.NewSignal(""),
		darkMode:              ui.NewSignal(dark),
		themePref:             ui.NewSignal(themePref),
		deskCfg:               ui.NewSignal(store.DeskSettings()),
		mobileExitArmed:       ui.NewSignal(false),
		mobileExitSeq:         ui.NewSignal(0),
		webdavEndpoint:        ui.NewSignal(wdCfg.Endpoint),
		webdavUsername:        ui.NewSignal(wdCfg.Username),
		webdavPassword:        ui.NewSignal(wdCfg.Password),
		webdavRemoteDir:       ui.NewSignal(wdCfg.RemoteDir),
		webdavAutoSync:        ui.NewSignal(wdCfg.AutoSync),
		traySubPanel:          ui.NewSignal(traySubNone),
		lyricScroll:           ui.NewScrollState(),
		pageScrolls:           make(map[string]*ui.ScrollState),
		lastScrolledLine:      -2,
		playerVer:             ui.NewSignal(0),
		playTick:              ui.NewSignal(0),
		libraryVer:            ui.NewSignal(0),
		titleMetaVer:          ui.NewSignal(0),
		cacheVer:              ui.NewSignal(0),
		coverVer:              ui.NewSignal(0),
		avatarVer:             ui.NewSignal(0),
		discoverVer:           ui.NewSignal(0),
		searchVer:             ui.NewSignal(0),
		searchPagesVer:        ui.NewSignal(0),
		detailVer:             ui.NewSignal(0),
		accountVer:            ui.NewSignal(0),
		lyricsVer:             ui.NewSignal(0),
		commentsVer:           ui.NewSignal(0),
		updateVer:             ui.NewSignal(0),
		webdavVer:             ui.NewSignal(0),
		roomVer:               ui.NewSignal(0),
		importVer:             ui.NewSignal(0),
		importSwapVer:         ui.NewSignal(0),
		importInput:           ui.NewSignal(""),
		importNumericPlat:     ui.NewSignal(plimport.PlatformNetEase),
		importSwapArtist:      ui.NewSignal(false),
		importClipDetected:    ui.NewSignal(""),
		importTargetMode:      ui.NewSignal(0),
		importTargetPlID:      ui.NewSignal(""),
		importPlaylistName:    ui.NewSignal(""),
		importFilter:          ui.NewSignal(importFilterAll),
		importSwapModalOpen:   ui.NewSignal(false),
		importSwapSearchInput: ui.NewSignal(""),
		roomModalOpen:         ui.NewSignal(false),
		roomCodeInput:         ui.NewSignal(""),
		roomNickInput:         ui.NewSignal(roomCfg.Nickname),
		roomClipCode:          ui.NewSignal(""),
		roomEditNick:          ui.NewSignal(false),
		roomCreateMode:        ui.NewSignal(0),
		roomBusy:              ui.NewSignal(false),
		roomErrMsg:            ui.NewSignal(""),
		loginModalOpen:        ui.NewSignal(false),
		loginTab:              ui.NewSignal(0),
		cookieInput:           ui.NewSignal(""),
		lyricModalOpen:        ui.NewSignal(false),
		lyricModalNetEaseOnly: ui.NewSignal(false),
		lyricSearchInput:      ui.NewSignal(""),
		commentSheetOpen:      ui.NewSignal(false),
		commentMobileFloorID:  ui.NewSignal(""),
		updateModalOpen:       ui.NewSignal(false),
		updaterSvc:            updater.NewService(opts.AppVersion),
		autoCheckUpdate:       store.AutoCheckUpdate(),
		ignoredUpdateVer:      store.IgnoredUpdateVersion(),
		openExternalFn:        mygo.Shell.OpenExternal,
		relaunchFn:            func() { mygo.App.Relaunch() },
		downloading:           make(map[string]int),
		playlistTabs:          make(map[bilibili.PlaylistCategory]playlistTabState),
		searchPageCounts:      make(map[string]int),
		covers:                make(map[string]*cachedCover),
		coverLoading:          make(map[string]bool),
		coverSem:              make(chan struct{}, 4),
		avatars:               make(map[string]*ui.Bitmap),
		avatarLoading:         make(map[string]bool),
		avatarSem:             make(chan struct{}, 4),
	}

	store.SetOnLibraryChange(a.onStoreLibraryChanged)
	ctrl.SetTrackDisplayResolver(func(tr bilibili.Track) (string, string, string) {
		m := a.resolveTrackDisplayRaw(tr)
		return m.Title, m.Artist, tr.Title
	})
	ctrl.SetCallbacks(a.onPlayerChanged, a.onTrackStarted)
	roomMgr.SetCallbacks(a.onRoomChanged, a.onRoomNotice)
	if a.updaterSvc != nil {
		if opts.CacheDir != "" {
			a.updaterSvc.CacheDir = opts.CacheDir
		}
		a.updateEventCloser = a.updaterSvc.SubscribeAndroidInstallEvents(a.handleAndroidInstallEvent)
		go a.updaterSvc.CleanupStaleAPKs()
	}

	if !opts.SkipAutoRefresh {
		go a.bootstrapAsync()
	}
	return a, nil
}

// registerUIContext 在视图挂载时登记当前窗口/Tester 的 Context，以便后台协程安全投递信号更新。
func (a *App) registerUIContext(c *ui.Context) {
	a.winMu.Lock()
	if !slices.Contains(a.uiCtxs, c) {
		a.uiCtxs = append(a.uiCtxs, c)
	}
	a.winMu.Unlock()
	ui.OnCleanup(func() {
		a.winMu.Lock()
		a.uiCtxs = slices.DeleteFunc(a.uiCtxs, func(x *ui.Context) bool { return x == c })
		a.winMu.Unlock()
	})
}

// registerMainUIContext 登记主窗口的 UI Context，用于原生 Toast 投递与关闭，
// 避免在打开托盘浮层或桌面歌词子窗时将提示误投递到子窗口。
func (a *App) registerMainUIContext(c *ui.Context) {
	a.winMu.Lock()
	a.mainCtx = c
	pending := a.pendingToasts
	a.pendingToasts = nil
	a.winMu.Unlock()
	ui.OnCleanup(func() {
		a.winMu.Lock()
		if a.mainCtx == c {
			a.mainCtx = nil
		}
		a.winMu.Unlock()
	})
	if len(pending) > 0 {
		c.Post(func() {
			for _, t := range pending {
				c.AddToast(t)
			}
		})
	}
}

// postMain 在 UI 主线程（或无头 Tester 下一帧前）安全执行 fn。
func (a *App) postMain(fn func()) {
	a.winMu.RLock()
	w := a.win
	var ctx *ui.Context
	if n := len(a.uiCtxs); n > 0 {
		ctx = a.uiCtxs[n-1]
	}
	a.winMu.RUnlock()
	if w != nil {
		w.Update(fn)
		return
	}
	if ctx != nil {
		ctx.Post(fn)
		return
	}
}

func bumpSig(sig *ui.Signal[int]) {
	sig.Set(sig.Peek() + 1)
}

func (a *App) postBump(sigs ...*ui.Signal[int]) {
	a.postMain(func() {
		for _, sig := range sigs {
			bumpSig(sig)
		}
	})
}

func (a *App) syncTray() {
	a.winMu.RLock()
	tray := a.tray
	a.winMu.RUnlock()
	tray.sync()
}

func (a *App) onPlayerChanged() {
	a.postMain(func() {
		bumpSig(a.playerVer)
		a.syncTray()
	})
}

func (a *App) onStoreLibraryChanged() {
	a.postBump(a.libraryVer)
	a.scheduleAutoSync()
}

// palette 返回响应式调色板（订阅 darkMode 信号）。
func (a *App) palette() Palette {
	return paletteFor(a.darkMode.Get())
}

// peekPalette 无追踪读取当前调色板（供 Draw 与事件处理器使用）。
func (a *App) peekPalette() Palette {
	return paletteFor(a.darkMode.Peek())
}

// scrollStateFor 为每个主内容页面键复用独立 ScrollState，切换页面再返回时自动恢复滚动位置。
func (a *App) scrollStateFor(key string) *ui.ScrollState {
	if a.pageScrolls == nil {
		a.pageScrolls = make(map[string]*ui.ScrollState)
	}
	if st, ok := a.pageScrolls[key]; ok {
		return st
	}
	if len(a.pageScrolls) >= 64 {
		a.pageScrolls = make(map[string]*ui.ScrollState)
	}
	st := ui.NewScrollState()
	a.pageScrolls[key] = st
	return st
}

// resetScrollState 将指定滚动键重置回顶部（如用户手动刷新评论列表时）。
func (a *App) resetScrollState(key string) {
	if a.pageScrolls == nil {
		return
	}
	if st, ok := a.pageScrolls[key]; ok && st != nil {
		st.ScrollTo(0, 0)
	}
}

// dedupPrompt 描述跨 BV 号同名收藏拦截弹窗的上下文。
type dedupPrompt struct {
	Target       bilibili.Track
	Existing     bilibili.Track
	PlaylistID   string // 空字符串表示「我喜欢的音乐」
	PlaylistName string
}

// SetLoopMode 直接切换并持久化播放循环模式，同时关闭模式选择浮层并轻提示。
func (a *App) SetLoopMode(mode player.LoopMode) {
	a.barLoopMenuOpen.Set(false)
	a.npLoopMenuOpen.Set(false)
	a.mobileLoopSheetOpen.Set(false)
	if a.room != nil && a.room.Snapshot().Active() {
		a.player.SetLoopMode(mode)
		if a.room.CanControl() {
			a.showToast("房间播放模式：" + mode.Label())
		}
		return
	}
	a.player.SetLoopMode(mode)
	_ = a.store.SetLoopMode(int(mode))
	a.showToast("播放模式：" + mode.Label())
}

// SetFavoriteDedupEnabled 切换并持久化「收藏单曲防重模式」（跨 BV 号同歌检测）。
func (a *App) SetFavoriteDedupEnabled(on bool) {
	a.favoriteDedup.Set(on)
	_ = a.store.SetFavoriteDedupEnabled(on)
	bumpSig(a.libraryVer)
	if on {
		a.showToast("已开启收藏单曲防重模式")
	} else {
		a.showToast("已关闭收藏单曲防重模式")
	}
}

// RequestToggleFavorite 处理红心收藏/取消：取消直接生效，收藏在开启防重模式时先检测跨 BV 号同名曲目。
func (a *App) RequestToggleFavorite(track bilibili.Track) {
	if track.Key() == "" {
		return
	}
	if a.store.IsFavoriteTrack(track) {
		if _, err := a.store.ToggleFavorite(track); err == nil {
			bumpSig(a.libraryVer)
			a.showToast("已取消喜欢")
		}
		return
	}
	if a.favoriteDedup.Peek() {
		dup := a.store.FindDuplicateFavorite(track, true)
		if dup.Kind == library.DuplicateSameSong {
			a.dedupPending.Set(&dedupPrompt{
				Target:   track,
				Existing: dup.Existing,
			})
			a.dedupModalOpen.Set(true)
			return
		}
	}
	if added, err := a.store.AddFavorite(track); err == nil {
		bumpSig(a.libraryVer)
		if added {
			a.showToast("已加入我喜欢的音乐")
		} else {
			a.showToast("该曲目已在我喜欢的音乐中")
		}
	}
}

// RequestAddTrackToPlaylist 处理加入自建歌单：精确同视频直接提示已存在，开启防重模式时拦截跨 BV 号同名曲目并弹窗确认。
func (a *App) RequestAddTrackToPlaylist(plID, plName string, track bilibili.Track) {
	if plID == "" || track.Key() == "" {
		return
	}
	dup := a.store.FindDuplicateInPlaylist(plID, track, a.favoriteDedup.Peek())
	switch dup.Kind {
	case library.DuplicateSameVideo:
		a.addToPlModalOpen.Set(false)
		a.showToast("该曲目已在歌单中")
		return
	case library.DuplicateSameSong:
		a.addToPlModalOpen.Set(false)
		a.dedupPending.Set(&dedupPrompt{
			Target:       track,
			Existing:     dup.Existing,
			PlaylistID:   plID,
			PlaylistName: plName,
		})
		a.dedupModalOpen.Set(true)
		return
	}
	if err := a.store.AddTrackToPlaylist(plID, track); err == nil {
		bumpSig(a.libraryVer)
		a.addToPlModalOpen.Set(false)
		a.showToast("已添加到歌单：" + plName)
	}
}

// ConfirmDedupCollect 用户在防重弹窗确认后仍继续收藏该曲目。
func (a *App) ConfirmDedupCollect() {
	p := a.dedupPending.Peek()
	a.dedupModalOpen.Set(false)
	a.dedupPending.Set(nil)
	if p == nil {
		return
	}
	if p.PlaylistID == "" {
		if added, err := a.store.AddFavorite(p.Target); err == nil {
			bumpSig(a.libraryVer)
			if added {
				a.showToast("已加入我喜欢的音乐")
			}
		}
		return
	}
	if err := a.store.AddTrackToPlaylist(p.PlaylistID, p.Target); err == nil {
		bumpSig(a.libraryVer)
		a.showToast("已添加到歌单：" + p.PlaylistName)
	}
}

// CancelDedupCollect 取消本次重复收藏操作并关闭防重弹窗。
func (a *App) CancelDedupCollect() {
	a.dedupModalOpen.Set(false)
	a.dedupPending.Set(nil)
}

type indexedTrack struct {
	Index int
	Track bilibili.Track
}

func indexTrackSlice(tracks []bilibili.Track) []indexedTrack {
	out := make([]indexedTrack, len(tracks))
	for i, tr := range tracks {
		out[i] = indexedTrack{Index: i, Track: tr}
	}
	return out
}

func indexedTracksMemo(get func() []bilibili.Track) *ui.Memo[[]indexedTrack] {
	return ui.NewMemoFunc(func() []indexedTrack {
		return indexTrackSlice(get())
	}, slices.Equal)
}

func extractTracks(items []indexedTrack) []bilibili.Track {
	out := make([]bilibili.Track, len(items))
	for i, it := range items {
		out[i] = it.Track
	}
	return out
}

type queueRowItem struct {
	Index   int
	Track   bilibili.Track
	AddedBy string
}

func (a *App) buildQueueRowItems() []queueRowItem {
	snap := a.player.Snapshot()
	var rSnap room.Snapshot
	if a.room != nil {
		rSnap = a.room.Snapshot()
	}
	out := make([]queueRowItem, len(snap.Queue))
	for i, tr := range snap.Queue {
		addedBy := ""
		if rSnap.Active() {
			addedBy = rSnap.AddedByAt(i)
		}
		out[i] = queueRowItem{Index: i, Track: tr, AddedBy: addedBy}
	}
	return out
}

type dlBadgeState struct {
	Busy   bool
	Pct    int
	Pinned bool
}

// trackPlaybackSelector 将曲目列表的高亮判定收敛为 O(1) 选择器：
// 切歌只唤醒旧歌与新歌两行；播放/暂停短路只唤醒当前播放行；音量/进度/缓冲变动唤醒 0 行。
type trackPlaybackSelector struct {
	bvidSel *ui.Selector[string]
	keySel  *ui.Selector[string]
	curCID  *ui.Memo[int64]
	playing *ui.Memo[bool]
}

func (a *App) newTrackSelector() *trackPlaybackSelector {
	curBVID := ui.NewMemo(func() string {
		a.playerVer.Get()
		if tr := a.player.Snapshot().Track; tr != nil {
			return tr.BVID
		}
		return ""
	})
	curKey := ui.NewMemo(func() string {
		a.playerVer.Get()
		if tr := a.player.Snapshot().Track; tr != nil {
			return tr.Key()
		}
		return ""
	})
	curCID := ui.NewMemo(func() int64 {
		a.playerVer.Get()
		if tr := a.player.Snapshot().Track; tr != nil {
			return tr.CID
		}
		return 0
	})
	playing := ui.NewMemo(func() bool {
		a.playerVer.Get()
		return a.player.Snapshot().Playing
	})
	return &trackPlaybackSelector{
		bvidSel: ui.NewSelector(curBVID),
		keySel:  ui.NewSelector(curKey),
		curCID:  curCID,
		playing: playing,
	}
}

func (ts *trackPlaybackSelector) isCurrent(tr bilibili.Track) bool {
	if tr.BVID == "" {
		return false
	}
	if tr.CID <= 0 {
		return ts.bvidSel.Is(tr.BVID)
	}
	if tr.Page > 1 {
		return ts.keySel.Is(tr.Key())
	}
	if ts.keySel.Is(tr.Key()) {
		return true
	}
	return ts.bvidSel.Is(tr.BVID) && ts.curCID.Get() == 0
}

func (ts *trackPlaybackSelector) isPlaying(tr bilibili.Track) bool {
	return ts.isCurrent(tr) && ts.playing.Get()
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
// 同时保持 MediaSessionService 纯音频后台继续播放，降低电量消耗。
func (a *App) HandleSuspend() {
	a.resetMobileExitConfirm()
	if a.player == nil {
		return
	}
	snap := a.player.Snapshot()
	if snap.VideoMode != player.VideoOff {
		a.bgVideoMode = snap.VideoMode
		a.player.SetVideoMode(player.VideoOff)
	}
}

// HandleResume 在移动端回到前台时按需恢复此前打开的原视频画轨、立即唤醒一起听断线重连，
// 并在 Android 用户开启安装未知应用权限返回后自动继续增量更新安装。
func (a *App) HandleResume() {
	a.resetMobileExitConfirm()
	a.resumeAndroidUpdateIfReady()
	if a.room != nil {
		a.room.ReconnectNow()
	}
	if a.player == nil || a.bgVideoMode == player.VideoOff {
		return
	}
	mode := a.bgVideoMode
	a.bgVideoMode = player.VideoOff
	if mode == player.VideoFullScreen {
		mode = player.VideoTheater
	}
	a.player.SetVideoMode(mode)
	a.postBump(a.playerVer)
}

func (a *App) resetMobileExitConfirm() {
	a.postMain(func() {
		if a.mobileExitArmed.Peek() {
			a.mobileExitArmed.Set(false)
		}
		a.winMu.RLock()
		ctx := a.mainCtx
		a.winMu.RUnlock()
		if ctx != nil {
			ctx.CloseToast(mobileExitConfirmToast)
		}
	})
}

var (
	reShareHTTPURL     = regexp.MustCompile(`https?://[^\s<>'"\p{Han}]+`)
	reShareURLTrail    = regexp.MustCompile(`[)\]}>"'.,;!?，。！？；：）》」】]+$`)
	reShareBilibiliAID = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])av(\d{1,12})(?:[^a-z0-9]|$)`)
)

func extractShareURL(raw string) string {
	m := reShareHTTPURL.FindString(raw)
	if m == "" {
		return ""
	}
	return strings.TrimSpace(reShareURLTrail.ReplaceAllString(m, ""))
}

func isBilibiliShortHost(host string) bool {
	host = strings.ToLower(strings.TrimSpace(host))
	return host == "b23.tv" || strings.HasSuffix(host, ".b23.tv") ||
		host == "bili2233.cn" || strings.HasSuffix(host, ".bili2233.cn")
}

func extractBilibiliShortURL(raw string) string {
	uStr := extractShareURL(raw)
	if uStr == "" {
		return ""
	}
	u, err := url.Parse(uStr)
	if err != nil || u.Host == "" || !isBilibiliShortHost(u.Hostname()) {
		return ""
	}
	return uStr
}

func extractBilibiliAID(raw string) int64 {
	m := reShareBilibiliAID.FindStringSubmatch(raw)
	if len(m) != 2 {
		return 0
	}
	aid, err := strconv.ParseInt(m[1], 10, 64)
	if err != nil || aid <= 0 {
		return 0
	}
	return aid
}

func aidToBVID(aid int64) string {
	const (
		xorCode  int64 = 23442827791579
		maxAID   int64 = 1 << 51
		base     int64 = 58
		alphabet       = "FcwAPNKTMug3GV5Lj7EJnHpWsx4tb8haYeviqBz6rkCy12mUSDQX9RdoZf"
	)
	if aid <= 0 || aid >= maxAID {
		return ""
	}
	b := []byte("BV1000000000")
	tmp := (maxAID | aid) ^ xorCode
	for i := 11; i >= 3; i-- {
		b[i] = alphabet[tmp%base]
		tmp /= base
	}
	b[3], b[9] = b[9], b[3]
	b[4], b[7] = b[7], b[4]
	return string(b)
}

func fallbackShareSearchQuery(rawText, rawURL string) string {
	cleaned := strings.TrimSpace(reShareHTTPURL.ReplaceAllString(rawText, ""))
	cleaned = strings.TrimSpace(strings.Trim(cleaned, "【】[]「」《》"))
	if cleaned != "" {
		return cleaned
	}
	if t := strings.TrimSpace(rawText); t != "" {
		return t
	}
	return strings.TrimSpace(rawURL)
}

func (a *App) resolveBilibiliShortURL(ctx context.Context, shortURL string) (string, error) {
	if a.resolveShortURLFn != nil {
		return a.resolveShortURLFn(ctx, shortURL)
	}
	resolved := shortURL
	client := &http.Client{
		Transport: a.bili.HTTPClient().Transport,
		Timeout:   10 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			resolved = req.URL.String()
			if bilibili.ExtractBVID(resolved) != "" || extractBilibiliAID(resolved) > 0 {
				return http.ErrUseLastResponse
			}
			if len(via) >= 5 {
				return http.ErrUseLastResponse
			}
			return nil
		},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, shortURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", bilibili.DefaultUserAgent)
	resp, err := client.Do(req)
	if err != nil {
		if resolved != shortURL && (bilibili.ExtractBVID(resolved) != "" || extractBilibiliAID(resolved) > 0) {
			return resolved, nil
		}
		return "", err
	}
	defer resp.Body.Close()
	if loc := strings.TrimSpace(resp.Header.Get("Location")); loc != "" {
		if base, parseErr := url.Parse(resolved); parseErr == nil {
			if next, relErr := base.Parse(loc); relErr == nil {
				resolved = next.String()
			}
		} else {
			resolved = loc
		}
	} else if resp.Request != nil && resp.Request.URL != nil {
		resolved = resp.Request.URL.String()
	}
	return resolved, nil
}

// HandleIncomingShare 处理系统分享传入的链接或文本（Android 分享面板传入 B 站视频、一起听邀请或外部歌单）。
// B 站客户端分享的“【视频标题】 https://b23.tv/xxxxx”整体落在 s.Text 且 s.URL 为空，因此先检 s.URL 再回退解析 s.Text。
func (a *App) HandleIncomingShare(s mygo.IncomingShare) bool {
	rawURL := strings.TrimSpace(s.URL)
	rawText := strings.TrimSpace(s.Text)
	if rawURL == "" && rawText == "" {
		return false
	}

	candidates := make([]string, 0, 2)
	if rawURL != "" {
		candidates = append(candidates, rawURL)
	}
	if rawText != "" && rawText != rawURL {
		candidates = append(candidates, rawText)
	}

	// 1. 一起听房间邀请（mybilibili://room/...、官网 /join/... 或中文房间口令）
	for _, cand := range candidates {
		if a.HandleDeepLink(cand) {
			return true
		}
	}

	// 2. 外部平台歌单分享（网易云 / QQ / 酷狗 / 酷我 / 汽水 / Spotify / Apple Music 或酷狗码）
	for _, cand := range candidates {
		if plimport.IsExternalPlaylistURL(cand) {
			a.nowPlayingOpen.Set(false)
			a.OpenImportWithInput(cand, true)
			return true
		}
	}

	// 3. B 站视频：直链 BV 号 -> av 号 -> b23.tv / bili2233.cn 短链还原
	for _, cand := range candidates {
		if bv := bilibili.ExtractBVID(cand); bv != "" {
			a.nowPlayingOpen.Set(false)
			a.OpenVideoDetail(bv)
			return true
		}
	}
	for _, cand := range candidates {
		if aid := extractBilibiliAID(cand); aid > 0 {
			if bv := aidToBVID(aid); bv != "" {
				a.nowPlayingOpen.Set(false)
				a.OpenVideoDetail(bv)
				return true
			}
		}
	}
	for _, cand := range candidates {
		if shortURL := extractBilibiliShortURL(cand); shortURL != "" {
			a.nowPlayingOpen.Set(false)
			a.showToast("正在解析 B 站分享链接…")
			fallbackQ := fallbackShareSearchQuery(rawText, rawURL)
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				resolved, err := a.resolveBilibiliShortURL(ctx, shortURL)
				a.postMain(func() {
					if err == nil && resolved != "" {
						if a.HandleDeepLink(resolved) {
							return
						}
						if bv := bilibili.ExtractBVID(resolved); bv != "" {
							a.OpenVideoDetail(bv)
							return
						}
						if aid := extractBilibiliAID(resolved); aid > 0 {
							if bv := aidToBVID(aid); bv != "" {
								a.OpenVideoDetail(bv)
								return
							}
						}
					}
					if fallbackQ != "" && fallbackQ != shortURL {
						a.RunSearch(fallbackQ)
						return
					}
					a.showToast("未能从分享链接识别到 B 站视频")
				})
			}()
			return true
		}
	}

	// 4. 兜底：使用去除首尾空白的分享文本发起搜索
	query := rawText
	if query == "" {
		query = rawURL
	}
	a.nowPlayingOpen.Set(false)
	a.RunSearch(query)
	return true
}

// ShareContent 调用系统原生分享面板（macOS / Windows / iOS / Android）；
// 在 Linux（返回 errors.ErrUnsupported）、无窗口或无头测试环境下自动降级为复制到剪贴板并提示。
func (a *App) ShareContent(title, text, rawURL string) {
	title = strings.TrimSpace(title)
	text = strings.TrimSpace(text)
	rawURL = strings.TrimSpace(rawURL)
	if text == "" && rawURL == "" {
		return
	}

	fallback := rawURL
	if text != "" {
		if rawURL != "" && !strings.Contains(text, rawURL) {
			fallback = text + " " + rawURL
		} else {
			fallback = text
		}
	}

	opts := mygo.ShareOptions{
		Title: title,
		Text:  text,
		URL:   rawURL,
	}

	var err error
	switch {
	case a.shareFn != nil:
		err = a.shareFn(opts)
	case a.isHeadless:
		a.copyTextWithToast(fallback, "已复制分享内容")
		return
	default:
		a.winMu.RLock()
		w := a.win
		a.winMu.RUnlock()
		if w != nil {
			err = w.Share(opts)
		} else {
			err = mygo.Share(opts)
		}
	}

	if err == nil {
		return
	}
	if errors.Is(err, errors.ErrUnsupported) || errors.Is(err, mygo.ErrNoWindow) {
		a.copyTextWithToast(fallback, "已复制分享内容")
		return
	}
	a.copyTextWithToast(fallback, "分享不可用，已复制到剪贴板")
}

// Close 释放状态栏图标与迷你播控浮层、播放器、桌面悬浮歌词、自动同步定时器和本地代理资源。
func (a *App) Close() {
	a.closeOnce.Do(func() {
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
		a.coverMu.Lock()
		if a.coverBumpTimer != nil {
			a.coverBumpTimer.Stop()
			a.coverBumpTimer = nil
		}
		a.coverMu.Unlock()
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
		updEvCloser := a.updateEventCloser
		a.updateEventCloser = nil
		loginCancel := a.loginCancel
		a.loginCancel = nil
		importCancel := a.importMatchCancel
		a.importMatchCancel = nil
		a.dataMu.Unlock()
		if updCancel != nil {
			updCancel()
		}
		if updEvCloser != nil {
			_ = updEvCloser.Close()
		}
		if loginCancel != nil {
			loginCancel()
		}
		if importCancel != nil {
			importCancel()
		}
		if a.desk != nil {
			a.desk.Close()
		}
		if a.room != nil {
			a.room.Close()
		}
		if a.player != nil {
			a.player.Close()
		}
		if a.hls != nil {
			_ = a.hls.Close()
		}
	})
}

type toastKind uint8

const (
	toastKindInfo toastKind = iota
	toastKindError
	toastKindRoom
)

func (a *App) showToast(msg string) {
	a.showToastWithKind(msg, toastKindInfo)
}

func toastMessageIsError(msg string, kind toastKind) bool {
	return kind == toastKindError ||
		strings.Contains(msg, "失败") || strings.Contains(msg, "错误") ||
		strings.Contains(msg, "无效") || strings.Contains(msg, "无法") ||
		strings.Contains(msg, "不能为空") || strings.Contains(msg, "未找到")
}

func (a *App) showToastWithKind(msg string, kind toastKind) {
	if msg == "" {
		return
	}
	dur := 2800 * time.Millisecond
	if kind == toastKindRoom || utf8.RuneCountInString(msg) > 14 {
		dur = 3800 * time.Millisecond
	}
	toastType := "info"
	if toastMessageIsError(msg, kind) {
		toastType = "error"
	} else if kind == toastKindRoom {
		toastType = "room"
	}
	t := ui.Toast{
		ID:      msg,
		Title:   msg,
		Type:    toastType,
		Timeout: dur,
	}

	a.winMu.Lock()
	w := a.win
	ctx := a.mainCtx
	if ctx == nil {
		a.pendingToasts = append(a.pendingToasts, t)
		a.winMu.Unlock()
		return
	}
	a.winMu.Unlock()

	deliver := func() {
		ctx.AddToast(t)
	}
	if w != nil {
		w.Update(deliver)
		return
	}
	ctx.Post(deliver)
}

// openRenamePlaylist 打开歌单重命名弹窗（移动端为底部抽屉），并预填当前名称。
func (a *App) openRenamePlaylist(pl library.Playlist) {
	a.renamePlID.Set(pl.ID)
	a.renamePlInput.Set(pl.Name)
	a.renamePlModalOpen.Set(true)
}

func (a *App) closeRenamePlaylist() {
	a.renamePlModalOpen.Set(false)
}

// submitRenamePlaylist 保存重命名：空名或保存失败时提示错误并保留弹窗，成功后关闭弹窗。
func (a *App) submitRenamePlaylist() bool {
	if _, err := a.store.RenamePlaylist(a.renamePlID.Peek(), a.renamePlInput.Peek()); err != nil {
		a.showToast(err.Error())
		if el := a.renamePlInputEl; el != nil {
			el.Focus()
		}
		return false
	}
	bumpSig(a.libraryVer)
	a.closeRenamePlaylist()
	a.showToast("已重命名歌单")
	return true
}

// renamePlaylistTarget 返回当前正在重命名的歌单；歌单已不存在（如被其他设备同步删除）时返回 false。
func (a *App) renamePlaylistTarget() (library.Playlist, bool) {
	return a.playlistByID(a.renamePlID.Peek())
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
	cfg := a.deskCfg.Peek()
	cfg.Enabled = on
	a.deskCfg.Set(cfg)
	_ = a.store.SaveDeskSettings(cfg)
	if a.desk != nil {
		a.desk.setEnabled(on)
	}
	a.syncTray()
}

// SetDeskLocked 切换桌面悬浮歌词的锁定穿透状态。
func (a *App) SetDeskLocked(locked bool) {
	cfg := a.deskCfg.Peek()
	cfg.Locked = locked
	a.deskCfg.Set(cfg)
	_ = a.store.SaveDeskSettings(cfg)
	if a.desk != nil {
		a.desk.syncInputRegion()
	}
	a.syncTray()
}

// SetDeskFontSize 设置桌面悬浮歌词字号。
func (a *App) SetDeskFontSize(sz float32) {
	if sz < 18 {
		sz = 18
	}
	if sz > 44 {
		sz = 44
	}
	cfg := a.deskCfg.Peek()
	cfg.FontSize = sz
	a.deskCfg.Set(cfg)
	_ = a.store.SaveDeskSettings(cfg)
}

// SetDeskShowTrans 切换桌面悬浮歌词第二行是否优先显示翻译。
func (a *App) SetDeskShowTrans(show bool) {
	cfg := a.deskCfg.Peek()
	cfg.ShowTrans = show
	a.deskCfg.Set(cfg)
	_ = a.store.SaveDeskSettings(cfg)
}

// SetCacheMaxMB 调整临时缓存空间上限（自动触发 LRU 清理）。
func (a *App) SetCacheMaxMB(mb int64) {
	_ = a.store.SetCacheMaxMB(mb)
	if a.cacheMgr != nil {
		a.cacheMgr.SetMaxBytes(mb << 20)
	}
	bumpSig(a.cacheVer)
	bumpSig(a.libraryVer)
	a.showToast(fmt.Sprintf("临时缓存上限已设为 %s", formatBytes(mb<<20)))
}

// ClearTempCache 清空临时缓存（不删除已手动下载的离线曲目）。
func (a *App) ClearTempCache() {
	if a.cacheMgr != nil {
		_ = a.cacheMgr.ClearTemp()
	}
	bumpSig(a.cacheVer)
	a.showToast("已清空临时音频缓存（已下载离线歌曲已保留）")
}

func (a *App) currentWebDAVConfig() library.WebDAVConfig {
	cfg := library.WebDAVConfig{
		Endpoint:  strings.TrimSpace(a.webdavEndpoint.Peek()),
		Username:  strings.TrimSpace(a.webdavUsername.Peek()),
		Password:  a.webdavPassword.Peek(),
		RemoteDir: strings.TrimSpace(a.webdavRemoteDir.Peek()),
		AutoSync:  a.webdavAutoSync.Peek(),
	}
	cfg.Enabled = cfg.Configured()
	cfg.RemoteDir = cfg.NormalizedRemoteDir()
	return cfg
}

// SaveWebDAVSettings 保存当前界面填写的 WebDAV 服务器配置。
func (a *App) SaveWebDAVSettings() {
	cfg := a.currentWebDAVConfig()
	a.webdavEndpoint.Set(cfg.Endpoint)
	a.webdavUsername.Set(cfg.Username)
	a.webdavRemoteDir.Set(cfg.RemoteDir)
	if err := a.store.SaveWebDAVConfig(cfg); err != nil {
		a.showToast("保存 WebDAV 配置失败：" + err.Error())
		return
	}
	bumpSig(a.webdavVer)
	a.showToast("WebDAV 配置已保存")
}

// SetWebDAVAutoSync 设置 WebDAV 自动同步状态并持久化。
func (a *App) SetWebDAVAutoSync(next bool) {
	a.webdavAutoSync.Set(next)
	cfg := a.currentWebDAVConfig()
	_ = a.store.SaveWebDAVConfig(cfg)
	bumpSig(a.webdavVer)
	if next {
		a.showToast("已开启 WebDAV 自动同步")
	} else {
		a.showToast("已关闭 WebDAV 自动同步")
	}
}

// TestWebDAVConnection 测试当前配置的 WebDAV 连通性与账号权限。
func (a *App) TestWebDAVConnection() {
	cfg := a.currentWebDAVConfig()
	a.webdavEndpoint.Set(cfg.Endpoint)
	a.webdavUsername.Set(cfg.Username)
	a.webdavRemoteDir.Set(cfg.RemoteDir)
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
	a.postBump(a.webdavVer)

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
		a.postBump(a.webdavVer)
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
		a.webdavEndpoint.Set(cfg.Endpoint)
		a.webdavUsername.Set(cfg.Username)
		a.webdavRemoteDir.Set(cfg.RemoteDir)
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
	a.postBump(a.webdavVer)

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

		a.postMain(func() {
			bumpSig(a.webdavVer)
			bumpSig(a.libraryVer)
			bumpSig(a.titleMetaVer)
			a.player.RefreshSystemMedia()
			a.syncTray()
		})
		if !quiet {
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
	bumpSig(a.libraryVer)
	a.showToast("默认音质已设为：" + audioPrefLabel(id))
}

// SelectTrackAudioQuality 实时切换当前播放曲目的音质档位。
func (a *App) SelectTrackAudioQuality(opt player.AudioQualityOption) {
	a.audioQualityOpen.Set(false)
	a.npQualityOpen.Set(false)
	a.player.SelectAudioQuality(opt.ID)
	a.showToast("正在切换到 " + opt.Label)
}

// SetMVLyricsVisible 切换原视频（MV）界面是否显示叠加歌词，并持久化保存。
func (a *App) SetMVLyricsVisible(on bool) {
	a.mvLyricsVisible.Set(on)
	_ = a.store.SetMVLyricsVisible(on)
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
	a.postBump(a.cacheVer)
	a.showToast("开始离线下载：" + a.resolveTrackDisplayRaw(track).Title)

	go func() {
		defer func() {
			a.dataMu.Lock()
			delete(a.downloading, key)
			a.dataMu.Unlock()
			a.postBump(a.cacheVer)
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
				a.postBump(a.cacheVer)
			}
		})
		if err != nil {
			a.showToast("离线下载失败：" + err.Error())
			return
		}
		a.showToast("离线下载完成：" + a.resolveTrackDisplayRaw(track).Title)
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

// SelectSearchMode 切换搜索页的「单曲 / 歌单」筛选模式；若输入框或另一模式已有当前关键词且目标模式尚未查过该词，则自动触发搜索。
func (a *App) SelectSearchMode(mode SearchMode) {
	if mode != SearchModeTracks && mode != SearchModePlaylists {
		mode = SearchModeTracks
	}
	a.searchMode.Set(mode)
	kw := strings.TrimSpace(a.searchInput.Peek())
	if kw == "" {
		a.dataMu.RLock()
		if mode == SearchModePlaylists {
			kw = a.searchTracksQuery
		} else {
			kw = a.searchPlaylistQuery
		}
		a.dataMu.RUnlock()
		if kw != "" {
			a.searchInput.Set(kw)
		}
	}
	if kw == "" {
		return
	}
	if bilibili.ExtractBVID(kw) != "" || roomproto.IsExplicitRoomInvite(kw) {
		return
	}
	a.dataMu.RLock()
	needFetch := false
	if mode == SearchModePlaylists {
		needFetch = !a.searchPlaylistLoading && (!a.searchPlaylistLoaded || a.searchPlaylistQuery != kw)
	} else {
		needFetch = !a.searchLoading && (!a.searchTracksLoaded || a.searchTracksQuery != kw)
	}
	a.dataMu.RUnlock()
	if needFetch {
		a.runSearchForMode(kw, mode, false)
	}
}

// ClearSearch 清空搜索词以及单曲、歌单两个维度的搜索结果与状态。
func (a *App) ClearSearch() {
	a.searchInput.Set("")
	a.dataMu.Lock()
	a.searchSeq++
	a.searchPlaylistSeq++
	a.searchResults = nil
	a.searchLoading = false
	a.searchLoadingMore = false
	a.searchErr = ""
	a.searchTracksQuery = ""
	a.searchTracksLoaded = false
	a.searchPage = 0
	a.searchHasMore = false
	a.searchPlaylists = nil
	a.searchPlaylistLoading = false
	a.searchPlaylistLoadingMore = false
	a.searchPlaylistErr = ""
	a.searchPlaylistQuery = ""
	a.searchPlaylistLoaded = false
	a.searchPlaylistPage = 0
	a.searchPlaylistHasMore = false
	a.dataMu.Unlock()
	bumpSig(a.searchVer)
}

// RunSearch 执行 B 站搜索（根据当前搜索模式检索单曲或真实多 P 歌单）。
func (a *App) RunSearch(keyword string) {
	keyword = strings.TrimSpace(keyword)
	if keyword == "" {
		return
	}
	if bv := bilibili.ExtractBVID(keyword); bv != "" {
		a.OpenVideoDetail(bv)
		return
	}
	if roomproto.IsExplicitRoomInvite(keyword) {
		if code := roomproto.ParseRoomCode(keyword); code != "" {
			a.JoinRoomByCode(code, true)
			return
		}
	}
	if plimport.IsExternalPlaylistURL(keyword) {
		a.OpenImportWithInput(keyword, true)
		return
	}

	a.searchInput.Set(keyword)
	a.page.Set(PageSearch)
	a.runSearchForMode(keyword, a.searchMode.Peek(), true)
}

func (a *App) runSearchForMode(keyword string, mode SearchMode, recordHistory bool) {
	if recordHistory {
		_ = a.store.RecordSearchHistory(keyword)
		bumpSig(a.libraryVer)
	}
	svc := a.searchSvc
	if svc == nil {
		svc = a.bili
	}

	if mode == SearchModePlaylists {
		a.dataMu.Lock()
		a.searchPlaylistSeq++
		seq := a.searchPlaylistSeq
		a.searchPlaylistLoading = true
		a.searchPlaylistLoadingMore = false
		a.searchPlaylistErr = ""
		a.searchPlaylistQuery = keyword
		a.searchPlaylistLoaded = false
		a.searchPlaylistPage = 0
		a.searchPlaylistHasMore = false
		a.dataMu.Unlock()
		bumpSig(a.searchVer)

		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 22*time.Second)
			defer cancel()
			items, hasMore, err := svc.SearchPlaylistsPage(ctx, keyword, 1)
			a.dataMu.Lock()
			if a.searchPlaylistSeq != seq {
				a.dataMu.Unlock()
				return
			}
			a.searchPlaylistLoading = false
			if err != nil {
				a.searchPlaylistErr = fmt.Sprintf("搜索歌单失败：%v", err)
			} else {
				a.searchPlaylists = items
				a.searchPlaylistLoaded = true
				a.searchPlaylistPage = 1
				a.searchPlaylistHasMore = hasMore
			}
			a.dataMu.Unlock()
			a.postBump(a.searchVer)
		}()
		return
	}

	a.dataMu.Lock()
	a.searchSeq++
	seq := a.searchSeq
	a.searchLoading = true
	a.searchLoadingMore = false
	a.searchErr = ""
	a.searchTracksQuery = keyword
	a.searchTracksLoaded = false
	a.searchPage = 0
	a.searchHasMore = false
	a.dataMu.Unlock()
	bumpSig(a.searchVer)

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		tracks, hasMore, err := svc.SearchVideosPage(ctx, keyword, 1)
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
			a.searchTracksLoaded = true
			a.searchPage = 1
			a.searchHasMore = hasMore
		}
		a.dataMu.Unlock()
		a.postBump(a.searchVer)

		if err == nil && len(tracks) > 0 {
			a.enrichSearchPageCounts(seq, 0, tracks)
		}
	}()
}

// LoadMoreSearch 为当前搜索模式（单曲 / 歌单）加载下一页并按 BVID 自动去重追加。
func (a *App) LoadMoreSearch() {
	mode := a.searchMode.Peek()
	svc := a.searchSvc
	if svc == nil {
		svc = a.bili
	}

	if mode == SearchModePlaylists {
		a.dataMu.Lock()
		if a.searchPlaylistLoading || a.searchPlaylistLoadingMore || !a.searchPlaylistHasMore || a.searchPlaylistQuery == "" {
			a.dataMu.Unlock()
			return
		}
		a.searchPlaylistLoadingMore = true
		seq := a.searchPlaylistSeq
		keyword := a.searchPlaylistQuery
		nextPage := a.searchPlaylistPage + 1
		if nextPage < 2 {
			nextPage = 2
		}
		existing := make(map[string]struct{}, len(a.searchPlaylists))
		for _, it := range a.searchPlaylists {
			existing[it.BVID] = struct{}{}
		}
		a.dataMu.Unlock()
		bumpSig(a.searchVer)

		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
			defer cancel()

			// 若某页全部被过滤为单 P 或与前页重复且 B 站仍有后续页，最多自动多翻 1 页避免空点。
			curPage := nextPage
			var fresh []bilibili.PlaylistItem
			hasMore := false
			var fetchErr error
			for attempt := 0; attempt < 2; attempt++ {
				items, more, err := svc.SearchPlaylistsPage(ctx, keyword, curPage)
				if err != nil {
					fetchErr = err
					break
				}
				hasMore = more
				for _, it := range items {
					if it.BVID == "" {
						continue
					}
					if _, dup := existing[it.BVID]; dup {
						continue
					}
					existing[it.BVID] = struct{}{}
					fresh = append(fresh, it)
				}
				if len(fresh) > 0 || !hasMore {
					break
				}
				curPage++
			}

			a.dataMu.Lock()
			if a.searchPlaylistSeq != seq {
				a.dataMu.Unlock()
				return
			}
			a.searchPlaylistLoadingMore = false
			if fetchErr != nil {
				a.dataMu.Unlock()
				a.postBump(a.searchVer)
				a.showToast("加载更多歌单失败：" + fetchErr.Error())
				return
			}
			if len(fresh) > 0 {
				a.searchPlaylists = append(a.searchPlaylists, fresh...)
			}
			a.searchPlaylistPage = curPage
			a.searchPlaylistHasMore = hasMore
			a.dataMu.Unlock()
			a.postBump(a.searchVer)
			if len(fresh) == 0 && !hasMore {
				a.showToast("已加载全部相关歌单")
			}
		}()
		return
	}

	a.dataMu.Lock()
	if a.searchLoading || a.searchLoadingMore || !a.searchHasMore || a.searchTracksQuery == "" {
		a.dataMu.Unlock()
		return
	}
	a.searchLoadingMore = true
	seq := a.searchSeq
	keyword := a.searchTracksQuery
	nextPage := a.searchPage + 1
	if nextPage < 2 {
		nextPage = 2
	}
	existing := make(map[string]struct{}, len(a.searchResults))
	for _, tr := range a.searchResults {
		existing[tr.BVID] = struct{}{}
	}
	a.dataMu.Unlock()
	bumpSig(a.searchVer)

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		tracks, hasMore, err := svc.SearchVideosPage(ctx, keyword, nextPage)

		var fresh []bilibili.Track
		baseOffset := 0
		a.dataMu.Lock()
		if a.searchSeq != seq {
			a.dataMu.Unlock()
			return
		}
		a.searchLoadingMore = false
		if err != nil {
			a.dataMu.Unlock()
			a.postBump(a.searchVer)
			a.showToast("加载更多结果失败：" + err.Error())
			return
		}
		baseOffset = len(a.searchResults)
		for _, tr := range tracks {
			if tr.BVID == "" {
				continue
			}
			if _, dup := existing[tr.BVID]; dup {
				continue
			}
			existing[tr.BVID] = struct{}{}
			fresh = append(fresh, tr)
		}
		if len(fresh) > 0 {
			a.searchResults = append(a.searchResults, fresh...)
		}
		a.searchPage = nextPage
		a.searchHasMore = hasMore
		a.dataMu.Unlock()
		a.postBump(a.searchVer)

		if len(fresh) > 0 {
			a.enrichSearchPageCounts(seq, baseOffset, fresh)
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
func (a *App) enrichSearchPageCounts(seq uint64, baseOffset int, tracks []bilibili.Track) {
	type job struct {
		idx  int
		bvid string
	}
	jobs := make([]job, 0, len(tracks))
	for i, tr := range tracks {
		if shouldProbeMultiP(tr) {
			jobs = append(jobs, job{idx: baseOffset + i, bvid: tr.BVID})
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
				svc := a.searchSvc
				if svc == nil {
					svc = a.bili
				}
				n, err := svc.PageCount(ctx, j.bvid)
				if err != nil || n <= 0 {
					continue
				}
				a.dataMu.Lock()
				if a.searchSeq == seq && j.idx < len(a.searchResults) && a.searchResults[j.idx].BVID == j.bvid {
					a.searchResults[j.idx].TotalPages = n
				}
				if a.searchPageCounts == nil {
					a.searchPageCounts = make(map[string]int)
				}
				a.searchPageCounts[j.bvid] = n
				a.dataMu.Unlock()
				a.postBump(a.searchPagesVer)
			}
		}()
	}
	wg.Wait()
}

// trackTotalPages 响应式读取曲目分 P 总数（后台补齐搜索结果分 P 数时仅局部更新徽标，不重建整张列表）。
func (a *App) trackTotalPages(tr bilibili.Track) int {
	if tr.TotalPages > 0 {
		return tr.TotalPages
	}
	if tr.BVID == "" {
		return 0
	}
	a.searchPagesVer.Get()
	a.dataMu.RLock()
	n := a.searchPageCounts[tr.BVID]
	a.dataMu.RUnlock()
	return n
}

func (a *App) peekTrackTotalPages(tr bilibili.Track) int {
	if tr.TotalPages > 0 {
		return tr.TotalPages
	}
	if tr.BVID == "" {
		return 0
	}
	a.dataMu.RLock()
	n := a.searchPageCounts[tr.BVID]
	a.dataMu.RUnlock()
	return n
}

// OpenVideoDetail 打开视频多 P / 合集详情页。
func (a *App) OpenVideoDetail(bvidOrURL string) {
	bv := bilibili.ExtractBVID(bvidOrURL)
	if bv == "" {
		a.showToast("未识别到有效的 B 站 BV 号或视频链接")
		return
	}
	if cur := a.page.Peek(); cur != PageVideoDetail {
		a.prevPage = cur
	}
	a.page.Set(PageVideoDetail)
	a.dataMu.Lock()
	a.detailLoading = true
	a.detailErr = ""
	a.detail = nil
	a.dataMu.Unlock()
	bumpSig(a.detailVer)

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
		a.postBump(a.detailVer)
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
		a.postBump(a.accountVer)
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
	a.postBump(a.accountVer)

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
	a.postBump(a.accountVer)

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
			a.postBump(a.accountVer)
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
		a.postBump(a.accountVer)
	}()
}

// OpenLoginModal 打开 B 站扫码登录弹窗并启动二维码生成与轮询。
func (a *App) OpenLoginModal() {
	a.dataMu.Lock()
	if a.loginCancel != nil {
		a.loginCancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.loginCancel = cancel
	a.loginQRBmp = nil
	a.loginQRURL = ""
	a.loginStatus = "正在生成登录二维码…"
	a.cookieStatus = ""
	a.dataMu.Unlock()
	a.loginModalOpen.Set(true)
	bumpSig(a.accountVer)

	go func() {
		defer cancel()
		qrSess, err := a.bili.CreateQRCode(ctx)
		if err != nil {
			a.dataMu.Lock()
			a.loginStatus = fmt.Sprintf("二维码生成失败：%v", err)
			a.dataMu.Unlock()
			a.postBump(a.accountVer)
			return
		}
		pngBytes, err := qrcode.Encode(qrSess.URL, qrcode.Medium, 240)
		if err != nil {
			a.dataMu.Lock()
			a.loginStatus = fmt.Sprintf("二维码渲染失败：%v", err)
			a.dataMu.Unlock()
			a.postBump(a.accountVer)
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
		a.postBump(a.accountVer)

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
					a.dataMu.Unlock()
					a.postMain(func() {
						a.loginModalOpen.Set(false)
						bumpSig(a.accountVer)
					})
					go a.RefreshAccount()
					return
				case bilibili.QRCodeExpired:
					a.dataMu.Lock()
					a.loginStatus = "二维码已过期，请点击下方刷新"
					a.dataMu.Unlock()
					a.postBump(a.accountVer)
					return
				default:
					a.dataMu.Lock()
					a.loginStatus = res.Message
					a.dataMu.Unlock()
					a.postBump(a.accountVer)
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
		bumpSig(a.accountVer)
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
	bumpSig(a.accountVer)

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
			a.postBump(a.accountVer)
			return
		}

		_ = a.store.SaveSession(a.bili.Session())
		if a.commentsSvc != nil {
			a.commentsSvc.InvalidateCache()
		}
		a.dataMu.Lock()
		a.cookieBusy = false
		a.cookieStatus = "登录成功：" + info.Name
		loginCancel := a.loginCancel
		a.loginCancel = nil
		a.dataMu.Unlock()
		if loginCancel != nil {
			loginCancel()
		}
		a.postMain(func() {
			a.cookieInput.Set("")
			a.loginModalOpen.Set(false)
			bumpSig(a.accountVer)
		})
		a.showToast("已登录 B 站账号：" + info.Name)
		go a.RefreshAccount()
	}()
}

func (a *App) cancelLoginPolling() {
	a.dataMu.Lock()
	cancel := a.loginCancel
	a.loginCancel = nil
	a.dataMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// CloseLoginModal 关闭登录弹窗并停止轮询。
func (a *App) CloseLoginModal() {
	a.cancelLoginPolling()
	a.loginModalOpen.Set(false)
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
	bumpSig(a.accountVer)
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
	a.postBump(a.lyricsVer)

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
		a.postBump(a.lyricsVer)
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
	bumpSig(a.lyricsVer)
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
	bumpSig(a.lyricsVer)

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		doc, err := a.lyrics.FetchBilibiliSubtitle(ctx, track.BVID, track.CID)
		var toast string
		a.dataMu.Lock()
		if a.lyricTrackKey == key {
			a.lyricLoading = false
			if err == nil && doc != nil && len(doc.Lines) > 0 {
				a.lyricDoc = doc
			} else {
				toast = "该视频没有可用的 B 站自带字幕"
			}
		}
		a.dataMu.Unlock()
		a.postBump(a.lyricsVer)
		if toast != "" {
			a.showToast(toast)
		}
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
	bumpSig(a.lyricsVer)

	neteaseOnly := a.lyricModalNetEaseOnly.Peek()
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
		a.postBump(a.lyricsVer)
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
	fromComments := a.lyricModalNetEaseOnly.Peek()
	a.lyricModalOpen.Set(false)
	a.lyricModalNetEaseOnly.Set(false)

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
	bumpSig(a.lyricsVer)

	// 若选中了网易云歌曲，持久化绑定到当前曲目（并随 WebDAV 同步），使歌词与网易云评论共享同一准确绑定。
	if cand.Source == "网易云音乐" && strings.TrimSpace(cand.ID) != "" && key != "" {
		_ = a.store.SetNetEaseBinding(key, library.NetEaseBinding{
			SongID: strings.TrimSpace(cand.ID),
			Title:  strings.TrimSpace(cand.Title),
			Artist: strings.TrimSpace(cand.Artist),
		})
		bumpSig(a.titleMetaVer)
		a.player.RefreshSystemMedia()
		a.syncTray()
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
			bumpSig(a.commentsVer)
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
			a.postBump(a.lyricsVer)
		}()
		return
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		doc, err := a.lyrics.LoadCandidate(ctx, cand)
		var toast string
		a.dataMu.Lock()
		if a.lyricTrackKey == key {
			a.lyricLoading = false
			if err == nil && doc != nil {
				a.lyricDoc = doc
				if len(doc.Lines) > 0 {
					toast = "已切换歌词：" + cand.Title
				} else {
					toast = "该版本暂无滚动歌词，可换选其他候选"
				}
			}
		}
		a.dataMu.Unlock()
		a.postBump(a.lyricsVer)
		if toast != "" {
			a.showToast(toast)
		}
	}()
}

// coverBitmap 响应式读取封面位图（自动订阅 coverVer 信号）。
func (a *App) coverBitmap(rawURL string) *ui.Bitmap {
	_ = a.coverVer.Get()
	bmp, _ := a.getCover(rawURL)
	return bmp
}

// renderFixedCover 为 URL 固定的列表项/卡片渲染封面：
// 1. 无封面地址时仅绘制静态占位，零信号零动画；
// 2. 封面已命中内存缓存时直接绘制静态 ui.Image，避免多余占位过绘与 coverVer 订阅；
// 3. 尚未缓存时通过终态锁定 Memo 订阅 coverVer，下载就绪后淡入并自动脱离 coverVer 依赖，
//    避免批量加载新封面时唤醒屏幕上几十张旧卡片，同时彻底消除 LRU 淘汰重拉循环。
func (a *App) renderFixedCover(rawURL string, iconSize float32, fallbackColor func() s.Color, placeholderBg func() s.Color, imgAttrs ...s.Attr) {
	if rawURL == "" {
		phAttrs := make([]s.Attr, 0, 5+len(imgAttrs))
		phAttrs = append(phAttrs,
			s.Width(s.Fill),
			s.Height(s.Fill),
			s.Align(s.Center),
			s.Justify(s.Center),
		)
		if placeholderBg != nil {
			phAttrs = append(phAttrs, s.Background(placeholderBg))
		}
		phAttrs = append(phAttrs, imgAttrs...)
		ui.Column().Style(phAttrs...).PassThrough(true).Children(func() {
			ui.Text("♪").Style(s.FontSize(iconSize), s.TextColor(fallbackColor))
		})
		return
	}
	if bmp, _ := a.getCover(rawURL); bmp != nil {
		attrs := make([]s.Attr, 0, 2+len(imgAttrs))
		attrs = append(attrs, s.Width(s.Fill), s.Height(s.Fill))
		attrs = append(attrs, imgAttrs...)
		ui.Image(bmp).Fit(ui.Cover).Style(attrs...).PassThrough(true)
		return
	}
	var loaded *ui.Bitmap
	memo := ui.NewMemo(func() *ui.Bitmap {
		if loaded != nil {
			return loaded
		}
		if bmp, _ := a.getCover(rawURL); bmp != nil {
			loaded = bmp
			return loaded
		}
		_ = a.coverVer.Get()
		return nil
	})
	renderFadeCoverWithPlaceholder(memo.Get, iconSize, fallbackColor, placeholderBg, imgAttrs...)
}

func (a *App) getCover(rawURL string) (*ui.Bitmap, s.Color) {
	if rawURL == "" {
		return nil, s.Hex("#2a2a30")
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
	return nil, s.Hex("#2a2a30")
}

func (a *App) getCoverFull(rawURL string) (*ui.Bitmap, *ui.Bitmap, s.Color) {
	if rawURL == "" {
		return nil, nil, s.Hex("#2a2a30")
	}
	a.coverMu.RLock()
	if item, ok := a.covers[rawURL]; ok {
		needBlur := item.backdrop == nil && !item.backdropLoading && len(item.raw) > 0 && !a.isHeadless
		bmp, backdrop, accent := item.bmp, item.backdrop, item.accent
		a.coverMu.RUnlock()
		if needBlur {
			a.ensureCoverBackdrop(rawURL)
		}
		return bmp, backdrop, accent
	}
	loading := a.coverLoading[rawURL]
	a.coverMu.RUnlock()

	if !loading && !a.isHeadless {
		a.ensureCover(rawURL, "")
	}
	return nil, nil, s.Hex("#2a2a30")
}

// ensureCoverBackdrop 仅为全屏播放页按需在后台计算一次柔焦背景，
// 避免列表/歌单网格里几十张缩略图全部执行高开销 CPU 高斯模糊。
func (a *App) ensureCoverBackdrop(rawURL string) {
	a.coverMu.Lock()
	item, ok := a.covers[rawURL]
	if !ok || item.backdrop != nil || item.backdropLoading || len(item.raw) == 0 {
		a.coverMu.Unlock()
		return
	}
	item.backdropLoading = true
	raw := item.raw
	a.coverMu.Unlock()

	go func() {
		var backdrop *ui.Bitmap
		if img, _, err := image.Decode(bytes.NewReader(raw)); err == nil {
			backdrop = blurCoverBackdrop(img)
		}
		updated := false
		a.coverMu.Lock()
		if cur, ok := a.covers[rawURL]; ok {
			cur.backdropLoading = false
			if backdrop != nil {
				cur.backdrop = backdrop
				updated = true
			}
		}
		a.coverMu.Unlock()
		if updated {
			a.postBump(a.coverVer)
		}
	}()
}

// scheduleCoverBump 将短时间内并发完成的多张缩略图合并为一次 UI 刷新，
// 避免一次「加载更多」连续触发十余次全局 coverVer 广播。
func (a *App) scheduleCoverBump() {
	if a.isHeadless {
		a.postBump(a.coverVer)
		return
	}
	a.coverMu.Lock()
	if a.coverBumpTimer != nil {
		a.coverMu.Unlock()
		return
	}
	a.coverBumpTimer = time.AfterFunc(40*time.Millisecond, func() {
		a.coverMu.Lock()
		a.coverBumpTimer = nil
		a.coverMu.Unlock()
		a.postBump(a.coverVer)
	})
	a.coverMu.Unlock()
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
		// 列表/网格缩略图受 4 并发信号量限流，避免移动端加载更多时挤占 CPU 与主线程帧预算；
		// 当前播放曲目（artworkTrackKey != ""）走快车道不受排队阻塞。
		if artworkTrackKey == "" && a.coverSem != nil {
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

		a.coverMu.Lock()
		if len(a.coverOrder) >= 240 {
			evict := a.coverOrder[0]
			a.coverOrder = a.coverOrder[1:]
			delete(a.covers, evict)
		}
		a.covers[rawURL] = &cachedCover{bmp: bmp, accent: accent, raw: data}
		a.coverOrder = append(a.coverOrder, rawURL)
		a.coverMu.Unlock()

		if artworkTrackKey != "" {
			a.player.SetArtwork(artworkTrackKey, data)
			a.postBump(a.coverVer)
			return
		}
		a.scheduleCoverBump()
	}()
}
