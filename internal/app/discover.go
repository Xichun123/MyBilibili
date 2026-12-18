package app

import (
	"context"
	"fmt"
	"math/rand/v2"
	"strings"
	"sync"
	"time"

	"mybilibili/internal/bilibili"
)

// DiscoverTab 表示「发现音乐」页的五个推荐分类。
type DiscoverTab int

const (
	DiscoverTabForYou     DiscoverTab = iota // 猜你喜欢（基于本地红心与最近播放的种子相似推荐）
	DiscoverTabHot                           // 热歌榜（B 站官方全站音乐榜周榜，刷新切换近期往期）
	DiscoverTabNew                           // 新歌速递（B 站近期新歌）
	DiscoverTabPlaylists                     // 歌单（B 站多 P 歌单视频，按风格/场景分类）
	DiscoverTabZoneFeed                      // 音乐区（新版音乐分区推荐流，刷新换一批）
	discoverTabCount
)

var (
	discoverTabLabels       = []string{"猜你喜欢", "热歌榜", "新歌速递", "歌单", "音乐区"}
	mobileDiscoverTabLabels = []string{"推荐", "热歌", "新歌", "歌单", "音乐区"}
)

const (
	discoverHotMaxPages      = 5
	discoverPlaylistMaxPages = 5
	discoverForYouSeeds      = 3
	discoverForYouMaxLen     = 24
)

// discoverProvider 抽象发现页依赖的 B 站音乐接口；运行时即 *bilibili.Client，便于单测注入假源。
type discoverProvider interface {
	MusicHotRank(ctx context.Context, page int) ([]bilibili.Track, error)
	MusicNewReleases(ctx context.Context) ([]bilibili.Track, error)
	MusicZoneFeed(ctx context.Context, displayID int) ([]bilibili.Track, error)
	RelatedTracks(ctx context.Context, bvid string) ([]bilibili.Track, error)
	MusicPlaylists(ctx context.Context, category bilibili.PlaylistCategory, page int) ([]bilibili.PlaylistItem, error)
}

type playlistTabState struct {
	items   []bilibili.PlaylistItem
	loading bool
	err     string
	loaded  bool
	page    int
}

type discoverTabState struct {
	tracks       []bilibili.Track
	loading      bool
	err          string
	loaded       bool
	emptyNoSeeds bool
	page         int // 热歌榜页码（pn）或音乐区推荐批号（display_id）
	seedSummary  string
	lastSeeds    map[string]struct{}
}

func defaultDiscoverTab(hasSeeds bool) DiscoverTab {
	if hasSeeds {
		return DiscoverTabForYou
	}
	return DiscoverTabHot
}

func (a *App) hasDiscoverSeeds() bool {
	if a.store == nil {
		return false
	}
	if len(a.store.Favorites()) > 0 || len(a.store.History()) > 0 {
		return true
	}
	for _, pl := range a.store.Playlists() {
		if len(pl.Tracks) > 0 {
			return true
		}
	}
	return false
}

// collectDiscoverSeedPool 收集用户本地曲库（红心、最近播放、自建歌单）去重后的候选种子。
func (a *App) collectDiscoverSeedPool() []bilibili.Track {
	if a.store == nil {
		return nil
	}
	seen := make(map[string]struct{})
	var pool []bilibili.Track
	add := func(list []bilibili.Track, limit int) {
		for i, tr := range list {
			if limit > 0 && i >= limit {
				break
			}
			bv := strings.TrimSpace(tr.BVID)
			if bv == "" {
				continue
			}
			if _, ok := seen[bv]; ok {
				continue
			}
			seen[bv] = struct{}{}
			pool = append(pool, tr)
		}
	}
	add(a.store.Favorites(), 60)
	add(a.store.History(), 40)
	if len(pool) < discoverForYouSeeds*2 {
		for _, pl := range a.store.Playlists() {
			add(pl.Tracks, 30)
		}
	}
	return pool
}

// sampleDiscoverSeeds 随机抽取最多 n 首种子曲目，优先避开上一次已用过的种子以实现「换一批」。
func sampleDiscoverSeeds(pool []bilibili.Track, prev map[string]struct{}, n int) []bilibili.Track {
	if len(pool) == 0 || n <= 0 {
		return nil
	}
	var fresh, used []bilibili.Track
	for _, tr := range pool {
		if _, ok := prev[tr.BVID]; ok {
			used = append(used, tr)
		} else {
			fresh = append(fresh, tr)
		}
	}
	rand.Shuffle(len(fresh), func(i, j int) { fresh[i], fresh[j] = fresh[j], fresh[i] })
	rand.Shuffle(len(used), func(i, j int) { used[i], used[j] = used[j], used[i] })

	picked := make([]bilibili.Track, 0, min(n, len(pool)))
	for _, tr := range fresh {
		if len(picked) >= n {
			break
		}
		picked = append(picked, tr)
	}
	for _, tr := range used {
		if len(picked) >= n {
			break
		}
		picked = append(picked, tr)
	}
	return picked
}

func truncateDiscoverSeedTitle(title string, maxRunes int) string {
	r := []rune(strings.TrimSpace(title))
	if maxRunes <= 0 || len(r) <= maxRunes {
		return string(r)
	}
	return string(r[:maxRunes]) + "…"
}

func formatDiscoverSeedSummary(seeds []bilibili.Track) string {
	if len(seeds) == 0 {
		return ""
	}
	first := seeds[0].DisplayTitle()
	if first == "" {
		first = seeds[0].BVID
	}
	first = truncateDiscoverSeedTitle(first, 12)
	if len(seeds) == 1 {
		return fmt.Sprintf("根据《%s》推荐相似曲风", first)
	}
	return fmt.Sprintf("根据《%s》等 %d 首喜欢与常听推荐，点刷新换一批", first, len(seeds))
}

func (a *App) discoverSnapshot(tab DiscoverTab) discoverTabState {
	if tab < 0 || tab >= discoverTabCount {
		tab = DiscoverTabHot
	}
	a.dataMu.RLock()
	st := a.discoverTabs[tab]
	if len(st.tracks) > 0 {
		st.tracks = append([]bilibili.Track(nil), st.tracks...)
	}
	a.dataMu.RUnlock()
	return st
}

func (a *App) playlistSnapshot(cat bilibili.PlaylistCategory) playlistTabState {
	if cat == "" {
		cat = bilibili.PlaylistCatFeatured
	}
	a.dataMu.RLock()
	st := a.playlistTabs[cat]
	if len(st.items) > 0 {
		st.items = append([]bilibili.PlaylistItem(nil), st.items...)
	}
	a.dataMu.RUnlock()
	return st
}

func (a *App) discoverSubtitle(tab DiscoverTab, st discoverTabState) string {
	switch tab {
	case DiscoverTabForYou:
		if st.seedSummary != "" {
			return st.seedSummary
		}
		return "根据你的红心与听歌记录推荐相似曲风，无需登录即可使用"
	case DiscoverTabHot:
		if st.page > 1 {
			return fmt.Sprintf("B 站官方全站音乐榜（往期第 %d 批），点击刷新切换更多期数", st.page)
		}
		return "B 站官方全站音乐榜最新一期，点击即可听歌或随时切看原视频"
	case DiscoverTabNew:
		return "B 站近期上线的新歌与官方 MV"
	case DiscoverTabPlaylists:
		pst := a.playlistSnapshot(a.playlistCat.Peek())
		if pst.page > 1 {
			return fmt.Sprintf("B 站精选多 P 歌单（第 %d 批）", pst.page)
		}
		return "B 站精选多 P 歌单，已自动过滤单曲循环"
	case DiscoverTabZoneFeed:
		return "B 站新版音乐分区实时推荐，已过滤短段子，点击刷新换一批"
	default:
		return "B 站热门音乐与个性化推荐"
	}
}

// SelectDiscoverTab 切换发现页分类；若目标分类尚未加载（或「猜你喜欢」曾因无曲库为空但现在已有曲库）则自动触发加载。
func (a *App) SelectDiscoverTab(tab DiscoverTab) {
	if tab < 0 || tab >= discoverTabCount {
		return
	}
	a.discoverTab.Set(tab)
	if tab == DiscoverTabPlaylists {
		cat := a.playlistCat.Peek()
		st := a.playlistSnapshot(cat)
		if !st.loaded && !st.loading {
			go a.LoadPlaylistCategory(cat, false)
		}
		return
	}
	a.dataMu.RLock()
	st := a.discoverTabs[tab]
	a.dataMu.RUnlock()
	needLoad := !st.loaded && !st.loading
	if tab == DiscoverTabForYou && st.emptyNoSeeds && !st.loading && a.hasDiscoverSeeds() {
		needLoad = true
	}
	if needLoad {
		go a.LoadDiscoverTab(tab, false)
	}
}

// SelectPlaylistCategory 切换「推荐歌单」的风格/场景分类，未加载时自动触发拉取。
func (a *App) SelectPlaylistCategory(cat bilibili.PlaylistCategory) {
	if cat == "" {
		cat = bilibili.PlaylistCatFeatured
	}
	a.playlistCat.Set(cat)
	st := a.playlistSnapshot(cat)
	if !st.loaded && !st.loading {
		go a.LoadPlaylistCategory(cat, false)
	}
}

// LoadPlaylistCategory 加载或翻页刷新指定分类的多 P 歌单视频。
func (a *App) LoadPlaylistCategory(cat bilibili.PlaylistCategory, refresh bool) {
	if cat == "" {
		cat = bilibili.PlaylistCatFeatured
	}
	a.dataMu.Lock()
	if a.playlistTabs == nil {
		a.playlistTabs = make(map[bilibili.PlaylistCategory]playlistTabState)
	}
	st := a.playlistTabs[cat]
	if st.loading {
		a.dataMu.Unlock()
		return
	}
	st.loading = true
	st.err = ""
	nextPage := st.page
	if nextPage < 1 {
		nextPage = 1
	} else if refresh {
		nextPage = (nextPage % discoverPlaylistMaxPages) + 1
	}
	a.playlistTabs[cat] = st
	provider := a.discoverSvc
	a.dataMu.Unlock()
	a.postBump(a.discoverVer)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	items, err := provider.MusicPlaylists(ctx, cat, nextPage)

	a.dataMu.Lock()
	cur := a.playlistTabs[cat]
	cur.loading = false
	if err != nil {
		cur.err = fmt.Sprintf("加载推荐歌单失败：%v", err)
	} else {
		cur.loaded = true
		cur.items = items
		cur.page = nextPage
	}
	a.playlistTabs[cat] = cur
	a.dataMu.Unlock()

	a.postMain(func() {
		bumpSig(a.discoverVer)
		a.discoverRefreshing.Set(false)
	})
}

// PlayMultiPPlaylist 展开多 P 歌单视频的全部分 P 并直接从第 1 首开始连播。
func (a *App) PlayMultiPPlaylist(item bilibili.PlaylistItem) {
	bv := bilibili.ExtractBVID(item.BVID)
	if bv == "" {
		return
	}
	a.dataMu.Lock()
	if a.playlistStartingBVID == bv {
		a.dataMu.Unlock()
		return
	}
	a.playlistStartingBVID = bv
	a.dataMu.Unlock()

	if item.PageCount > 0 {
		a.showToast(fmt.Sprintf("正在展开歌单（%dP）…", item.PageCount))
	} else {
		a.showToast("正在展开歌单…")
	}

	go func() {
		defer func() {
			a.dataMu.Lock()
			if a.playlistStartingBVID == bv {
				a.playlistStartingBVID = ""
			}
			a.dataMu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		detail, err := a.bili.VideoDetail(ctx, bv)
		if err != nil {
			a.postMain(func() {
				a.showToast("展开歌单失败：" + err.Error())
			})
			return
		}
		tracks := detail.ToTracks()
		if len(tracks) == 0 {
			a.postMain(func() {
				a.showToast("该歌单暂无可播放曲目")
			})
			return
		}
		a.player.PlayQueue(tracks, 0)
	}()
}

// formatCompactCount 将收藏/播放数格式化为简短中文热度（如 14.6万 / 8011）。
func formatCompactCount(n int) string {
	switch {
	case n >= 100000000:
		return fmt.Sprintf("%.1f亿", float64(n)/100000000)
	case n >= 10000:
		return fmt.Sprintf("%.1f万", float64(n)/10000)
	case n > 0:
		return fmt.Sprintf("%d", n)
	default:
		return ""
	}
}

// LoadDiscover 加载当前激活发现页分类（保留原入口名供启动引导调用）。
func (a *App) LoadDiscover() {
	a.LoadDiscoverTab(a.discoverTab.Peek(), false)
}

// RefreshDiscover 强制刷新当前发现页分类（热歌榜翻页、音乐区换新批次、猜你喜欢重抽种子）。
func (a *App) RefreshDiscover() {
	a.LoadDiscoverTab(a.discoverTab.Peek(), true)
}

// LoadDiscoverTab 加载或刷新指定发现页分类。
func (a *App) LoadDiscoverTab(tab DiscoverTab, refresh bool) {
	if tab == DiscoverTabPlaylists {
		a.LoadPlaylistCategory(a.playlistCat.Peek(), refresh)
		return
	}
	if tab < 0 || tab >= discoverTabCount {
		tab = DiscoverTabHot
	}

	a.dataMu.Lock()
	st := &a.discoverTabs[tab]
	if st.loading {
		a.dataMu.Unlock()
		return
	}
	st.loading = true
	st.err = ""
	nextPage := st.page
	if nextPage < 1 {
		nextPage = 1
	} else if refresh {
		switch tab {
		case DiscoverTabHot:
			nextPage = (nextPage % discoverHotMaxPages) + 1
		case DiscoverTabZoneFeed:
			nextPage++
		}
	}
	prevSeeds := st.lastSeeds
	provider := a.discoverSvc
	a.dataMu.Unlock()
	a.postBump(a.discoverVer)

	var (
		tracks       []bilibili.Track
		err          error
		emptyNoSeeds bool
		seedSummary  string
		usedSeeds    map[string]struct{}
	)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	switch tab {
	case DiscoverTabForYou:
		tracks, seedSummary, usedSeeds, emptyNoSeeds, err = a.loadForYouTracks(ctx, provider, prevSeeds)
	case DiscoverTabHot:
		tracks, err = provider.MusicHotRank(ctx, nextPage)
	case DiscoverTabNew:
		tracks, err = provider.MusicNewReleases(ctx)
	case DiscoverTabZoneFeed:
		tracks, err = provider.MusicZoneFeed(ctx, nextPage)
	}

	a.dataMu.Lock()
	st = &a.discoverTabs[tab]
	st.loading = false
	if err != nil {
		st.err = fmt.Sprintf("加载音乐推荐失败：%v", err)
	} else {
		st.loaded = true
		st.emptyNoSeeds = emptyNoSeeds
		st.tracks = tracks
		st.page = nextPage
		if tab == DiscoverTabForYou {
			st.seedSummary = seedSummary
			st.lastSeeds = usedSeeds
		}
	}
	a.dataMu.Unlock()

	a.postMain(func() {
		bumpSig(a.discoverVer)
		a.discoverRefreshing.Set(false)
	})
}

func (a *App) loadForYouTracks(ctx context.Context, provider discoverProvider, prevSeeds map[string]struct{}) ([]bilibili.Track, string, map[string]struct{}, bool, error) {
	pool := a.collectDiscoverSeedPool()
	if len(pool) == 0 {
		return nil, "", nil, true, nil
	}
	seeds := sampleDiscoverSeeds(pool, prevSeeds, discoverForYouSeeds)
	seedSet := make(map[string]struct{}, len(seeds))
	for _, s := range seeds {
		seedSet[s.BVID] = struct{}{}
	}

	results := make([][]bilibili.Track, len(seeds))
	errs := make([]error, len(seeds))
	var wg sync.WaitGroup
	for i, seed := range seeds {
		wg.Add(1)
		go func(idx int, bvid string) {
			defer wg.Done()
			results[idx], errs[idx] = provider.RelatedTracks(ctx, bvid)
		}(i, seed.BVID)
	}
	wg.Wait()

	// 轮询交错合并多种子推荐结果，兼顾多样性并排除种子自身与重复 BVID。
	seen := make(map[string]struct{}, len(seedSet)+discoverForYouMaxLen)
	for bv := range seedSet {
		seen[bv] = struct{}{}
	}
	merged := make([]bilibili.Track, 0, discoverForYouMaxLen)
	maxLen := 0
	for _, list := range results {
		if len(list) > maxLen {
			maxLen = len(list)
		}
	}
	for pos := 0; pos < maxLen && len(merged) < discoverForYouMaxLen; pos++ {
		for _, list := range results {
			if pos >= len(list) || len(merged) >= discoverForYouMaxLen {
				break
			}
			tr := list[pos]
			if tr.BVID == "" {
				continue
			}
			if _, dup := seen[tr.BVID]; dup {
				continue
			}
			seen[tr.BVID] = struct{}{}
			merged = append(merged, tr)
		}
	}
	if len(merged) == 0 {
		for _, e := range errs {
			if e != nil {
				return nil, "", seedSet, false, e
			}
		}
	}
	return merged, formatDiscoverSeedSummary(seeds), seedSet, false, nil
}
