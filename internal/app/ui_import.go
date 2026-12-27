package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"mybilibili/internal/bilibili"
	"mybilibili/internal/library"
	"mybilibili/internal/plimport"
)

const (
	importFilterAll       = 0
	importFilterMatched   = 1
	importFilterReview    = 2
	importFilterUnmatched = 3
)

type importRowState struct {
	Result  plimport.MatchResult
	Checked bool
}

type importSummary struct {
	Total       int
	Done        int
	Matched     int
	Review      int
	Unmatched   int
	Error       int
	Pending     int
	SelectedCnt int
}

func summarizeImportRows(rows []importRowState) importSummary {
	var st importSummary
	st.Total = len(rows)
	for _, r := range rows {
		switch r.Result.Status {
		case plimport.MatchMatched:
			st.Matched++
			st.Done++
		case plimport.MatchReview:
			st.Review++
			st.Done++
		case plimport.MatchUnmatched:
			st.Unmatched++
			st.Done++
		case plimport.MatchError:
			st.Error++
			st.Done++
		default:
			st.Pending++
		}
		if r.Checked && r.Result.Selected != nil {
			st.SelectedCnt++
		}
	}
	return st
}

func importStatusColors(dark bool) (okFg, okBg, warnFg, warnBg s.Color) {
	if dark {
		ok := s.Hex("#34D399")
		warn := s.Hex("#FBBF24")
		return ok, ok.Alpha(0.15), warn, warn.Alpha(0.16)
	}
	ok := s.Hex("#15803D")
	warn := s.Hex("#B45309")
	return ok, ok.Alpha(0.11), warn, warn.Alpha(0.12)
}

func (a *App) detectClipboardPlaylist() string {
	if a.isHeadless {
		return ""
	}
	clip := strings.TrimSpace(mygo.Clipboard.ReadText())
	if clip == "" || !plimport.IsExternalPlaylistURL(clip) {
		return ""
	}
	return clip
}

// OpenImportPage 打开跨平台歌单导入页（保留后台进行中的匹配进度；若当前为空态则单次检测剪贴板歌单链接）。
func (a *App) OpenImportPage() {
	cur := a.page.Peek()
	if cur != PageImport {
		a.prevPage = cur
	}
	a.dataMu.RLock()
	hasSession := a.importSource != nil || a.importParsing
	a.dataMu.RUnlock()
	if !hasSession && strings.TrimSpace(a.importInput.Peek()) == "" {
		if clip := a.detectClipboardPlaylist(); clip != "" {
			a.importClipDetected.Set(clip)
		} else {
			a.importClipDetected.Set("")
		}
	} else {
		a.importClipDetected.Set("")
	}
	a.page.Set(PageImport)
}

// OpenImportWithInput 跳转至导入页并填入指定内容，autoParse 为 true 时立即开始解析与匹配。
func (a *App) OpenImportWithInput(raw string, autoParse bool) {
	cur := a.page.Peek()
	if cur != PageImport {
		a.prevPage = cur
	}
	a.PauseImportMatching()
	a.dataMu.Lock()
	a.importSource = nil
	a.importItems = nil
	a.importParseErr = ""
	a.importPausedByRateLimit = false
	a.importPauseNote = ""
	a.dataMu.Unlock()

	a.importClipDetected.Set("")
	a.importInput.Set(strings.TrimSpace(raw))
	a.page.Set(PageImport)
	bumpSig(a.importVer)
	if autoParse && strings.TrimSpace(raw) != "" {
		a.ParseImportInput("")
	}
}

// CloseImportPage 从导入页返回上一页（若后台仍在匹配则保持进度不中断）。
func (a *App) CloseImportPage() {
	if a.prevPage != "" && a.prevPage != PageImport {
		a.page.Set(a.prevPage)
		return
	}
	a.page.Set(PageDiscover)
}

// PasteClipboardToImport 从系统剪贴板读取文本并填入导入框。
func (a *App) PasteClipboardToImport() {
	clip := strings.TrimSpace(mygo.Clipboard.ReadText())
	if clip == "" {
		a.showToast("剪贴板里还没有内容")
		return
	}
	a.importClipDetected.Set("")
	a.importInput.Set(clip)
	det := plimport.DetectInput(clip)
	if det.Kind == plimport.InputURL && det.Platform != plimport.PlatformUnknown || det.Kind == plimport.InputKugouCode {
		a.ParseImportInput("")
		return
	}
	a.showToast("已粘贴到输入框")
}

// PickImportFile 桌面端弹出原生文件选择器读取 .txt / .csv / .m3u / .m3u8 歌单文件。
func (a *App) PickImportFile() {
	if a.isHeadless || runtime.GOOS == "android" {
		return
	}
	a.winMu.RLock()
	parent := a.win
	a.winMu.RUnlock()

	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent: parent,
			Title:  "选择歌单文件（TXT / CSV / M3U）",
			Filters: []mygo.FileFilter{
				{Name: "歌单文件 (*.txt, *.csv, *.m3u, *.m3u8)", Extensions: []string{"txt", "csv", "m3u", "m3u8"}},
			},
		})
		if err != nil || len(paths) == 0 {
			return
		}
		p := paths[0]
		info, statErr := os.Stat(p)
		if statErr != nil {
			a.showToast("读取文件失败：" + statErr.Error())
			return
		}
		if info.Size() > 5<<20 {
			a.showToast("文件超过 5 MB，请拆分为更小的歌单文件")
			return
		}
		raw, readErr := os.ReadFile(p)
		if readErr != nil {
			a.showToast("读取文件失败：" + readErr.Error())
			return
		}
		base := strings.TrimSuffix(filepath.Base(p), filepath.Ext(p))
		content := string(raw)
		a.postMain(func() {
			a.importClipDetected.Set("")
			a.importInput.Set(content)
			a.ParseImportInput(base)
		})
	}()
}

// ResetImportSource 清空当前解析会话回到输入态，方便导入另一张歌单。
func (a *App) ResetImportSource() {
	a.PauseImportMatching()
	a.CloseImportSwapModal()
	a.dataMu.Lock()
	a.importParsing = false
	a.importParseErr = ""
	a.importSource = nil
	a.importItems = nil
	a.importPausedByRateLimit = false
	a.importPauseNote = ""
	a.dataMu.Unlock()
	a.importFilter.Set(importFilterAll)
	bumpSig(a.importVer)
}

// ParseImportInput 解析当前输入框内容；成功后进入预览匹配工作区并自动开始逐首匹配 B 站视频。
func (a *App) ParseImportInput(defaultName string) {
	raw := strings.TrimSpace(a.importInput.Peek())
	if raw == "" {
		a.showToast("请先粘贴歌单链接、歌单码或曲目文本")
		return
	}

	a.PauseImportMatching()
	a.CloseImportSwapModal()

	opts := plimport.ParseOptions{
		PlatformHint:    a.importNumericPlat.Peek(),
		SwapArtistTitle: a.importSwapArtist.Peek(),
		DefaultName:     strings.TrimSpace(defaultName),
	}

	a.dataMu.Lock()
	a.importParseSeq++
	seq := a.importParseSeq
	a.importParsing = true
	a.importParseErr = ""
	a.importPausedByRateLimit = false
	a.importPauseNote = ""
	a.dataMu.Unlock()
	a.importClipDetected.Set("")
	bumpSig(a.importVer)

	parser := a.importParser
	if parser == nil {
		parser = plimport.NewParser()
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
		defer cancel()
		pl, err := parser.Parse(ctx, raw, opts)
		a.postMain(func() {
			a.dataMu.Lock()
			if seq != a.importParseSeq {
				a.dataMu.Unlock()
				return
			}
			a.importParsing = false
			if err != nil {
				a.importParseErr = err.Error()
				a.dataMu.Unlock()
				bumpSig(a.importVer)
				return
			}
			rows := make([]importRowState, len(pl.Tracks))
			for i, tr := range pl.Tracks {
				rows[i] = importRowState{
					Result: plimport.MatchResult{
						Source:      tr,
						Status:      plimport.MatchPending,
						SelectedIdx: -1,
						DuplicateOf: -1,
					},
				}
			}
			a.importSource = pl
			a.importItems = rows
			a.importParseErr = ""
			a.dataMu.Unlock()

			name := strings.TrimSpace(pl.Name)
			if name == "" {
				name = "导入的歌单"
			}
			a.importPlaylistName.Set(name)
			a.importFilter.Set(importFilterAll)
			if a.importTargetMode.Peek() == 1 && a.importTargetPlID.Peek() == "" {
				if pls := a.store.Playlists(); len(pls) > 0 {
					a.importTargetPlID.Set(pls[0].ID)
				}
			}
			bumpSig(a.importVer)
			a.StartImportMatching(false)
		})
	}()
}

// StartImportMatching 开始或继续匹配待处理（或仅重试失败/未匹配）的外部歌单曲目。
func (a *App) StartImportMatching(retryFailedOnly bool) {
	a.dataMu.Lock()
	if a.importMatching {
		a.dataMu.Unlock()
		return
	}
	if len(a.importItems) == 0 {
		a.dataMu.Unlock()
		return
	}
	var queue []int
	for i := range a.importItems {
		st := a.importItems[i].Result.Status
		if retryFailedOnly {
			if st == plimport.MatchUnmatched || st == plimport.MatchError {
				a.importItems[i].Result.Status = plimport.MatchPending
				a.importItems[i].Result.Err = ""
				queue = append(queue, i)
			}
		} else {
			if st == plimport.MatchPending || st == plimport.MatchRunning || st == plimport.MatchError {
				a.importItems[i].Result.Status = plimport.MatchPending
				a.importItems[i].Result.Err = ""
				queue = append(queue, i)
			}
		}
	}
	if len(queue) == 0 {
		a.dataMu.Unlock()
		a.showToast("所有曲目都已完成匹配")
		return
	}

	ctx, cancel := context.WithCancel(context.Background())
	a.importMatchCancel = cancel
	a.importMatching = true
	a.importPausedByRateLimit = false
	a.importPauseNote = ""
	a.importMatchStartedAt = time.Now()
	a.importMatchDoneInRun = 0
	seq := a.importParseSeq
	a.dataMu.Unlock()
	bumpSig(a.importVer)

	matcher := a.importMatcher
	if matcher == nil {
		matcher = plimport.NewMatcher(a.bili, nil)
	}

	go func() {
		defer cancel()
		consecutiveRisk := 0
		for pos, idx := range queue {
			if ctx.Err() != nil {
				break
			}
			if pos > 0 {
				if err := matcher.WaitPace(ctx); err != nil {
					break
				}
			}

			var src plimport.SourceTrack
			valid := false
			a.dataMu.Lock()
			if seq == a.importParseSeq && idx >= 0 && idx < len(a.importItems) {
				a.importItems[idx].Result.Status = plimport.MatchRunning
				src = a.importItems[idx].Result.Source
				valid = true
			}
			a.dataMu.Unlock()
			if !valid {
				break
			}
			a.postBump(a.importVer)

			res, err := matcher.MatchOne(ctx, src)
			if errors.Is(err, context.Canceled) {
				a.dataMu.Lock()
				if seq == a.importParseSeq && idx < len(a.importItems) && a.importItems[idx].Result.Status == plimport.MatchRunning {
					a.importItems[idx].Result.Status = plimport.MatchPending
				}
				a.dataMu.Unlock()
				break
			}

			hitRisk := errors.Is(err, bilibili.ErrRiskControl)
			if hitRisk {
				consecutiveRisk++
			} else {
				consecutiveRisk = 0
			}

			pauseNow := consecutiveRisk >= 2
			a.dataMu.Lock()
			if seq != a.importParseSeq || idx >= len(a.importItems) {
				a.dataMu.Unlock()
				break
			}
			a.importItems[idx].Result = res
			a.importItems[idx].Checked = res.Selected != nil && (res.Status == plimport.MatchMatched || res.Status == plimport.MatchReview)
			a.importMatchDoneInRun++
			a.refreshImportDuplicatesLocked()
			if pauseNow {
				a.importPausedByRateLimit = true
				a.importPauseNote = "连续触发 B 站搜索频率限制，已自动暂停匹配。可稍等片刻后点击「继续匹配」，或先保存已匹配的曲目。"
			}
			a.dataMu.Unlock()
			a.postBump(a.importVer)

			if pauseNow {
				break
			}
		}

		a.dataMu.Lock()
		if seq == a.importParseSeq {
			a.importMatching = false
			a.importMatchCancel = nil
		}
		a.postBump(a.importVer)
		a.dataMu.Unlock()
	}()
}

// PauseImportMatching 暂停正在进行的 B 站批量匹配（已完成的条目全部保留）。
func (a *App) PauseImportMatching() {
	a.dataMu.Lock()
	cancel := a.importMatchCancel
	a.importMatchCancel = nil
	a.importMatching = false
	for i := range a.importItems {
		if a.importItems[i].Result.Status == plimport.MatchRunning {
			a.importItems[i].Result.Status = plimport.MatchPending
		}
	}
	a.dataMu.Unlock()
	if cancel != nil {
		cancel()
	}
	bumpSig(a.importVer)
}

func (a *App) refreshImportDuplicatesLocked() {
	results := make([]plimport.MatchResult, len(a.importItems))
	for i := range a.importItems {
		results[i] = a.importItems[i].Result
	}
	plimport.MarkBatchDuplicates(results)
	for i := range a.importItems {
		prevDup := a.importItems[i].Result.DuplicateOf
		a.importItems[i].Result.DuplicateOf = results[i].DuplicateOf
		// 首次检测到与更早条目撞到同一 B 站视频时默认取消勾选，避免重复入库（用户仍可手动改选或换源）
		if prevDup < 0 && results[i].DuplicateOf >= 0 {
			a.importItems[i].Checked = false
		}
	}
}

// ToggleImportRowChecked 切换单条导入曲目的勾选状态。
func (a *App) ToggleImportRowChecked(idx int) {
	a.dataMu.Lock()
	if idx >= 0 && idx < len(a.importItems) && a.importItems[idx].Result.Selected != nil {
		a.importItems[idx].Checked = !a.importItems[idx].Checked
	}
	a.dataMu.Unlock()
	bumpSig(a.importVer)
}

// SelectAllMatchedImport 批量全选或取消全选所有已有 B 站匹配结果（且非重复）的曲目。
func (a *App) SelectAllMatchedImport(checked bool) {
	a.dataMu.Lock()
	for i := range a.importItems {
		if a.importItems[i].Result.Selected == nil {
			a.importItems[i].Checked = false
			continue
		}
		if checked && a.importItems[i].Result.DuplicateOf >= 0 {
			a.importItems[i].Checked = false
			continue
		}
		a.importItems[i].Checked = checked
	}
	a.dataMu.Unlock()
	bumpSig(a.importVer)
}

// AuditionImportTrack 试听或暂停单首候选 B 站视频，不离开当前导入核对界面。
func (a *App) AuditionImportTrack(tr bilibili.Track) {
	if tr.BVID == "" {
		return
	}
	snap := a.player.Snapshot()
	if isCurrentTrack(snap.Track, tr) {
		a.player.TogglePlayPause()
		return
	}
	a.player.PlaySingle(tr)
}

// OpenImportSwapModal 打开单首曲目的「换源 / 手动搜索匹配」浮层（优先秒展缓存的前 8 候选，零等待）。
func (a *App) OpenImportSwapModal(idx int) {
	a.dataMu.Lock()
	if idx < 0 || idx >= len(a.importItems) {
		a.dataMu.Unlock()
		return
	}
	item := a.importItems[idx]
	a.importSwapIndex = idx
	a.importSwapSearching = false
	a.importSwapErr = ""
	a.importSwapCandidates = append([]plimport.MatchCandidate(nil), item.Result.Candidates...)
	a.importSwapPartBVID = ""
	a.importSwapParts = nil
	a.importSwapPartsLoading = false
	q := plimport.BuildPrimaryQuery(item.Result.Source)
	a.dataMu.Unlock()

	a.importSwapSearchInput.Set(q)
	a.importSwapModalOpen.Set(true)
	bumpSig(a.importSwapVer)

	// 若此前未搜出任何缓存候选，自动帮用户触发一次手动搜索
	if len(item.Result.Candidates) == 0 && q != "" {
		a.SearchImportSwapCandidates(q)
	}
}

// CloseImportSwapModal 关闭换源浮层。
func (a *App) CloseImportSwapModal() {
	a.importSwapModalOpen.Set(false)
	a.dataMu.Lock()
	a.importSwapIndex = -1
	a.importSwapSearching = false
	a.importSwapPartBVID = ""
	a.importSwapParts = nil
	a.importSwapPartsLoading = false
	a.dataMu.Unlock()
}

// SearchImportSwapCandidates 在换源浮层中用自定义关键词重新检索 B 站候选视频。
func (a *App) SearchImportSwapCandidates(keyword string) {
	keyword = strings.TrimSpace(keyword)
	if keyword == "" {
		return
	}
	a.dataMu.Lock()
	idx := a.importSwapIndex
	if idx < 0 || idx >= len(a.importItems) {
		a.dataMu.Unlock()
		return
	}
	src := a.importItems[idx].Result.Source
	a.importSwapSeq++
	seq := a.importSwapSeq
	a.importSwapSearching = true
	a.importSwapErr = ""
	a.importSwapPartBVID = ""
	a.importSwapParts = nil
	a.dataMu.Unlock()
	bumpSig(a.importSwapVer)

	var searcher plimport.BiliSearcher = a.bili
	if a.importSwapSearcher != nil {
		searcher = a.importSwapSearcher
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		videos, _, err := searcher.SearchMatchCandidates(ctx, keyword, 1)
		a.postMain(func() {
			a.dataMu.Lock()
			if seq != a.importSwapSeq {
				a.dataMu.Unlock()
				return
			}
			a.importSwapSearching = false
			if err != nil {
				a.importSwapErr = err.Error()
			} else {
				a.importSwapCandidates = plimport.RankCandidates(src, videos)
				if len(a.importSwapCandidates) == 0 {
					a.importSwapErr = "未搜到相关 B 站视频，试试精简歌名或只搜歌手名"
				}
			}
			a.dataMu.Unlock()
			bumpSig(a.importSwapVer)
		})
	}()
}

// ExpandImportSwapParts 展开指定候选视频的分 P 列表，方便从多 P 合集中精准选定某一分 P。
func (a *App) ExpandImportSwapParts(cand plimport.MatchCandidate) {
	bvid := strings.TrimSpace(cand.Track.BVID)
	if bvid == "" {
		return
	}
	a.dataMu.Lock()
	if a.importSwapPartBVID == bvid && !a.importSwapPartsLoading {
		a.importSwapPartBVID = ""
		a.importSwapParts = nil
		a.dataMu.Unlock()
		bumpSig(a.importSwapVer)
		return
	}
	a.importSwapPartBVID = bvid
	a.importSwapParts = nil
	a.importSwapPartsLoading = true
	a.dataMu.Unlock()
	bumpSig(a.importSwapVer)

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		detail, err := a.bili.VideoDetail(ctx, bvid)
		a.postMain(func() {
			a.dataMu.Lock()
			if a.importSwapPartBVID != bvid {
				a.dataMu.Unlock()
				return
			}
			a.importSwapPartsLoading = false
			if err == nil && len(detail.Pages) > 0 {
				tracks := make([]bilibili.Track, 0, len(detail.Pages))
				total := len(detail.Pages)
				for _, pg := range detail.Pages {
					tracks = append(tracks, bilibili.Track{
						BVID:       detail.BVID,
						AID:        detail.AID,
						CID:        pg.CID,
						Title:      detail.Title,
						PartTitle:  pg.Part,
						Artist:     detail.Artist,
						ArtistMID:  detail.ArtistMID,
						CoverURL:   detail.CoverURL,
						Duration:   pg.Duration,
						Page:       pg.Page,
						TotalPages: total,
						Source:     "歌单导入",
					})
				}
				a.importSwapParts = tracks
			}
			a.dataMu.Unlock()
			bumpSig(a.importSwapVer)
		})
	}()
}

// SelectImportSwapTrack 将换源浮层中选定的 B 站视频（或具体分 P）应用到当前曲目并关闭浮层。
func (a *App) SelectImportSwapTrack(tr bilibili.Track) {
	a.dataMu.Lock()
	idx := a.importSwapIndex
	if idx >= 0 && idx < len(a.importItems) {
		picked := tr
		a.importItems[idx].Result.Selected = &picked
		a.importItems[idx].Result.Status = plimport.MatchMatched
		a.importItems[idx].Result.ConfidenceReason = "已手动确认"
		a.importItems[idx].Result.Err = ""
		a.importItems[idx].Checked = true
		if len(a.importSwapCandidates) > 0 {
			a.importItems[idx].Result.Candidates = append([]plimport.MatchCandidate(nil), a.importSwapCandidates...)
		}
		a.refreshImportDuplicatesLocked()
	}
	a.dataMu.Unlock()
	a.CloseImportSwapModal()
	bumpSig(a.importVer)
	a.showToast("已更换匹配视频")
}

// CopyUnmatchedImportTracks 将所有未匹配或失败的曲目复制为「歌名 - 歌手」文本清单。
func (a *App) CopyUnmatchedImportTracks() {
	a.dataMu.RLock()
	results := make([]plimport.MatchResult, len(a.importItems))
	for i := range a.importItems {
		results[i] = a.importItems[i].Result
	}
	a.dataMu.RUnlock()

	txt := plimport.FormatUnmatchedLines(results)
	if txt == "" {
		a.showToast("没有未匹配的曲目")
		return
	}
	mygo.Clipboard.WriteText(txt)
	lines := len(strings.Split(txt, "\n"))
	a.showToast(fmt.Sprintf("已复制 %d 首未匹配曲目到剪贴板", lines))
}

// SaveImportedPlaylist 按原歌单顺序保存所有已勾选的匹配曲目（新建本地歌单或追加至已有歌单），
// 并为网易云来源曲目一次性自动绑定对应的网易云歌曲 ID（歌词与评论即刻精准生效）。
func (a *App) SaveImportedPlaylist() {
	a.dataMu.RLock()
	src := a.importSource
	items := append([]importRowState(nil), a.importItems...)
	a.dataMu.RUnlock()

	if src == nil || len(items) == 0 {
		a.showToast("没有可保存的导入曲目")
		return
	}

	tracks := make([]bilibili.Track, 0, len(items))
	bindings := make(map[string]library.NetEaseBinding)
	metaOverrides := make(map[string]library.TrackMetaOverride)
	skippedUnmatched := 0
	for _, item := range items {
		if !item.Checked || item.Result.Selected == nil || item.Result.Selected.BVID == "" {
			skippedUnmatched++
			continue
		}
		tr := *item.Result.Selected
		tracks = append(tracks, tr)
		k := tr.Key()
		if k != "" {
			srcTitle := strings.TrimSpace(item.Result.Source.Title)
			srcArtist := strings.TrimSpace(item.Result.Source.Artist)
			if srcTitle != "" || srcArtist != "" {
				metaOverrides[k] = library.TrackMetaOverride{
					Title:  srcTitle,
					Artist: srcArtist,
					Source: "import",
				}
			}
			if src.Platform == plimport.PlatformNetEase && item.Result.Source.ID != "" {
				bindings[k] = library.NetEaseBinding{
					SongID: item.Result.Source.ID,
					Title:  srcTitle,
					Artist: srcArtist,
				}
			}
		}
	}
	if len(tracks) == 0 {
		a.showToast("请至少勾选 1 首已匹配的曲目")
		return
	}

	// 若仍在匹配中，先暂停以免后台继续消耗额度
	a.PauseImportMatching()

	mode := a.importTargetMode.Peek()
	var targetPlID string
	var msg string

	if mode == 1 {
		targetID := strings.TrimSpace(a.importTargetPlID.Peek())
		if targetID == "" {
			if pls := a.store.Playlists(); len(pls) > 0 {
				targetID = pls[0].ID
			}
		}
		pl, ok := a.playlistByID(targetID)
		if !ok {
			a.showToast("请先选择要添加到的已有歌单")
			return
		}
		added, dupSkipped, err := a.store.AddTracksToPlaylist(pl.ID, tracks)
		if err != nil {
			a.showToast("保存失败：" + err.Error())
			return
		}
		targetPlID = pl.ID
		if dupSkipped > 0 {
			msg = fmt.Sprintf("已向「%s」添加 %d 首（跳过 %d 首重复）", pl.Name, added, dupSkipped)
		} else {
			msg = fmt.Sprintf("已向「%s」添加 %d 首曲目", pl.Name, added)
		}
	} else {
		name := strings.TrimSpace(a.importPlaylistName.Peek())
		if name == "" {
			name = strings.TrimSpace(src.Name)
		}
		if name == "" {
			name = "导入的歌单"
		}
		pl, err := a.store.CreatePlaylist(name, tracks)
		if err != nil {
			a.showToast("创建歌单失败：" + err.Error())
			return
		}
		targetPlID = pl.ID
		if skippedUnmatched > 0 {
			msg = fmt.Sprintf("已导入歌单「%s」（%d 首，跳过 %d 首未选/未匹配）", pl.Name, len(pl.Tracks), skippedUnmatched)
		} else {
			msg = fmt.Sprintf("已导入歌单「%s」（共 %d 首）", pl.Name, len(pl.Tracks))
		}
	}

	if len(bindings) > 0 {
		_ = a.store.SetNetEaseBindings(bindings, false)
	}
	if len(metaOverrides) > 0 {
		_ = a.store.SetTrackMetaOverrides(metaOverrides, false)
	}

	bumpSig(a.libraryVer)
	bumpSig(a.titleMetaVer)
	a.player.RefreshSystemMedia()
	a.syncTray()
	a.selectedPlaylist.Set(targetPlID)
	a.mobileLibTab.Set(2)
	a.page.Set(PagePlaylist)
	a.showToast(msg)
}

func (a *App) importProgressBadgeText() string {
	a.importVer.Get()
	a.dataMu.RLock()
	matching := a.importMatching
	st := summarizeImportRows(a.importItems)
	a.dataMu.RUnlock()
	if matching && st.Total > 0 {
		return fmt.Sprintf("%d/%d", st.Done, st.Total)
	}
	return ""
}

func (a *App) formatImportETA(doneInRun, remaining int, startedAt time.Time) string {
	if remaining <= 0 {
		return ""
	}
	perTrack := 1300 * time.Millisecond
	if doneInRun >= 2 && !startedAt.IsZero() {
		elapsed := time.Since(startedAt)
		if avg := elapsed / time.Duration(doneInRun); avg >= 400*time.Millisecond && avg <= 8*time.Second {
			perTrack = avg
		}
	}
	est := perTrack * time.Duration(remaining)
	secs := int(est.Seconds() + 0.5)
	if secs < 2 {
		return "即将完成"
	}
	if secs < 60 {
		return fmt.Sprintf("预计剩余约 %d 秒", secs)
	}
	mins := (secs + 30) / 60
	return fmt.Sprintf("预计剩余约 %d 分钟", mins)
}

// ===========================================================================
// 桌面端：跨平台歌单导入主页面
// ===========================================================================

func (a *App) renderImportPage() {
	ui.Dynamic(func() {
		a.importVer.Get()
		a.libraryVer.Get()
		pal := a.palette()

		a.dataMu.RLock()
		parsing := a.importParsing
		parseErr := a.importParseErr
		src := a.importSource
		items := append([]importRowState(nil), a.importItems...)
		matching := a.importMatching
		pausedRate := a.importPausedByRateLimit
		pauseNote := a.importPauseNote
		startedAt := a.importMatchStartedAt
		doneInRun := a.importMatchDoneInRun
		a.dataMu.RUnlock()

		// 顶部标题与返回栏
		ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center), s.Gap(12), s.Wrap(true)).Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(220), s.Gap(4)).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(10)).Children(func() {
					ui.Button("← 返回").Key("import-back").OnClick(func() {
						a.CloseImportPage()
					})
					ui.Text("导入外部歌单").Style(pageHeadingStyle)
				})
				ui.Text("支持网易云、QQ 音乐、酷狗、酷我、汽水、Spotify、Apple Music 分享链接与文本 / CSV / M3U 文件").Style(pageSubheadingStyle)
			})
			if src != nil {
				ui.Button("更换来源").Key("import-reset").OnClick(func() {
					a.ResetImportSource()
				})
			}
		})

		// 剪贴板歌单链接快捷横幅
		if clip := a.importClipDetected.Get(); clip != "" && src == nil && !parsing {
			det := plimport.DetectInput(clip)
			ui.Row().Style(
				s.Width(s.Fill),
				s.Padding(12, 16),
				s.Radius(12),
				s.Background(pal.AccentSoft),
				s.Align(s.Center),
				s.Justify(s.SpaceBetween),
				s.Gap(12),
				s.Wrap(true),
			).Children(func() {
				ui.Column().Style(s.Grow(1), s.MinWidth(180), s.Gap(2)).Children(func() {
					ui.Text("检测到剪贴板中的外部歌单链接").Style(s.FontSize(13.5), s.FontWeight(700), s.TextColor(pal.Accent))
					ui.Text(det.Summary).Style(s.FontSize(12), s.TextColor(pal.TextSecondary), s.SingleLine(true))
				})
				ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
					ui.PrimaryButton("立即识别导入").Key("import-clip-use").OnClick(func() {
						a.importInput.Set(clip)
						a.importClipDetected.Set("")
						a.ParseImportInput("")
					})
					ui.Button("忽略").Key("import-clip-ignore").OnClick(func() {
						a.importClipDetected.Set("")
					})
				})
			})
		}

		// 阶段 1：输入与解析卡片
		if src == nil {
			a.renderDesktopImportInputCard(pal, parsing, parseErr)
			return
		}

		// 阶段 2：歌单配置、匹配进度与逐曲审核工作区
		a.renderDesktopImportWorkspace(pal, src, items, matching, pausedRate, pauseNote, startedAt, doneInRun)
	})
}

func (a *App) renderDesktopImportInputCard(pal Palette, parsing bool, parseErr string) {
	ui.Column().Style(s.Width(s.Fill), s.Padding(20), s.Gap(14), deskCard16).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center), s.Gap(10), s.Wrap(true)).Children(func() {
			ui.Text("粘贴歌单链接、分享文案或曲目清单").Style(s.FontSize(15), s.FontWeight(700), s.TextColor(pal.Text))
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Button("").Key("import-paste-btn").Label("粘贴剪贴板").Children(func() {
					ui.Icon(iconClipboard).Style(s.Width(13.5), s.Height(13.5))
					ui.Text("粘贴剪贴板").Style(s.SingleLine(true))
				}).OnClick(func() {
					a.PasteClipboardToImport()
				})
				if !a.isHeadless && runtime.GOOS != "android" {
					ui.Button("").Key("import-file-btn").Label("导入文件").Children(func() {
						ui.Icon(iconFileText).Style(s.Width(13.5), s.Height(13.5))
						ui.Text("导入文件 (.txt/.csv/.m3u)").Style(s.SingleLine(true))
					}).OnClick(func() {
						a.PickImportFile()
					})
				}
			})
		})

		ta := ui.TextArea(a.importInput).
			Placeholder("直接粘贴网易云 / QQ 音乐 / 酷狗 / 酷我 / 汽水 / Spotify / Apple Music 分享文案或链接、酷狗码；\n或每行输入一首「歌名 - 歌手」…").
			Lines(4, 7)
		ta.Key("import-input").Label("歌单链接或曲目文本").Style(s.Width(s.Fill))

		// 实时输入识别状态与渐进式选项（仅在有歧义或纯文本时出现）
		ui.Dynamic(func() {
			raw := a.importInput.Get()
			swapOn := a.importSwapArtist.Get()
			curPlat := a.importNumericPlat.Get()
			det := plimport.DetectInput(raw)
			if det.Kind == plimport.InputEmpty {
				ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Wrap(true)).Children(func() {
					for _, tag := range []string{"网易云音乐", "QQ 音乐", "汽水音乐", "酷狗 / 酷狗码", "酷我音乐", "Spotify", "Apple Music", "TXT / CSV / M3U"} {
						ui.Box().Style(s.Padding(3, 9), s.Radius(999), s.Background(pal.SurfaceRaised)).Children(func() {
							ui.Text(tag).Style(s.FontSize(11.5), s.TextColor(pal.TextSecondary), s.NoWrap(true))
						})
					}
				})
				return
			}

			ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
				badgeBg := pal.AccentSoft
				badgeFg := pal.Accent
				if det.Kind == plimport.InputURL && det.Platform == plimport.PlatformUnknown {
					badgeBg = pal.Danger.Alpha(0.14)
					badgeFg = pal.Danger
				}
				ui.Row().Style(s.Align(s.Center), s.Gap(10), s.Wrap(true)).Children(func() {
					ui.Box().Style(s.Padding(4, 10), s.Radius(999), s.Background(badgeBg)).Children(func() {
						ui.Text(det.Summary).Style(s.FontSize(12), s.FontWeight(600), s.TextColor(badgeFg), s.NoWrap(true))
					})
					if det.Kind == plimport.InputText {
						orderLbl := "顺序：歌名 - 歌手（点此互换）"
						if swapOn {
							orderLbl = "顺序：歌手 - 歌名（点此互换）"
						}
						deskChip(orderLbl, swapOn, pal).Key("import-swap-order").OnClick(func() {
							a.importSwapArtist.Set(!a.importSwapArtist.Peek())
						})
					}
				})

				// 仅在纯数字 ID 存在平台歧义时渐进显露平台选择器
				if det.Kind == plimport.InputAmbiguousNumeric {
					ui.Row().Style(s.Align(s.Center), s.Gap(8), s.Wrap(true)).Children(func() {
						ui.Text("选择数字 ID 来源：").Style(s.FontSize(12.5), s.TextColor(pal.TextSecondary))
						for _, p := range plimport.NumericPlatformChoices() {
							plat := p
							lbl := plat.Label()
							if plat == plimport.PlatformKugou {
								lbl = "酷狗码"
							}
							deskChip(lbl, curPlat == plat, pal).Key("import-num-plat-" + string(plat)).OnClick(func() {
								a.importNumericPlat.Set(plat)
							})
						}
					})
				}
			})
		})

		if parseErr != "" {
			ui.Row().Style(s.Width(s.Fill), s.Padding(10, 12), s.Radius(10), s.Background(pal.Danger.Alpha(0.12)), s.Align(s.Center), s.Gap(8)).Children(func() {
				ui.Icon(iconAlertTriangle).Style(s.Width(15), s.Height(15), s.TextColor(pal.Danger), s.NoShrink(true))
				ui.Text(parseErr).Style(s.FontSize(12.5), s.TextColor(pal.Danger), s.Grow(1), s.MinWidth(0))
			})
		}

		ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center), s.Gap(12), s.Wrap(true)).Children(func() {
			ui.Text("提示：请先确认源平台歌单已设为公开；匹配结果支持试听、一键换源与部分保存").Style(s.FontSize(12), s.TextColor(pal.TextMuted), s.Grow(1), s.MinWidth(180))
			ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
				if parsing {
					loadingNotice("正在解析歌单…", pal.TextSecondary, pal.Accent)
				} else {
					ui.PrimaryButton("解析并匹配 B 站曲目").Key("import-parse-go").OnClick(func() {
						a.ParseImportInput("")
					})
				}
			})
		})
	})
}

func (a *App) renderDesktopImportWorkspace(
	pal Palette,
	src *plimport.SourcePlaylist,
	items []importRowState,
	matching bool,
	pausedRate bool,
	pauseNote string,
	startedAt time.Time,
	doneInRun int,
) {
	st := summarizeImportRows(items)
	okFg, okBg, warnFg, warnBg := importStatusColors(pal.Dark)
	pls := a.store.Playlists()
	targetMode := a.importTargetMode.Get()
	curTargetPlID := a.importTargetPlID.Get()
	if targetMode == 1 && len(pls) == 0 {
		targetMode = 0
	}
	if curTargetPlID == "" && len(pls) > 0 {
		curTargetPlID = pls[0].ID
	}

	// 1. 歌单头与保存目标卡片（两行清晰结构：首行来源信息 + 目标切换，次行名称/目标歌单 + 主保存按钮，宽/窄屏均无错位悬空）
	ui.Column().Style(s.Width(s.Fill), s.Padding(18), s.Gap(12), deskCard16).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(10), s.Wrap(true)).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(8), s.Wrap(true)).Children(func() {
				ui.Box().Style(s.Padding(2.5, 8), s.Radius(6), s.Background(pal.AccentSoft)).Children(func() {
					ui.Text(src.Platform.Label()).Style(s.FontSize(11.5), s.FontWeight(700), s.TextColor(pal.Accent), s.NoWrap(true))
				})
				meta := fmt.Sprintf("共 %d 首", len(items))
				if src.Creator != "" {
					meta = fmt.Sprintf("创建者：%s · 共 %d 首", src.Creator, len(items))
				}
				ui.Text(meta).Style(s.FontSize(12.5), s.TextColor(pal.TextSecondary), s.SingleLine(true))
			})
			if len(pls) > 0 {
				deskSpringSegmented(
					"import-dst-mode",
					[]string{"新建歌单", "添加到已有"},
					func() int { return a.importTargetMode.Get() },
					a.palette,
					false,
					func(i int) {
						a.importTargetMode.Set(i)
						if i == 1 && a.importTargetPlID.Peek() == "" && len(pls) > 0 {
							a.importTargetPlID.Set(pls[0].ID)
						}
					},
				).Style(s.Width(190))
			}
		})

		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(12), s.Wrap(true)).Children(func() {
			if targetMode == 0 {
				ui.Row().Style(s.Grow(1), s.MinWidth(220), s.Align(s.Center), s.Gap(8)).Children(func() {
					ui.Text("歌单名称").Style(s.FontSize(12.5), s.FontWeight(600), s.TextColor(pal.TextSecondary), s.NoWrap(true))
					inp := ui.TextInput(a.importPlaylistName).Placeholder("输入新建歌单名称…")
					inp.Key("import-pl-name").Label("导入歌单名称").Style(s.Grow(1), s.MinWidth(140), s.MaxWidth(380))
				})
			} else {
				curID := curTargetPlID
				ui.Row().Style(s.Grow(1), s.MinWidth(220), s.Align(s.Center), s.Gap(6), s.Wrap(true)).Children(func() {
					ui.Text("添加到：").Style(s.FontSize(12.5), s.FontWeight(600), s.TextColor(pal.TextSecondary), s.NoWrap(true))
					for _, pl := range pls {
						cur := pl
						deskChip(fmt.Sprintf("%s (%d)", cur.Name, len(cur.Tracks)), curID == cur.ID, pal).Key("import-dst-" + cur.ID).OnClick(func() {
							a.importTargetPlID.Set(cur.ID)
						})
					}
				})
			}

			saveLbl := fmt.Sprintf("保存已选 (%d 首)", st.SelectedCnt)
			btn := ui.PrimaryButton(saveLbl).Key("import-save-btn").OnClick(func() {
				a.SaveImportedPlaylist()
			})
			if st.SelectedCnt == 0 {
				btn.Disabled(true)
			}
		})

		if src.Warning != "" {
			ui.Row().Style(s.Width(s.Fill), s.Padding(8, 12), s.Radius(9), s.Background(warnBg), s.Align(s.Center), s.Gap(8)).Children(func() {
				ui.Icon(iconAlertTriangle).Style(s.Width(14), s.Height(14), s.TextColor(warnFg), s.NoShrink(true))
				ui.Text(src.Warning).Style(s.FontSize(12), s.TextColor(warnFg), s.Grow(1), s.MinWidth(0))
			})
		}

		// 匹配进度条与操作控制（原子短语不词中折行，术语统一为“已匹配 / 待确认 / 未匹配”）
		frac := float32(0)
		if st.Total > 0 {
			frac = float32(st.Done) / float32(st.Total)
		}
		ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
			ui.Box().Style(s.Width(s.Fill), s.Height(6), s.Radius(3), s.Background(pal.SurfaceRaised), s.Overflow(s.Clip)).Children(func() {
				ui.Box().Style(
					s.Width(s.Percent(frac*100)),
					s.Height(s.Fill),
					s.Radius(3),
					s.Background(pal.Accent),
				)
			})
			ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center), s.Gap(10), s.Wrap(true)).Children(func() {
				segments := []string{
					fmt.Sprintf("进度 %d/%d", st.Done, st.Total),
					fmt.Sprintf("已匹配 %d", st.Matched),
					fmt.Sprintf("待确认 %d", st.Review),
					fmt.Sprintf("未匹配 %d", st.Unmatched+st.Error),
				}
				if matching {
					if eta := a.formatImportETA(doneInRun, st.Pending, startedAt); eta != "" {
						segments = append(segments, eta)
					}
				}
				ui.Row().Style(s.Align(s.Center), s.Gap(6), s.Wrap(true)).Children(func() {
					if matching {
						loadingNotice("", pal.TextSecondary, pal.Accent)
					}
					for si, seg := range segments {
						if si > 0 {
							ui.Text("·").Style(s.FontSize(12.5), s.TextColor(pal.TextMuted), s.NoWrap(true))
						}
						ui.Text(seg).Style(s.FontSize(12.5), s.FontFeatures("tnum"), s.TextColor(pal.TextSecondary), s.NoWrap(true))
					}
				})

				ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Wrap(true)).Children(func() {
					if matching {
						ui.Button("暂停匹配").Key("import-pause").OnClick(func() {
							a.PauseImportMatching()
						})
					} else {
						if st.Pending > 0 {
							ui.PrimaryButton(fmt.Sprintf("继续匹配 (%d)", st.Pending)).Key("import-resume").OnClick(func() {
								a.StartImportMatching(false)
							})
						}
						if failCnt := st.Unmatched + st.Error; failCnt > 0 {
							ui.Button(fmt.Sprintf("仅重试失败 (%d)", failCnt)).Key("import-retry-failed").OnClick(func() {
								a.StartImportMatching(true)
							})
							ui.Button("复制未匹配").Key("import-copy-unmatched").OnClick(func() {
								a.CopyUnmatchedImportTracks()
							})
						}
					}
				})
			})
		})

		if pausedRate && pauseNote != "" {
			ui.Row().Style(s.Width(s.Fill), s.Padding(10, 12), s.Radius(10), s.Background(warnBg), s.Align(s.Center), s.Gap(8)).Children(func() {
				ui.Icon(iconAlertTriangle).Style(s.Width(15), s.Height(15), s.TextColor(warnFg), s.NoShrink(true))
				ui.Text(pauseNote).Style(s.FontSize(12.5), s.TextColor(warnFg), s.Grow(1), s.MinWidth(0))
			})
		}
	})

	// 2. 筛选胶囊与批量勾选栏
	curFilter := a.importFilter.Get()
	ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center), s.Gap(10), s.Wrap(true)).Children(func() {
		ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Wrap(true)).Children(func() {
			deskChip(fmt.Sprintf("全部 (%d)", st.Total), curFilter == importFilterAll, pal).Key("import-flt-all").OnClick(func() {
				a.importFilter.Set(importFilterAll)
			})
			deskChip(fmt.Sprintf("已匹配 (%d)", st.Matched), curFilter == importFilterMatched, pal).Key("import-flt-matched").OnClick(func() {
				a.importFilter.Set(importFilterMatched)
			})
			deskChip(fmt.Sprintf("待确认 (%d)", st.Review), curFilter == importFilterReview, pal).Key("import-flt-review").OnClick(func() {
				a.importFilter.Set(importFilterReview)
			})
			deskChip(fmt.Sprintf("未匹配 (%d)", st.Unmatched+st.Error), curFilter == importFilterUnmatched, pal).Key("import-flt-unmatched").OnClick(func() {
				a.importFilter.Set(importFilterUnmatched)
			})
		})

		ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Button("全选已匹配").Key("import-check-all").OnClick(func() {
				a.SelectAllMatchedImport(true)
			})
			ui.Button("清空勾选").Key("import-check-none").OnClick(func() {
				a.SelectAllMatchedImport(false)
			})
		})
	})

	// 3. 逐曲匹配结果审核列表
	visibleIdx := make([]int, 0, len(items))
	for i, it := range items {
		if matchesImportFilter(it.Result.Status, curFilter) {
			visibleIdx = append(visibleIdx, i)
		}
	}
	if len(visibleIdx) == 0 {
		ui.Column().Style(s.Width(s.Fill), s.Padding(28), s.Align(s.Center), deskCard14).Children(func() {
			ui.Text("当前筛选下没有曲目").Style(s.FontSize(13.5), s.TextColor(pal.TextMuted))
		})
		return
	}

	ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
		for _, idx := range visibleIdx {
			a.renderDesktopImportRow(idx, items[idx], pal, okFg, okBg, warnFg, warnBg)
		}
	})
}

func matchesImportFilter(st plimport.MatchStatus, flt int) bool {
	switch flt {
	case importFilterMatched:
		return st == plimport.MatchMatched
	case importFilterReview:
		return st == plimport.MatchReview
	case importFilterUnmatched:
		return st == plimport.MatchUnmatched || st == plimport.MatchError
	default:
		return true
	}
}

func (a *App) renderDesktopImportRow(idx int, item importRowState, pal Palette, okFg, okBg, warnFg, warnBg s.Color) {
	res := item.Result
	canCheck := res.Selected != nil

	ui.Row().Key(fmt.Sprintf("imp-row-%d", idx)).Style(
		s.Width(s.Fill),
		s.Padding(10, 14),
		s.Gap(12),
		s.Align(s.Center),
		deskCard14,
	).Children(func() {
		// 勾选框
		chk := ui.ButtonBase().Key(fmt.Sprintf("imp-chk-%d", idx)).FocusRing(false).
			Label(fmt.Sprintf("勾选 %s", res.Source.Title)).
			Checked(item.Checked).
			Style(
				s.Width(20),
				s.Height(20),
				s.Radius(6),
				s.HitSlop(6),
				s.NoShrink(true),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.Cursor(s.CursorPointer),
				s.BorderWidth(1.5),
			)
		if !canCheck {
			chk.Disabled(true)
			chk.Style(s.Background(pal.SurfaceRaised), s.BorderColor(pal.TextMuted.Alpha(0.50)))
		} else if item.Checked {
			chk.Style(s.Background(pal.Accent), s.BorderColor(pal.Accent), s.TextColor(colorWhite))
		} else {
			chk.Style(s.Background(s.Transparent), s.BorderColor(pal.TextMuted))
		}
		chk.Children(func() {
			if item.Checked && canCheck {
				ui.Icon(iconCheck).Style(s.Width(13), s.Height(13))
			}
		})
		chk.OnClick(func() {
			a.ToggleImportRowChecked(idx)
		})

		// 序号
		ui.Textf("%02d", idx+1).Style(s.Width(24), s.FontSize(12), s.FontFeatures("tnum"), s.TextColor(pal.TextMuted), s.NoShrink(true))

		// 源曲目 + 匹配到的 B 站视频双行信息（窄屏下状态胶囊自动换行，保证曲名完整与 B 站时长常显）
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4)).Children(func() {
			// 第一行：原歌单曲目 + 原时长 + 状态徽章（窄屏时徽章组自然折至下一行，不挤压歌名）
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8), s.Wrap(true)).Children(func() {
				ui.Row().Style(s.Grow(1), s.MinWidth(180), s.Align(s.Center), s.Gap(8)).Children(func() {
					srcLine := res.Source.Title
					if res.Source.Artist != "" {
						srcLine += " · " + res.Source.Artist
					}
					ui.Text(srcLine).Style(s.FontSize(13.5), s.FontWeight(700), s.TextColor(pal.Text), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
					if res.Source.DurationSec > 0 {
						ui.Text(formatSeconds(res.Source.DurationSec)).Style(s.FontSize(11.5), s.FontFeatures("tnum"), s.TextColor(pal.TextMuted), s.NoWrap(true))
					}
				})
				ui.Row().Style(s.Align(s.Center), s.Gap(6), s.Wrap(true)).Children(func() {
					renderImportStatusPill(res, pal, okFg, okBg, warnFg, warnBg)
					if res.DuplicateOf >= 0 {
						ui.Box().Style(s.Padding(2, 6), s.Radius(5), s.Background(warnBg), s.NoShrink(true)).Children(func() {
							ui.Textf("与 #%02d 重复", res.DuplicateOf+1).Style(s.FontSize(10.5), s.FontWeight(600), s.TextColor(warnFg), s.NoWrap(true))
						})
					}
				})
			})

			// 第二行：匹配到的 B 站目标视频（右侧常驻单行时长，不被长标题截掉）
			if res.Selected != nil {
				sel := *res.Selected
				biliTitle := fmt.Sprintf("B站：%s · UP：%s", sel.DisplayTitle(), sel.Artist)
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
					ui.Text(biliTitle).Style(s.FontSize(12), s.TextColor(pal.TextSecondary), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
					if sel.Duration > 0 {
						ui.Text(formatSeconds(sel.Duration)).Style(s.FontSize(11.5), s.FontFeatures("tnum"), s.TextColor(pal.TextMuted), s.NoWrap(true))
					}
				})
			} else {
				note := "等待匹配 B 站视频…"
				switch res.Status {
				case plimport.MatchRunning:
					note = "正在搜索 B 站匹配视频…"
				case plimport.MatchUnmatched:
					note = "未找到可信匹配"
					if res.ConfidenceReason != "" {
						note += "（" + res.ConfidenceReason + "）"
					}
				case plimport.MatchError:
					note = "匹配失败：" + res.Err
				}
				ui.Text(note).Style(s.FontSize(12), s.TextColor(pal.TextMuted), s.SingleLine(true))
			}
		})

		// 右侧操作：试听 + 换源/手动搜索
		ui.Row().Style(s.Gap(6), s.Align(s.Center), s.NoShrink(true)).Children(func() {
			if res.Selected != nil {
				sel := *res.Selected
				iconButtonDyn(
					func() *ui.SVG {
						a.playerVer.Get()
						snap := a.player.Snapshot()
						if isCurrentTrack(snap.Track, sel) && snap.Playing {
							return iconPause
						}
						return iconPlay
					},
					14,
					func() s.Color {
						a.playerVer.Get()
						if isCurrentTrack(a.player.Snapshot().Track, sel) {
							return a.palette().Accent
						}
						return a.palette().TextSecondary
					},
					func() string { return "试听 " + res.Source.Title },
				).Key(fmt.Sprintf("imp-play-%d", idx)).OnClick(func() {
					a.AuditionImportTrack(sel)
				})
			}

			swapText := "换源"
			if res.Selected == nil {
				swapText = "手动搜"
			}
			ui.Button(swapText).Key(fmt.Sprintf("imp-swap-%d", idx)).Label(fmt.Sprintf("%s %s", swapText, res.Source.Title)).OnClick(func() {
				a.OpenImportSwapModal(idx)
			})
		})
	})
}

func renderImportStatusPill(res plimport.MatchResult, pal Palette, okFg, okBg, warnFg, warnBg s.Color) {
	var text string
	var fg, bg s.Color
	switch res.Status {
	case plimport.MatchMatched:
		text = "已匹配"
		fg, bg = okFg, okBg
	case plimport.MatchReview:
		text = "待确认"
		if res.ConfidenceReason != "" {
			text = "待确认 · " + res.ConfidenceReason
		}
		fg, bg = warnFg, warnBg
	case plimport.MatchUnmatched:
		text = "未匹配"
		fg, bg = pal.Danger, pal.Danger.Alpha(0.14)
	case plimport.MatchError:
		text = "失败"
		fg, bg = pal.Danger, pal.Danger.Alpha(0.14)
	case plimport.MatchRunning:
		text = "匹配中"
		fg, bg = pal.Accent, pal.AccentSoft
	default:
		text = "待处理"
		fg, bg = pal.TextMuted, pal.SurfaceRaised
	}
	ui.Box().Style(s.Padding(2, 7), s.Radius(5), s.Background(bg), s.NoShrink(true)).Children(func() {
		ui.Text(text).Style(s.FontSize(10.5), s.FontWeight(600), s.TextColor(fg), s.NoWrap(true))
	})
}

// ===========================================================================
// 桌面端：换源 / 手动搜索匹配弹窗（原生 DialogBase Overlay）
// ===========================================================================

func (a *App) renderDesktopImportSwapModal() {
	c := ui.Current()
	ui.DialogBase(a.importSwapModalOpen, func(backdrop, panel ui.Element) {
		backdrop.Style(s.Background(tokOverlay))

		cardAttrs := []s.Attr{
			s.Width(func() float32 {
				winW := c.Size().Get().Width
				if winW > 0 && winW-28 < 600 {
					return max(float32(300), winW-28)
				}
				return 600
			}),
			s.MaxHeight(func() float32 {
				winH := c.Size().Get().Height
				if winH > 0 && winH-72 < 560 {
					return max(float32(320), winH-72)
				}
				return 560
			}),
			s.Padding(20),
			s.Gap(12),
			deskCard16,
			s.Shadow(s.BoxShadow{X: 0, Y: 20, Blur: 56, Spread: -8, Color: s.RGBA(0, 0, 0, 0.36)}),
		}
		if !a.isHeadless {
			cardAttrs = append(cardAttrs,
				s.Enter(s.Y(14), s.Scale(0.96), s.Opacity(0.45)),
				s.Exit(s.Y(10), s.Scale(0.96), s.Opacity(0)),
				ui.Animate(&ui.Transition{Animation: ui.Animation{Spring: vaulSheetSpring}, Pose: true, Opacity: true}),
			)
		}
		panel.Key("desk-import-swap-card").Style(cardAttrs...)

		ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
				ui.Text(func() string {
					a.importSwapVer.Get()
					a.dataMu.RLock()
					defer a.dataMu.RUnlock()
					if a.importSwapIndex >= 0 && a.importSwapIndex < len(a.importItems) {
						return "更换匹配视频 · " + a.importItems[a.importSwapIndex].Result.Source.Title
					}
					return "更换匹配视频"
				}).Style(s.FontSize(16), s.FontWeight(700), s.TextColor(tokText), s.SingleLine(true))
				ui.Text(func() string {
					a.importSwapVer.Get()
					a.dataMu.RLock()
					defer a.dataMu.RUnlock()
					if a.importSwapIndex >= 0 && a.importSwapIndex < len(a.importItems) {
						src := a.importItems[a.importSwapIndex].Result.Source
						if src.DurationSec > 0 {
							return fmt.Sprintf("原曲：%s · %s", src.Artist, formatSeconds(src.DurationSec))
						}
						if src.Artist != "" {
							return "原曲歌手：" + src.Artist
						}
					}
					return "选择下方候选视频，或输入更短关键词重搜 B 站"
				}).Style(s.FontSize(12), s.TextColor(tokTextMuted), s.SingleLine(true))
			})
			iconButtonDyn(
				func() *ui.SVG { return iconClose },
				15,
				func() s.Color { return a.palette().TextSecondary },
				func() string { return "关闭" },
			).Key("import-swap-close").Style(s.Margin(0, -6, 0, 0)).OnClick(func() {
				a.CloseImportSwapModal()
			})
		})

		ui.Row().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
			inp := ui.TextInput(a.importSwapSearchInput).Placeholder("输入 B 站搜索关键词…").OnSubmit(func() {
				a.SearchImportSwapCandidates(a.importSwapSearchInput.Peek())
			})
			inp.Key("import-swap-input").Label("B 站换源搜索词").Style(s.Grow(1))
			ui.PrimaryButton("搜索 B 站").Key("import-swap-go").OnClick(func() {
				a.SearchImportSwapCandidates(a.importSwapSearchInput.Peek())
			})
		})

		ui.Dynamic(func() {
			a.importSwapVer.Get()
			pal := a.palette()
			a.dataMu.RLock()
			searching := a.importSwapSearching
			errMsg := a.importSwapErr
			cands := append([]plimport.MatchCandidate(nil), a.importSwapCandidates...)
			partBVID := a.importSwapPartBVID
			parts := append([]bilibili.Track(nil), a.importSwapParts...)
			partsLoading := a.importSwapPartsLoading
			var curBVID string
			var curCID int64
			if a.importSwapIndex >= 0 && a.importSwapIndex < len(a.importItems) && a.importItems[a.importSwapIndex].Result.Selected != nil {
				curBVID = a.importItems[a.importSwapIndex].Result.Selected.BVID
				curCID = a.importItems[a.importSwapIndex].Result.Selected.CID
			}
			a.dataMu.RUnlock()

			if searching {
				loadingNotice("正在搜索 B 站候选视频…", pal.TextMuted, pal.Accent)
				return
			}
			if errMsg != "" && len(cands) == 0 {
				ui.Text(errMsg).Style(s.FontSize(13), s.TextColor(pal.TextMuted))
				return
			}
			if len(cands) == 0 {
				ui.Text("暂无候选视频，请修改关键词后点击「搜索 B 站」").Style(s.FontSize(13), s.TextColor(pal.TextMuted))
				return
			}

			ui.ScrollView().Key("desk-import-swap-scroll").Style(
				s.Height(func() float32 {
					winH := c.Size().Get().Height
					modalMaxH := float32(560)
					if winH > 0 && winH-72 < modalMaxH {
						modalMaxH = max(float32(320), winH-72)
					}
					capH := min(float32(370), max(float32(160), modalMaxH-165))
					estH := float32(len(cands))*68 + 12
					if partBVID != "" {
						estH += 160
					}
					return min(capH, max(float32(108), estH))
				}),
				s.Width(s.Fill),
			).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
					for i, cand := range cands {
						cand := cand
						selected := cand.Track.BVID == curBVID && curCID == 0
						bg := pal.Canvas
						if selected {
							bg = pal.AccentSoft
						}
						ui.Column().Key(fmt.Sprintf("imp-cand-%d-%s", i, cand.Track.BVID)).Style(
							s.Width(s.Fill),
							s.Padding(10, 12),
							s.Radius(10),
							s.Gap(8),
							s.Background(bg),
						).Children(func() {
							ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(10)).Children(func() {
								ui.Box().Style(s.Width(52), s.Height(36), s.NoShrink(true)).Children(func() {
									a.renderFixedCover(
										cand.Track.CoverURL,
										16,
										func() s.Color { return a.palette().TextMuted },
										func() s.Color { return a.palette().SurfaceRaised },
										s.Radius(6),
									)
								})
								ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
									ui.Text(cand.Track.Title).Style(s.FontSize(13.5), s.FontWeight(600), s.TextColor(pal.Text), s.SingleLine(true))
									meta := fmt.Sprintf("UP：%s · %s", cand.Track.Artist, formatSeconds(cand.Track.Duration))
									if cand.TypeName != "" && !strings.Contains(cand.Reason, cand.TypeName) {
										meta += " · " + cand.TypeName
									}
									if cand.Reason != "" {
										meta += " · " + cand.Reason
									}
									ui.Text(meta).Style(s.FontSize(11.5), s.TextColor(pal.TextMuted), s.SingleLine(true))
								})
								ui.Row().Style(s.Gap(6), s.Align(s.Center), s.NoShrink(true)).Children(func() {
									iconButtonDyn(
										func() *ui.SVG {
											a.playerVer.Get()
											snap := a.player.Snapshot()
											if isCurrentTrack(snap.Track, cand.Track) && snap.Playing {
												return iconPause
											}
											return iconPlay
										},
										13,
										func() s.Color { return a.palette().TextSecondary },
										func() string { return "试听候选 " + cand.Track.Title },
									).Key(fmt.Sprintf("imp-cand-play-%d", i)).OnClick(func() {
										a.AuditionImportTrack(cand.Track)
									})
									ui.Button("分P").Key(fmt.Sprintf("imp-cand-parts-%d", i)).OnClick(func() {
										a.ExpandImportSwapParts(cand)
									})
									ui.PrimaryButton("选用").Key(fmt.Sprintf("imp-cand-pick-%d", i)).OnClick(func() {
										a.SelectImportSwapTrack(cand.Track)
									})
								})
							})

							if partBVID == cand.Track.BVID {
								if partsLoading {
									loadingNotice("正在加载视频分 P…", pal.TextMuted, pal.Accent)
								} else if len(parts) <= 1 {
									ui.Text("该视频为单 P，直接点击右侧「选用」即可").Style(s.FontSize(11.5), s.TextColor(pal.TextMuted))
								} else {
									ui.Column().Style(s.Width(s.Fill), s.Padding(4, 0, 0, 12), s.Gap(4)).Children(func() {
										for pi, pt := range parts {
											pt := pt
											row := ui.ButtonBase().Key(fmt.Sprintf("imp-part-%d-%d", i, pi)).FocusRing(false).
												Label(fmt.Sprintf("选用分P %s", pt.DisplayTitle())).
												Style(
													s.Width(s.Fill),
													s.Padding(6, 10),
													s.Radius(7),
													s.Background(pal.SurfaceRaised),
													s.Hover(s.Background(pal.Hover)),
													s.Cursor(s.CursorPointer),
												)
											row.Children(func() {
												ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center), s.Gap(8)).Children(func() {
													ui.Textf("P%d · %s", pt.Page, pt.DisplayTitle()).Style(s.FontSize(12), s.TextColor(pal.Text), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
													ui.Text(formatSeconds(pt.Duration)).Style(s.FontSize(11.5), s.FontFeatures("tnum"), s.TextColor(pal.TextMuted), s.NoWrap(true))
												})
											})
											row.OnClick(func() {
												a.SelectImportSwapTrack(pt)
											})
										}
									})
								}
							}
						})
					}
				})
			})
		})
	})
}

// ===========================================================================
// 移动端：跨平台歌单导入全页 + 换源底部抽屉
// ===========================================================================

func (a *App) renderMobileImportPage() {
	c := ui.Current()
	ui.Dynamic(func() {
		a.importVer.Get()
		a.libraryVer.Get()
		mp := a.mobilePalette()

		a.dataMu.RLock()
		parsing := a.importParsing
		parseErr := a.importParseErr
		src := a.importSource
		items := append([]importRowState(nil), a.importItems...)
		matching := a.importMatching
		pausedRate := a.importPausedByRateLimit
		pauseNote := a.importPauseNote
		startedAt := a.importMatchStartedAt
		doneInRun := a.importMatchDoneInRun
		a.dataMu.RUnlock()

		// 顶部导航栏
		ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center), s.Gap(8)).Children(func() {
			mobActionPill(nil, "← 返回", mp.SurfaceRaised, mp.Text, 32).Key("mob-import-back").OnClick(func() {
				c.Blur()
				a.CloseImportPage()
			})
			ui.Text("导入外部歌单").Style(s.FontSize(16.5), s.FontWeight(700), s.TextColor(mp.Text), s.SingleLine(true))
			if src != nil {
				mobActionPill(nil, "重选", mp.SurfaceRaised, mp.TextSub, 32).Key("mob-import-reset").OnClick(func() {
					a.ResetImportSource()
				})
			} else {
				ui.Box().Style(s.Width(72))
			}
		})

		// 剪贴板歌单链接快捷横幅
		if clip := a.importClipDetected.Get(); clip != "" && src == nil && !parsing {
			det := plimport.DetectInput(clip)
			ui.Column().Style(s.Width(s.Fill), s.Padding(12, 14), s.Radius(14), s.Background(mp.AccentSoft), s.Gap(8)).Children(func() {
				ui.Text("检测到剪贴板歌单链接").Style(s.FontSize(13.5), s.FontWeight(700), s.TextColor(mp.Accent))
				ui.Text(det.Summary).Style(s.FontSize(12), s.TextColor(mp.TextSub), s.SingleLine(true))
				ui.Row().Style(s.Gap(8)).Children(func() {
					mobActionPill(nil, "立即识别导入", mp.Accent, colorWhite, 34).Key("mob-import-clip-use").Style(s.Grow(1)).OnClick(func() {
						a.importInput.Set(clip)
						a.importClipDetected.Set("")
						a.ParseImportInput("")
					})
					mobActionPill(nil, "忽略", mp.Surface, mp.TextSub, 34).Key("mob-import-clip-ignore").OnClick(func() {
						a.importClipDetected.Set("")
					})
				})
			})
		}

		if src == nil {
			a.renderMobileImportInputCard(mp, parsing, parseErr)
			return
		}

		a.renderMobileImportWorkspace(mp, src, items, matching, pausedRate, pauseNote, startedAt, doneInRun)
	})
}

func (a *App) renderMobileImportInputCard(mp mobilePalette, parsing bool, parseErr string) {
	c := ui.Current()
	ui.Column().Style(s.Width(s.Fill), s.Padding(14), s.Gap(12), mobCardStyle(mp, 16)).Children(func() {
		ui.Text("支持网易云、QQ 音乐、酷狗/酷狗码、酷我、汽水、Spotify、Apple Music 分享文案或每行「歌名 - 歌手」").Style(s.FontSize(12.5), s.TextColor(mp.TextSub))

		ui.Box().Style(
			s.Width(s.Fill),
			s.Padding(10, 12),
			s.Radius(12),
			s.Background(mp.SurfaceRaised),
		).Children(func() {
			ta := ui.TextAreaBase(a.importInput).
				Placeholder("粘贴分享文案、歌单链接、酷狗码或「歌名 - 歌手」…").
				Lines(4, 7)
			ta.Key("mob-import-input").Label("歌单链接或曲目文本").FocusRing(false).Style(
				s.Width(s.Fill),
				s.FontSize(13.5),
				s.TextColor(mp.Text),
			)
		})

		ui.Dynamic(func() {
			raw := a.importInput.Get()
			curPlat := a.importNumericPlat.Get()
			swapOn := a.importSwapArtist.Get()
			det := plimport.DetectInput(raw)
			if det.Kind == plimport.InputEmpty {
				return
			}
			ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
				badgeBg := mp.AccentSoft
				badgeFg := mp.Accent
				if det.Kind == plimport.InputURL && det.Platform == plimport.PlatformUnknown {
					badgeBg = mp.Danger.Alpha(0.14)
					badgeFg = mp.Danger
				}
				ui.Box().Style(s.Padding(4, 10), s.Radius(999), s.Background(badgeBg)).Children(func() {
					ui.Text(det.Summary).Style(s.FontSize(11.5), s.FontWeight(600), s.TextColor(badgeFg))
				})
				if det.Kind == plimport.InputAmbiguousNumeric {
					ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Wrap(true)).Children(func() {
						for _, p := range plimport.NumericPlatformChoices() {
							plat := p
							lbl := plat.Label()
							if plat == plimport.PlatformKugou {
								lbl = "酷狗码"
							}
							mobChip(lbl, curPlat == plat, mp).Key("mob-import-num-" + string(plat)).OnClick(func() {
								a.importNumericPlat.Set(plat)
							})
						}
					})
				}
				if det.Kind == plimport.InputText {
					orderLbl := "顺序：歌名 - 歌手（互换）"
					if swapOn {
						orderLbl = "顺序：歌手 - 歌名（互换）"
					}
					mobChip(orderLbl, swapOn, mp).Key("mob-import-swap-order").OnClick(func() {
						a.importSwapArtist.Set(!a.importSwapArtist.Peek())
					})
				}
			})
		})

		if parseErr != "" {
			ui.Box().Style(s.Width(s.Fill), s.Padding(10, 12), s.Radius(10), s.Background(mp.Danger.Alpha(0.12))).Children(func() {
				ui.Text(parseErr).Style(s.FontSize(12.5), s.TextColor(mp.Danger))
			})
		}

		ui.Row().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
			mobActionPill(iconClipboard, "粘贴剪贴板", mp.SurfaceRaised, mp.Text, 40).Key("mob-import-paste").OnClick(func() {
				a.PasteClipboardToImport()
			})
			if parsing {
				ui.Row().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
					loadingNotice("正在解析…", mp.TextSub, mp.Accent)
				})
			} else {
				mobActionPill(nil, "解析并匹配", mp.Accent, colorWhite, 40).Key("mob-import-parse-go").Style(s.Grow(1)).OnClick(func() {
					c.Blur()
					a.ParseImportInput("")
				})
			}
		})
	})
}

func (a *App) renderMobileImportWorkspace(
	mp mobilePalette,
	src *plimport.SourcePlaylist,
	items []importRowState,
	matching bool,
	pausedRate bool,
	pauseNote string,
	startedAt time.Time,
	doneInRun int,
) {
	c := ui.Current()
	st := summarizeImportRows(items)
	okFg, okBg, warnFg, warnBg := importStatusColors(mp.Dark)
	pls := a.store.Playlists()
	targetMode := a.importTargetMode.Get()
	curTargetPlID := a.importTargetPlID.Get()
	if targetMode == 1 && len(pls) == 0 {
		targetMode = 0
	}
	if curTargetPlID == "" && len(pls) > 0 {
		curTargetPlID = pls[0].ID
	}

	// 1. 歌单信息 + 进度 + 保存卡片
	ui.Column().Style(s.Width(s.Fill), s.Padding(14), s.Gap(10), mobCardStyle(mp, 16)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Box().Style(s.Padding(2.5, 8), s.Radius(6), s.Background(mp.AccentSoft)).Children(func() {
				ui.Text(src.Platform.Label()).Style(s.FontSize(11), s.FontWeight(700), s.TextColor(mp.Accent), s.NoWrap(true))
			})
			ui.Textf("共 %d 首 · 已选 %d 首", st.Total, st.SelectedCnt).Style(s.FontSize(12), s.FontFeatures("tnum"), s.TextColor(mp.TextSub), s.NoWrap(true))
		})

		if len(pls) > 0 {
			mobSegmentedControl(
				"mob-import-dst",
				[]string{"新建歌单", "添加到已有"},
				func() int { return a.importTargetMode.Get() },
				a.mobilePalette,
				func(i int) {
					a.importTargetMode.Set(i)
					if i == 1 && a.importTargetPlID.Peek() == "" && len(pls) > 0 {
						a.importTargetPlID.Set(pls[0].ID)
					}
				},
			)
		}

		if targetMode == 0 {
			ui.Row().Style(s.Width(s.Fill), s.Height(40), s.Padding(0, 12), s.Radius(10), s.Background(mp.SurfaceRaised), s.Align(s.Center)).Children(func() {
				inp := ui.TextInputBase(a.importPlaylistName).Placeholder("输入新建歌单名称…")
				inp.Key("mob-import-pl-name").Label("导入歌单名称").FocusRing(false).Style(s.FontSize(13.5), s.TextColor(mp.Text), s.Grow(1), s.MinWidth(0))
			})
		} else {
			curID := curTargetPlID
			ui.ScrollView().Style(s.Direction(s.Horizontal), s.Overflow(s.ScrollX), s.Width(s.Fill), s.Gap(6)).Key("mob-import-dst-strip").Children(func() {
				for _, pl := range pls {
					cur := pl
					mobChip(fmt.Sprintf("%s (%d)", cur.Name, len(cur.Tracks)), curID == cur.ID, mp).Key("mob-imp-dst-" + cur.ID).OnClick(func() {
						a.importTargetPlID.Set(cur.ID)
					})
				}
			})
		}

		if src.Warning != "" {
			ui.Box().Style(s.Width(s.Fill), s.Padding(8, 10), s.Radius(8), s.Background(warnBg)).Children(func() {
				ui.Text(src.Warning).Style(s.FontSize(11.5), s.TextColor(warnFg))
			})
		}

		frac := float32(0)
		if st.Total > 0 {
			frac = float32(st.Done) / float32(st.Total)
		}
		ui.Box().Style(s.Width(s.Fill), s.Height(5), s.Radius(2.5), s.Background(mp.SurfaceRaised)).Children(func() {
			ui.Box().Style(s.Width(s.Percent(frac*100)), s.Height(s.Fill), s.Radius(2.5), s.Background(mp.Accent))
		})

		statusLine := fmt.Sprintf("进度 %d/%d · 已匹配 %d · 待确认 %d · 未匹配 %d",
			st.Done, st.Total, st.Matched, st.Review, st.Unmatched+st.Error)
		if matching {
			if eta := a.formatImportETA(doneInRun, st.Pending, startedAt); eta != "" {
				statusLine += " · " + eta
			}
		}
		ui.Text(statusLine).Style(s.FontSize(11.5), s.FontFeatures("tnum"), s.TextColor(mp.TextSub))

		if pausedRate && pauseNote != "" {
			ui.Box().Style(s.Width(s.Fill), s.Padding(8, 10), s.Radius(8), s.Background(warnBg)).Children(func() {
				ui.Text(pauseNote).Style(s.FontSize(11.5), s.TextColor(warnFg))
			})
		}

		ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Wrap(true)).Children(func() {
			if matching {
				mobActionPill(nil, "暂停匹配", mp.SurfaceRaised, mp.Text, 38).Key("mob-import-pause").OnClick(func() {
					a.PauseImportMatching()
				})
			} else if st.Pending > 0 {
				mobActionPill(nil, fmt.Sprintf("继续 (%d)", st.Pending), mp.SurfaceRaised, mp.Text, 38).Key("mob-import-resume").OnClick(func() {
					a.StartImportMatching(false)
				})
			} else if failCnt := st.Unmatched + st.Error; failCnt > 0 {
				mobActionPill(nil, fmt.Sprintf("重试失败 (%d)", failCnt), mp.SurfaceRaised, mp.Text, 38).Key("mob-import-retry").OnClick(func() {
					a.StartImportMatching(true)
				})
				mobActionPill(iconCopy, "复制未匹配", mp.SurfaceRaised, mp.TextSub, 38).Key("mob-import-copy").OnClick(func() {
					a.CopyUnmatchedImportTracks()
				})
			}

			saveBg := mp.Accent
			saveFg := colorWhite
			if st.SelectedCnt == 0 {
				saveBg = mp.SurfaceRaised
				saveFg = mp.TextMuted
			}
			saveBtn := mobActionPill(nil, fmt.Sprintf("保存已选 (%d)", st.SelectedCnt), saveBg, saveFg, 38).Key("mob-import-save").Style(s.Grow(1))
			saveBtn.OnClick(func() {
				c.Blur()
				a.SaveImportedPlaylist()
			})
		})
	})

	// 2. 横向筛选胶囊 + 独立快捷勾选行（避免胶囊行右侧截断）
	curFilter := a.importFilter.Get()
	visibleIdx := make([]int, 0, len(items))
	for i, it := range items {
		if matchesImportFilter(it.Result.Status, curFilter) {
			visibleIdx = append(visibleIdx, i)
		}
	}
	ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
		ui.ScrollView().Style(s.Direction(s.Horizontal), s.Overflow(s.ScrollX), s.Width(s.Fill), s.Gap(6)).Key("mob-import-flt-strip").Children(func() {
			mobChip(fmt.Sprintf("全部 (%d)", st.Total), curFilter == importFilterAll, mp).Key("mob-imp-flt-all").OnClick(func() {
				a.importFilter.Set(importFilterAll)
			})
			mobChip(fmt.Sprintf("已匹配 (%d)", st.Matched), curFilter == importFilterMatched, mp).Key("mob-imp-flt-ok").OnClick(func() {
				a.importFilter.Set(importFilterMatched)
			})
			mobChip(fmt.Sprintf("待确认 (%d)", st.Review), curFilter == importFilterReview, mp).Key("mob-imp-flt-rev").OnClick(func() {
				a.importFilter.Set(importFilterReview)
			})
			mobChip(fmt.Sprintf("未匹配 (%d)", st.Unmatched+st.Error), curFilter == importFilterUnmatched, mp).Key("mob-imp-flt-fail").OnClick(func() {
				a.importFilter.Set(importFilterUnmatched)
			})
		})
		ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Textf("当前显示 %d 首", len(visibleIdx)).Style(s.FontSize(11.5), s.FontFeatures("tnum"), s.TextColor(mp.TextMuted), s.NoWrap(true))
			ui.Row().Style(s.Gap(6), s.Align(s.Center), s.NoShrink(true)).Children(func() {
				mobCompactPill(nil, "全选已匹配", mp.SurfaceRaised, mp.Text).Key("mob-imp-chk-all").OnClick(func() {
					a.SelectAllMatchedImport(true)
				})
				mobCompactPill(nil, "清空勾选", mp.SurfaceRaised, mp.TextSub).Key("mob-imp-chk-none").OnClick(func() {
					a.SelectAllMatchedImport(false)
				})
			})
		})
	})

	// 3. 逐曲审核列表（无 BoxShadow / 无 Overflow(Clip)+Radius 封面包装，保障 Android 满帧滚动）
	if len(visibleIdx) == 0 {
		ui.Box().Style(s.Width(s.Fill), s.Padding(28), s.Align(s.Center), mobCardStyle(mp, 14)).Children(func() {
			ui.Text("当前筛选下没有曲目").Style(s.FontSize(13), s.TextColor(mp.TextMuted))
		})
		return
	}

	ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
		for _, idx := range visibleIdx {
			a.renderMobileImportRow(idx, items[idx], mp, okFg, okBg, warnFg, warnBg)
		}
	})
}

func (a *App) renderMobileImportRow(idx int, item importRowState, mp mobilePalette, okFg, okBg, warnFg, warnBg s.Color) {
	res := item.Result
	canCheck := res.Selected != nil
	pal := paletteFor(mp.Dark)

	ui.Column().Key(fmt.Sprintf("mob-imp-row-%d", idx)).Style(
		s.Width(s.Fill),
		s.Padding(11, 12),
		s.Gap(7),
		mobCardStyle(mp, 12),
	).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
			chk := ui.ButtonBase().Key(fmt.Sprintf("mob-imp-chk-%d", idx)).FocusRing(false).
				Label(fmt.Sprintf("勾选 %s", res.Source.Title)).
				Checked(item.Checked).
				Style(
					s.Width(20),
					s.Height(20),
					s.Radius(6),
					s.HitSlop(8),
					s.NoShrink(true),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.BorderWidth(1.5),
				)
			if !canCheck {
				chk.Disabled(true)
				chk.Style(s.Background(mp.SurfaceRaised), s.BorderColor(mp.TextMuted.Alpha(0.55)))
			} else if item.Checked {
				chk.Style(s.Background(mp.Accent), s.BorderColor(mp.Accent), s.TextColor(colorWhite))
			} else {
				chk.Style(s.Background(s.Transparent), s.BorderColor(mp.TextMuted))
			}
			chk.Children(func() {
				if item.Checked && canCheck {
					ui.Icon(iconCheck).Style(s.Width(12), s.Height(12))
				}
			})
			chk.OnClick(func() {
				a.ToggleImportRowChecked(idx)
			})

			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
				ui.Text(res.Source.Title).Style(s.FontSize(14), s.FontWeight(700), s.TextColor(mp.Text), s.SingleLine(true))
				sub := res.Source.Artist
				if res.Source.DurationSec > 0 {
					if sub != "" {
						sub += " · " + formatSeconds(res.Source.DurationSec)
					} else {
						sub = formatSeconds(res.Source.DurationSec)
					}
				}
				if sub != "" {
					ui.Text(sub).Style(s.FontSize(11.5), s.TextColor(mp.TextSub), s.SingleLine(true))
				}
			})

			ui.Row().Style(s.Align(s.Center), s.Gap(4), s.NoShrink(true)).Children(func() {
				if res.DuplicateOf >= 0 {
					ui.Box().Style(s.Padding(2, 6), s.Radius(5), s.Background(warnBg), s.NoShrink(true)).Children(func() {
						ui.Textf("重复 #%02d", res.DuplicateOf+1).Style(s.FontSize(10), s.FontWeight(600), s.TextColor(warnFg), s.NoWrap(true))
					})
				}
				renderImportStatusPill(res, pal, okFg, okBg, warnFg, warnBg)
			})
		})

		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(8)).Children(func() {
			if res.Selected != nil {
				sel := *res.Selected
				ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(5)).Children(func() {
					ui.Text("B站："+sel.DisplayTitle()).Style(s.FontSize(11.5), s.TextColor(mp.TextSub), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
					if sel.Duration > 0 {
						ui.Text(formatSeconds(sel.Duration)).Style(s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(mp.TextMuted), s.NoWrap(true), s.NoShrink(true))
					}
				})
			} else {
				note := "等待匹配…"
				switch res.Status {
				case plimport.MatchRunning:
					note = "正在搜索 B 站…"
				case plimport.MatchUnmatched:
					note = "未找到可信匹配，点击右侧手动搜"
				case plimport.MatchError:
					note = "匹配出错：" + res.Err
				}
				ui.Text(note).Style(s.FontSize(11.5), s.TextColor(mp.TextMuted), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
			}

			ui.Row().Style(s.Gap(6), s.Align(s.Center), s.NoShrink(true)).Children(func() {
				if res.Selected != nil {
					sel := *res.Selected
					mobCompactPill(iconPlay, "试听", mp.SurfaceRaised, mp.Text).Key(fmt.Sprintf("mob-imp-play-%d", idx)).OnClick(func() {
						a.AuditionImportTrack(sel)
					})
				}
				swapLbl := "换源"
				if res.Selected == nil {
					swapLbl = "手动搜"
				}
				mobCompactPill(iconSwap, swapLbl, mp.AccentSoft, mp.Accent).Key(fmt.Sprintf("mob-imp-swap-%d", idx)).OnClick(func() {
					a.OpenImportSwapModal(idx)
				})
			})
		})
	})
}

// renderMobileImportSwapSheet 移动端 Vaul 跟手换源底部抽屉。
func (a *App) renderMobileImportSwapSheet() {
	c := ui.Current()
	a.renderMobileBottomSheet(
		"mob-import-swap",
		func() string {
			a.importSwapVer.Get()
			a.dataMu.RLock()
			defer a.dataMu.RUnlock()
			if a.importSwapIndex >= 0 && a.importSwapIndex < len(a.importItems) {
				return "换源 · " + a.importItems[a.importSwapIndex].Result.Source.Title
			}
			return "更换匹配视频"
		},
		"关闭",
		0.78,
		a.mobilePalette,
		func() { a.CloseImportSwapModal() },
		func() {
			mp := a.mobilePalette()
			ui.Text(func() string {
				a.importSwapVer.Get()
				a.dataMu.RLock()
				defer a.dataMu.RUnlock()
				if a.importSwapIndex >= 0 && a.importSwapIndex < len(a.importItems) {
					src := a.importItems[a.importSwapIndex].Result.Source
					if src.DurationSec > 0 && src.Artist != "" {
						return fmt.Sprintf("原曲：%s · %s", src.Artist, formatSeconds(src.DurationSec))
					}
					if src.Artist != "" {
						return "原曲歌手：" + src.Artist
					}
				}
				return "选择下方候选视频，或输入关键词重搜 B 站"
			}).Style(s.FontSize(12), s.TextColor(mp.TextSub), s.SingleLine(true))
			ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
				ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Height(40), s.Padding(0, 12), s.Radius(10), s.Background(mp.SurfaceRaised), s.Align(s.Center)).Children(func() {
					inp := ui.TextInputBase(a.importSwapSearchInput).Placeholder("输入 B 站关键词…").OnSubmit(func() {
						c.Blur()
						a.SearchImportSwapCandidates(a.importSwapSearchInput.Peek())
					})
					inp.Key("mob-imp-swap-inp").Label("B 站换源搜索词").FocusRing(false).Style(s.FontSize(13.5), s.TextColor(mp.Text), s.Grow(1), s.MinWidth(0))
				})
				mobActionPill(nil, "搜索", mp.Accent, colorWhite, 40).Key("mob-imp-swap-go").OnClick(func() {
					c.Blur()
					a.SearchImportSwapCandidates(a.importSwapSearchInput.Peek())
				})
			})

			ui.Dynamic(func() {
				a.importSwapVer.Get()
				mp := a.mobilePalette()
				a.dataMu.RLock()
				searching := a.importSwapSearching
				errMsg := a.importSwapErr
				cands := append([]plimport.MatchCandidate(nil), a.importSwapCandidates...)
				partBVID := a.importSwapPartBVID
				parts := append([]bilibili.Track(nil), a.importSwapParts...)
				partsLoading := a.importSwapPartsLoading
				a.dataMu.RUnlock()

				if searching {
					loadingNotice("正在搜索 B 站候选视频…", mp.TextSub, mp.Accent)
					return
				}
				if errMsg != "" && len(cands) == 0 {
					ui.Text(errMsg).Style(s.FontSize(13), s.TextColor(mp.TextMuted))
					return
				}
				if len(cands) == 0 {
					ui.Text("暂无候选视频，修改关键词后点击搜索").Style(s.FontSize(13), s.TextColor(mp.TextMuted))
					return
				}

				ui.ScrollView().Key("mob-imp-swap-scroll").KeyboardDismiss().Style(
					s.Width(s.Fill),
					s.Height(func() float32 {
						h := c.Size().Get().Height
						if h <= 0 {
							h = 844
						}
						return min(float32(430), max(float32(180), h*0.78-175))
					}),
				).Children(func() {
					ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
						for i, cand := range cands {
							cand := cand
							ui.Column().Key(fmt.Sprintf("mob-cand-%d-%s", i, cand.Track.BVID)).Style(
								s.Width(s.Fill),
								s.Padding(10, 10),
								s.Radius(12),
								s.Gap(8),
								s.Background(mp.SurfaceRaised),
							).Children(func() {
								ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(10)).Children(func() {
									ui.Box().Style(s.Width(52), s.Height(36), s.NoShrink(true)).Children(func() {
										a.renderFixedCover(
											cand.Track.CoverURL,
											16,
											func() s.Color { return a.mobilePalette().TextMuted },
											func() s.Color { return a.mobilePalette().Surface },
											s.Radius(6),
										)
									})
									ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
										ui.Text(cand.Track.Title).Style(s.FontSize(13), s.FontWeight(600), s.TextColor(mp.Text), s.SingleLine(true))
										meta := fmt.Sprintf("%s · %s", cand.Track.Artist, formatSeconds(cand.Track.Duration))
										if cand.Reason != "" {
											meta += " · " + cand.Reason
										}
										ui.Text(meta).Style(s.FontSize(11.5), s.TextColor(mp.TextSub), s.SingleLine(true))
									})
								})

								ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(6)).Children(func() {
									mobCompactPill(iconPlay, "试听", mp.Surface, mp.Text).Key(fmt.Sprintf("mob-cand-play-%d", i)).OnClick(func() {
										a.AuditionImportTrack(cand.Track)
									})
									mobCompactPill(nil, "选分P", mp.Surface, mp.TextSub).Key(fmt.Sprintf("mob-cand-parts-%d", i)).OnClick(func() {
										a.ExpandImportSwapParts(cand)
									})
									mobCompactPill(iconCheck, "选用", mp.Accent, colorWhite).Key(fmt.Sprintf("mob-cand-pick-%d", i)).OnClick(func() {
										a.SelectImportSwapTrack(cand.Track)
									})
								})

								if partBVID == cand.Track.BVID {
									if partsLoading {
										loadingNotice("正在加载分 P…", mp.TextSub, mp.Accent)
									} else if len(parts) <= 1 {
										ui.Text("该视频仅 1 个分 P，直接点「选用」即可").Style(s.FontSize(11.5), s.TextColor(mp.TextMuted))
									} else {
										ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
											for pi, pt := range parts {
												pt := pt
												pBtn := ui.ButtonBase().Key(fmt.Sprintf("mob-imp-part-%d-%d", i, pi)).FocusRing(false).
													Label(fmt.Sprintf("选用分P %s", pt.DisplayTitle())).
													Style(s.Width(s.Fill), s.Padding(7, 10), s.Radius(8), s.Background(mp.Surface))
												pBtn.Children(func() {
													ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center), s.Gap(8)).Children(func() {
														ui.Textf("P%d · %s", pt.Page, pt.DisplayTitle()).Style(s.FontSize(12), s.TextColor(mp.Text), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
														ui.Text(formatSeconds(pt.Duration)).Style(s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(mp.TextSub), s.NoWrap(true))
													})
												})
												pBtn.OnClick(func() {
													a.SelectImportSwapTrack(pt)
												})
											}
										})
									}
								}
							})
						}
					})
				})
			})
		},
	)
}
