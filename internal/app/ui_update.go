package app

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"mybilibili/internal/updater"
)

type updateSnapshot struct {
	currentVersion string
	checking       bool
	installing     bool
	readyToRestart bool
	awaitingPerm   bool
	systemPending  bool
	progress       float64
	downloaded     int64
	total          int64
	info           *updater.ReleaseInfo
	lastChecked    time.Time
	statusText     string
	statusErr      bool
	autoCheck      bool
	ignoredVersion string
}

func (a *App) snapshotUpdate() updateSnapshot {
	a.dataMu.RLock()
	defer a.dataMu.RUnlock()
	var infoCopy *updater.ReleaseInfo
	if a.updateInfo != nil {
		cp := *a.updateInfo
		infoCopy = &cp
	}
	return updateSnapshot{
		currentVersion: a.updaterSvc.Current(),
		checking:       a.updateChecking,
		installing:     a.updateInstalling,
		readyToRestart: a.updateReadyToRestart,
		awaitingPerm:   a.updateAwaitingPerm,
		systemPending:  a.updateSystemPending,
		progress:       a.updateProgress,
		downloaded:     a.updateDownloaded,
		total:          a.updateTotal,
		info:           infoCopy,
		lastChecked:    a.updateLastChecked,
		statusText:     a.updateStatusText,
		statusErr:      a.updateStatusErr,
		autoCheck:      a.autoCheckUpdate,
		ignoredVersion: a.ignoredUpdateVer,
	}
}

func (a *App) hasVisibleUpdateBadge() bool {
	st := a.snapshotUpdate()
	if st.readyToRestart {
		return true
	}
	return st.info != nil && st.info.HasUpdate && st.info.LatestVersion != "" && st.info.LatestVersion != st.ignoredVersion
}

func (a *App) notifyUpdateState() {
	a.postMain(func() {
		bumpSig(a.updateVer)
		a.syncTray()
	})
}

// ToggleAutoCheckUpdate 切换启动时自动检查更新并持久化。
func (a *App) ToggleAutoCheckUpdate() {
	a.dataMu.Lock()
	next := !a.autoCheckUpdate
	a.autoCheckUpdate = next
	a.dataMu.Unlock()
	_ = a.store.SetAutoCheckUpdate(next)
	bumpSig(a.updateVer)
	if next {
		a.showToast("已开启启动时自动检查更新")
	} else {
		a.showToast("已关闭启动时自动检查更新")
	}
}

// CheckForUpdates 检查最新版本。
// silent=true 用于启动自动检查：发现未忽略的新版本时直接弹出居中更新弹窗（桌面与移动端一致），
// 已忽略的版本、已是最新、尚无正式版本或请求失败时均保持静默，不弹窗也不发提示。
// silent=false 为用户手动检查：清除该版本的忽略标记并弹出更新窗口，其余结果以提示告知。
// 移动端若用户正停留在「设置 → 软件更新」二级页，页面内已有完整更新卡片，不再叠加弹窗。
func (a *App) CheckForUpdates(silent bool) {
	if a.updaterSvc == nil {
		return
	}
	a.dataMu.Lock()
	if a.updateChecking || a.updateInstalling {
		a.dataMu.Unlock()
		return
	}
	a.updateChecking = true
	if !silent {
		a.updateStatusText = "正在检查更新…"
		a.updateStatusErr = false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	a.updateCancel = cancel
	a.dataMu.Unlock()
	a.notifyUpdateState()

	go func() {
		defer cancel()
		info, err := a.updaterSvc.Check(ctx)

		a.dataMu.Lock()
		a.updateCancel = nil
		ignored := a.ignoredUpdateVer
		if err != nil {
			if !silent {
				a.updateStatusText = err.Error()
				a.updateStatusErr = true
			}
			a.updateChecking = false
			a.dataMu.Unlock()
			a.notifyUpdateState()
			if !silent {
				a.showToast(err.Error())
			}
			return
		}

		a.updateInfo = info
		a.updateLastChecked = time.Now()
		a.updateStatusErr = false

		var toast string
		openModal := false
		switch {
		case info != nil && info.HasUpdate:
			a.updateStatusText = "发现新版本 " + info.LatestVersion
			if silent {
				// 启动自动检查：未被忽略的新版本直接弹窗提示；已忽略的版本保持静默。
				openModal = info.LatestVersion != ignored
			} else {
				// 手动点击检查时，如果用户此前忽略过该版本，也明确展示给用户
				if ignored == info.LatestVersion {
					a.ignoredUpdateVer = ""
					_ = a.store.SetIgnoredUpdateVersion("")
				}
				openModal = true
			}
		case info != nil && info.NoReleaseYet:
			a.updateStatusText = "当前仓库尚未发布正式版本"
			if !silent {
				toast = a.updateStatusText
			}
		default:
			a.updateStatusText = "当前已是最新版本"
			if !silent {
				toast = "当前已是最新版本"
			}
		}
		// 先投递主线程刷新信号再清除 checking，保证等待检查完成的调用方紧接渲染即可见到最新状态。
		// updateInfo 已在此前写入，主线程回调中再打开弹窗即可保证弹窗渲染时数据就绪。
		a.postMain(func() {
			if openModal && !a.peekOnMobileUpdateSubPage() {
				a.updateModalOpen.Set(true)
			}
			bumpSig(a.updateVer)
			a.syncTray()
		})
		a.updateChecking = false
		a.dataMu.Unlock()

		if toast != "" {
			a.showToast(toast)
		}
	}()
}

// InstallUpdate 开始下载并安装更新：桌面签名发布包原地覆盖重启，Android 签名发布包走增量合包并调起系统安装器，其他降级浏览器下载。
func (a *App) InstallUpdate() {
	a.dataMu.Lock()
	info := a.updateInfo
	if info == nil || !info.HasUpdate {
		a.dataMu.Unlock()
		return
	}
	if !info.CanSelfInstall {
		a.dataMu.Unlock()
		a.OpenUpdateDownload()
		return
	}
	if a.updateInstalling {
		a.dataMu.Unlock()
		return
	}
	if a.updateReadyToRestart {
		a.dataMu.Unlock()
		a.RestartToApplyUpdate()
		return
	}
	a.updateInstalling = true
	a.updateAwaitingPerm = false
	a.updateSystemPending = false
	a.updateProgress = 0
	a.updateDownloaded = 0
	a.updateTotal = 0
	if info.IsDelta {
		a.updateStatusText = "正在下载增量更新包…"
	} else {
		a.updateStatusText = "正在下载并校验更新包…"
	}
	a.updateStatusErr = false
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	a.updateCancel = cancel
	a.dataMu.Unlock()
	a.notifyUpdateState()

	go func() {
		defer cancel()
		var lastReport time.Time
		var lastStage string
		err := info.InstallWithStage(ctx, func(stage string, downloaded, total int64) {
			now := time.Now()
			if stage == lastStage && total > 0 && downloaded < total && now.Sub(lastReport) < 120*time.Millisecond {
				return
			}
			lastReport = now
			lastStage = stage
			pct := float64(-1)
			if total > 0 {
				pct = min(1, max(0, float64(downloaded)/float64(total)))
			}
			a.dataMu.Lock()
			a.updateDownloaded = downloaded
			a.updateTotal = total
			a.updateProgress = pct
			switch {
			case stage != "" && (strings.HasSuffix(stage, "…") || (total > 0 && downloaded >= total)):
				a.updateStatusText = stage
			case stage != "" && pct >= 0:
				a.updateStatusText = fmt.Sprintf("%s… %d%%", stage, int(pct*100+0.5))
			case stage != "":
				a.updateStatusText = fmt.Sprintf("%s… %s", stage, formatBytes(downloaded))
			case pct >= 0:
				a.updateStatusText = fmt.Sprintf("正在下载更新… %d%%", int(pct*100+0.5))
			default:
				a.updateStatusText = fmt.Sprintf("正在下载更新… %s", formatBytes(downloaded))
			}
			a.dataMu.Unlock()
			a.notifyUpdateState()
		})

		a.dataMu.Lock()
		a.updateInstalling = false
		a.updateCancel = nil
		if errors.Is(err, updater.ErrInstallPermissionRequired) {
			a.updateAwaitingPerm = true
			a.updateSystemPending = false
			a.updateProgress = 1
			a.updateStatusText = "请在系统设置中允许安装未知应用，返回后自动继续安装"
			a.updateStatusErr = false
			a.dataMu.Unlock()
			a.notifyUpdateState()
			a.showToast("请先开启「允许安装未知应用」，返回后自动继续")
			return
		}
		if err != nil {
			a.updateAwaitingPerm = false
			a.updateSystemPending = false
			a.updateStatusText = "更新安装失败：" + err.Error()
			a.updateStatusErr = true
			a.dataMu.Unlock()
			a.notifyUpdateState()
			a.showToast("更新安装失败：" + err.Error())
			return
		}
		if info.NeedsSystemInstall {
			a.updateProgress = 1
			a.updateAwaitingPerm = false
			a.updateSystemPending = true
			a.updateStatusText = "已准备就绪，请在系统弹窗中确认安装"
			a.updateStatusErr = false
			a.dataMu.Unlock()
			a.notifyUpdateState()
			return
		}
		a.updateProgress = 1
		a.updateStatusText = "新版本已就绪，重启应用后生效"
		a.updateStatusErr = false
		a.updateReadyToRestart = true
		a.dataMu.Unlock()
		a.notifyUpdateState()
		a.showToast("新版本已下载就绪，重启后立即生效")
	}()
}

// handleAndroidInstallEvent 处理 Android 原生 PackageInstaller 回传的异步安装结果。
func (a *App) handleAndroidInstallEvent(ev updater.AndroidInstallEvent) {
	var toast string
	a.dataMu.Lock()
	switch ev.Status {
	case "installing":
		a.updateSystemPending = true
		a.updateStatusErr = false
		a.updateStatusText = nonEmptyStr(ev.Message, "正在提交系统安装…")
	case "pending_user_action":
		a.updateSystemPending = true
		a.updateStatusErr = false
		a.updateStatusText = nonEmptyStr(ev.Message, "请在系统弹窗中确认安装更新")
	case "success":
		a.updateSystemPending = false
		a.updateAwaitingPerm = false
		a.updateStatusErr = false
		a.updateStatusText = nonEmptyStr(ev.Message, "新版本已安装完成")
		toast = a.updateStatusText
	case "cancelled":
		a.updateSystemPending = false
		a.updateStatusErr = false
		a.updateStatusText = "已取消安装，点击下方按钮可立即重试（无需重新下载）"
		toast = "已取消安装更新"
	case "permission_required":
		a.updateSystemPending = false
		a.updateAwaitingPerm = true
		a.updateStatusErr = false
		a.updateStatusText = "请在系统设置中允许安装未知应用，返回后自动继续安装"
	default:
		a.updateSystemPending = false
		a.updateStatusErr = true
		a.updateStatusText = nonEmptyStr(ev.Message, "系统安装失败，请重试")
		toast = a.updateStatusText
	}
	a.dataMu.Unlock()
	a.notifyUpdateState()
	if toast != "" {
		a.showToast(toast)
	}
}

// resumeAndroidUpdateIfReady 在移动端回到前台时检查是否刚授予安装权限（自动续装），
// 或在部分定制 ROM 未回调取消广播时解锁系统安装等待态，避免按钮卡死。
func (a *App) resumeAndroidUpdateIfReady() {
	a.dataMu.Lock()
	awaitingPerm := a.updateAwaitingPerm
	sysPending := a.updateSystemPending
	installing := a.updateInstalling
	hasUpdate := a.updateInfo != nil && a.updateInfo.HasUpdate && a.updateInfo.CanSelfInstall && a.updateInfo.NeedsSystemInstall
	if sysPending && !installing {
		a.updateSystemPending = false
		a.updateStatusText = "如尚未完成安装，可点击下方按钮重试"
	}
	a.dataMu.Unlock()

	if sysPending && !installing {
		a.notifyUpdateState()
	}
	if awaitingPerm && hasUpdate && !installing && a.updaterSvc != nil && a.updaterSvc.CanResumeAndroidInstall() {
		a.InstallUpdate()
	}
}

func updateModeDescription(info *updater.ReleaseInfo, mobile bool) string {
	if info == nil {
		return ""
	}
	if info.CanSelfInstall {
		if info.NeedsSystemInstall {
			if info.IsDelta && info.DeltaSize > 0 {
				if info.AssetSize > info.DeltaSize {
					saved := int((1-float64(info.DeltaSize)/float64(info.AssetSize))*100 + 0.5)
					return fmt.Sprintf("增量更新 %s（完整包 %s，省 %d%% 流量）", formatBytes(info.DeltaSize), formatBytes(info.AssetSize), saved)
				}
				return "增量更新包 · " + formatBytes(info.DeltaSize)
			}
			if info.AssetSize > 0 {
				return fmt.Sprintf("应用内直接下载并安装 · %s", formatBytes(info.AssetSize))
			}
			return "支持应用内直接下载并安装"
		}
		return "支持应用内下载，完成后一键重启升级"
	}
	if info.AssetName != "" {
		if mobile {
			if info.AssetSize > 0 {
				return info.AssetName + " · " + formatBytes(info.AssetSize)
			}
			return info.AssetName
		}
		if info.AssetSize > 0 {
			return fmt.Sprintf("已匹配当前平台安装包：%s（%s）", info.AssetName, formatBytes(info.AssetSize))
		}
		return "已匹配当前平台安装包：" + info.AssetName
	}
	if mobile {
		return "可前往发布页获取适合当前设备的安装包"
	}
	return "前往发布页即可获取当前平台安装包"
}

func mobileSelfInstallLabel(st updateSnapshot) string {
	switch {
	case st.installing:
		return "正在准备更新…"
	case st.systemPending:
		return "等待系统安装…"
	case st.awaitingPerm:
		return "继续安装"
	case st.info != nil && st.info.NeedsSystemInstall && st.info.IsDelta && st.info.DeltaSize > 0:
		return fmt.Sprintf("增量更新 (%s)", formatBytes(st.info.DeltaSize))
	case st.info != nil && st.info.NeedsSystemInstall:
		return "下载并安装"
	default:
		return "下载并更新"
	}
}

// RestartToApplyUpdate 重启应用以启用已下载的新版本。
func (a *App) RestartToApplyUpdate() {
	if a.relaunchFn != nil {
		a.relaunchFn()
	}
}

// OpenUpdateDownload 在系统浏览器打开当前平台匹配的安装包直链（或 GitHub 发布页）。
func (a *App) OpenUpdateDownload() {
	st := a.snapshotUpdate()
	target := fmt.Sprintf("https://github.com/%s/releases", updater.DefaultGitHubRepo)
	if st.info != nil {
		if st.info.DownloadURL != "" {
			target = st.info.DownloadURL
		} else if st.info.ReleaseURL != "" {
			target = st.info.ReleaseURL
		}
	}
	a.openExternalURL(target, "已在浏览器打开安装包下载")
}

// OpenReleasePage 在系统浏览器打开 GitHub Release 发布页。
func (a *App) OpenReleasePage() {
	st := a.snapshotUpdate()
	target := fmt.Sprintf("https://github.com/%s/releases", updater.DefaultGitHubRepo)
	if st.info != nil && st.info.ReleaseURL != "" {
		target = st.info.ReleaseURL
	}
	a.openExternalURL(target, "已在浏览器打开 GitHub 发布页")
}

// OpenGitHubRepo 在系统浏览器打开项目 GitHub 主页。
func (a *App) OpenGitHubRepo() {
	target := fmt.Sprintf("https://github.com/%s", updater.DefaultGitHubRepo)
	a.openExternalURL(target, "已在浏览器打开 GitHub 仓库")
}

func (a *App) openExternalURL(rawURL, okToast string) {
	if a.openExternalFn == nil {
		return
	}
	if err := a.openExternalFn(rawURL); err != nil {
		a.showToast("打开链接失败：" + err.Error())
		return
	}
	if okToast != "" {
		a.showToast(okToast)
	}
}

// IgnoreCurrentUpdate 忽略当前检测到的新版本提醒（启动自动检查不再弹窗提示该版本）。
func (a *App) IgnoreCurrentUpdate() {
	a.dataMu.Lock()
	var ver string
	if a.updateInfo != nil {
		ver = a.updateInfo.LatestVersion
	}
	if ver != "" {
		a.ignoredUpdateVer = ver
	}
	a.dataMu.Unlock()
	a.updateModalOpen.Set(false)
	a.notifyUpdateState()
	if ver != "" {
		_ = a.store.SetIgnoredUpdateVersion(ver)
		a.showToast("已忽略版本 " + ver + " 的提醒")
	}
}

// peekOnMobileUpdateSubPage 判断当前是否处于移动布局下的「设置 → 软件更新」二级页（须在主线程调用）。
func (a *App) peekOnMobileUpdateSubPage() bool {
	if a.page.Peek() != PageSettings || a.mobileSettingsSub.Peek() != "update" {
		return false
	}
	if runtime.GOOS == "android" || runtime.GOOS == "ios" {
		return true
	}
	a.winMu.RLock()
	var ctx *ui.Context
	if n := len(a.uiCtxs); n > 0 {
		ctx = a.uiCtxs[n-1]
	}
	a.winMu.RUnlock()
	return ctx != nil && peekMobileLayout(ctx)
}

func (a *App) openUpdateModal() {
	a.updateModalOpen.Set(true)
}

func (a *App) closeUpdateModal() {
	a.updateModalOpen.Set(false)
}

// renderDesktopUpdateSettingsCard 桌面端「外观与设置」中的软件更新分组卡片。
func (a *App) renderDesktopUpdateSettingsCard() {
	ui.Dynamic(func() {
		_ = a.updateVer.Get()
		pal := a.palette()
		st := a.snapshotUpdate()
		hasUpdate := st.info != nil && st.info.HasUpdate

		ui.Column().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
			ui.Text("软件更新").Style(style.FontSize(12.5), style.FontWeight(700), style.TextColor(pal.TextMuted), style.Padding(0, 0, 0, 4))
			ui.Column().Style(style.Width(style.Fill), style.Padding(16, 20), style.Gap(14), deskCard16).Children(func() {
				// 第一行：当前版本与来源 + 主操作按钮
				ui.Row().Style(style.Width(style.Fill), style.Justify(style.SpaceBetween), style.Align(style.Center), style.Gap(16)).Children(func() {
					ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
						ui.Row().Style(style.Align(style.Center), style.Gap(8)).Children(func() {
							verLabel := "当前版本 " + nonEmptyStr(st.currentVersion, "开发构建")
							ui.Text(verLabel).Style(style.FontSize(14), style.FontWeight(600), style.FontFeatures("tnum"), style.TextColor(pal.Text))
							if st.readyToRestart {
								ui.Box().Style(style.Padding(2, 8), style.Radius(999), style.Background(style.Hex("#16A34A").Alpha(0.16))).Children(func() {
									ui.Text("待重启升级").Style(style.FontSize(11), style.FontWeight(600), style.TextColor(updateSuccessColor(pal.Dark)), style.NoWrap(true))
								})
							} else if hasUpdate {
								ui.Box().Style(style.Padding(2, 8), style.Radius(999), style.Background(pal.AccentSoft)).Children(func() {
									ui.Text("新版本 "+st.info.LatestVersion).Style(style.FontSize(11), style.FontWeight(600), style.FontFeatures("tnum"), style.TextColor(pal.Accent), style.NoWrap(true))
								})
							}
						})
						ui.Text("自动获取最新正式版本").Style(style.FontSize(12), style.TextColor(pal.TextMuted), style.SingleLine(true))
					})

					ui.Row().Style(style.Align(style.Center), style.Gap(8), style.NoShrink(true)).Children(func() {
						switch {
						case st.readyToRestart:
							ui.PrimaryButton("立即重启应用").Key("upd-restart-now").OnClick(func() {
								a.RestartToApplyUpdate()
							})
						case hasUpdate:
							primaryLbl := "前往下载"
							if st.info.CanSelfInstall {
								primaryLbl = "下载并更新"
							}
							if st.installing {
								primaryLbl = "正在下载…"
							}
							ui.PrimaryButton(primaryLbl).Key("upd-action").Disabled(st.installing).OnClick(func() {
								a.InstallUpdate()
							})
							ui.Button("更新日志").Key("upd-detail").OnClick(func() {
								a.openUpdateModal()
							})
						default:
							chkLbl := "检查更新"
							if st.checking {
								chkLbl = "检查中…"
							}
							ui.PrimaryButton(chkLbl).Key("upd-check").Disabled(st.checking || st.installing).OnClick(func() {
								a.CheckForUpdates(false)
							})
						}
						if hasUpdate && !st.readyToRestart {
							ui.Button("重新检查").Key("upd-recheck").Disabled(st.checking || st.installing).OnClick(func() {
								a.CheckForUpdates(false)
							})
						}
					})
				})

				// 下载进度条（桌面应用内更新下载期间显示）
				if st.installing {
					ui.Column().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
						frac := float32(0.35)
						if st.progress >= 0 {
							frac = float32(min(1, max(0, st.progress)))
						}
						ui.Box().Style(style.Width(style.Fill), style.Height(6), style.Radius(3), style.Background(pal.Text.Alpha(0.12)), style.Overflow(style.Clip)).Children(func() {
							ui.Box().Style(style.Height(style.Fill), style.Width(style.Percent(frac*100)), style.Radius(3), style.Background(pal.Accent))
						})
						ui.Row().Style(style.Width(style.Fill), style.Justify(style.SpaceBetween)).Children(func() {
							ui.Text(st.statusText).Style(style.FontSize(11.5), style.FontFeatures("tnum"), style.TextColor(pal.TextSecondary))
							if st.total > 0 {
								ui.Textf("%s / %s", formatBytes(st.downloaded), formatBytes(st.total)).
									Style(style.FontSize(11.5), style.FontFeatures("tnum"), style.TextColor(pal.TextMuted), style.NoWrap(true))
							}
						})
					})
				} else if st.statusText != "" || !st.lastChecked.IsZero() {
					ui.Row().Style(style.Width(style.Fill), style.Gap(14), style.Align(style.Center), style.Wrap(true)).Children(func() {
						if !st.lastChecked.IsZero() {
							ui.Text("上次检查："+st.lastChecked.Local().Format("2006-01-02 15:04:05")).
								Style(style.FontSize(12), style.FontFeatures("tnum"), style.TextColor(pal.TextMuted))
						}
						if st.statusText != "" && !(hasUpdate && !st.readyToRestart && !st.statusErr && !st.checking) {
							stColor := updateSuccessColor(pal.Dark)
							if st.statusErr {
								stColor = pal.Danger
							} else if st.checking {
								stColor = pal.TextSecondary
							}
							ui.Text(st.statusText).Style(style.FontSize(12), style.FontWeight(500), style.TextColor(stColor))
						}
					})
				}

				ui.Box().Style(style.Width(style.Fill), style.Height(1), style.Background(pal.Border))

				// 第二行：启动时自动检查更新开关
				ui.Row().Style(style.Width(style.Fill), style.Justify(style.SpaceBetween), style.Align(style.Center), style.Gap(16)).Children(func() {
					ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
						ui.Text("启动时自动检查更新").Style(style.FontSize(14), style.FontWeight(600), style.TextColor(pal.Text))
						ui.Text("启动后在后台检查新版本，发现未忽略的新版本时弹窗提示").
							Style(style.FontSize(12), style.TextColor(pal.TextMuted))
					})
					deskSwitch(func() bool {
						_ = a.updateVer.Get()
						return a.snapshotUpdate().autoCheck
					}, "启动时自动检查更新", a.palette, func() {
						a.ToggleAutoCheckUpdate()
					}).Key("set-upd-auto")
				})

				ui.Box().Style(style.Width(style.Fill), style.Height(1), style.Background(pal.Border))

				// 第三行：项目开源仓库入口（扁平对齐分组行，去嵌套卡片与重复徽标）
				repoURL := fmt.Sprintf("https://github.com/%s", updater.DefaultGitHubRepo)
				repoShort := "github.com/" + updater.DefaultGitHubRepo
				ui.Row().Style(
					style.Width(style.Fill),
					style.Align(style.Center),
					style.Justify(style.SpaceBetween),
					style.Gap(12),
				).Children(func() {
					repoMain := ui.Row().Key("set-upd-github-row").Role(ui.RoleButton).Label("GitHub 开源仓库").Tooltip(repoURL).Style(
						style.Grow(1),
						style.MinWidth(0),
						style.Align(style.Center),
						style.Gap(10),
						style.Cursor(style.CursorPointer),
					)
					repoMain.Children(func() {
						ui.Icon(iconGitHub).Style(style.Width(20), style.Height(20), style.TextColor(pal.TextSecondary), style.NoShrink(true))
						ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
							ui.Text("开源仓库").Style(style.FontSize(13.5), style.FontWeight(600), style.TextColor(pal.Text), style.NoWrap(true))
							ui.Text(repoShort).Style(style.FontSize(12), style.TextColor(pal.TextMuted), style.SingleLine(true))
						})
					})
					repoMain.OnClick(func() {
						a.OpenGitHubRepo()
					})

					ui.Row().Style(style.Align(style.Center), style.Gap(6), style.NoShrink(true)).Children(func() {
						copyBtn := ui.ButtonBase().Key("set-upd-github-copy").FocusRing(false).Label("复制 GitHub 地址").Tooltip("复制仓库地址").Style(
							style.Width(30),
							style.Height(30),
							style.Radius(8),
							style.HitSlop(4),
							style.Align(style.Center),
							style.Justify(style.Center),
							style.Cursor(style.CursorPointer),
							style.Background(pal.SurfaceRaised),
							style.Hover(style.Background(pal.Hover)),
						)
						copyBtn.Children(func() {
							ui.Icon(iconCopy).Style(style.Width(13.5), style.Height(13.5), style.TextColor(pal.TextSecondary))
						})
						copyBtn.OnClick(func() {
							if !a.isHeadless {
								mygo.Clipboard.WriteText(repoURL)
							}
							a.showToast("已复制 GitHub 仓库地址")
						})

						openBtn := ui.ButtonBase().Key("set-upd-github").FocusRing(false).Label("打开 GitHub").Tooltip("在浏览器打开项目仓库").Style(
							style.Height(30),
							style.Padding(0, 11),
							style.Radius(8),
							style.HitSlop(4),
							style.Align(style.Center),
							style.Justify(style.Center),
							style.Cursor(style.CursorPointer),
							style.Background(pal.SurfaceRaised),
							style.Hover(style.Background(pal.Hover)),
						)
						openBtn.Children(func() {
							ui.Row().Style(style.Align(style.Center), style.Gap(5)).Children(func() {
								ui.Text("访问仓库").Style(style.FontSize(12), style.FontWeight(600), style.TextColor(pal.Text), style.NoWrap(true))
								ui.Icon(iconExternalLink).Style(style.Width(12.5), style.Height(12.5), style.TextColor(pal.TextSecondary))
							})
						})
						openBtn.OnClick(func() {
							a.OpenGitHubRepo()
						})
					})
				})
			})
		})
	})
}

// renderDesktopUpdateModal 桌面端更新详情与一键升级居中弹窗（使用 Modal 遮罩防穿透且禁止点击空白处误关）。
func (a *App) renderDesktopUpdateModal() {
	c := ui.Current()
	ui.Show(a.updateModalOpen.Get, func() {
		ui.Overlay(func() {
			backdropAttrs := []style.Attr{
				style.Position(style.Absolute),
				style.Top(0),
				style.Left(0),
				style.Right(0),
				style.Bottom(0),
				style.Align(style.Center),
				style.Justify(style.Center),
				style.Background(tokOverlay),
			}
			if !a.isHeadless {
				backdropAttrs = append(backdropAttrs,
					style.Enter(style.Opacity(0)),
					style.Exit(style.Opacity(0)),
					ui.Animate(&ui.Transition{Animation: ui.Animation{Spring: vaulSheetSpring}, Opacity: true}),
				)
			}

			ui.Column().Key("desk-upd-backdrop").Style(backdropAttrs...).Modal().Children(func() {
				panelAttrs := []style.Attr{
					style.Width(func() style.Length {
						winW := c.Size().Get().Width
						modalW := float32(468)
						if winW > 0 && winW-32 < modalW {
							modalW = max(float32(300), winW-32)
						}
						return style.Px(modalW)
					}),
					style.Padding(22),
					style.Gap(14),
					deskCard16,
					style.Shadow(style.BoxShadow{X: 0, Y: 20, Blur: 56, Spread: -8, Color: style.RGBA(0, 0, 0, 0.34)}),
				}
				if !a.isHeadless {
					panelAttrs = append(panelAttrs,
						style.Enter(style.Y(14), style.Scale(0.96), style.Opacity(0.45)),
						style.Exit(style.Y(10), style.Scale(0.96), style.Opacity(0)),
						ui.Animate(&ui.Transition{Animation: ui.Animation{Spring: vaulSheetSpring}, Pose: true, Opacity: true}),
					)
				}
				ui.Column().Key("desk-upd-card").Role(ui.RoleDialog).Style(panelAttrs...).Children(func() {
					ui.Dynamic(func() {
						_ = a.updateVer.Get()
						pal := a.palette()
						st := a.snapshotUpdate()
						if st.info == nil {
							return
						}
						info := st.info

						// 顶部标题行
						ui.Row().Style(style.Width(style.Fill), style.Justify(style.SpaceBetween), style.Align(style.Center), style.Gap(10)).Children(func() {
							ui.Row().Style(style.Align(style.Center), style.Gap(10)).Children(func() {
								ui.Box().Style(style.Width(34), style.Height(34), style.Radius(10), style.Background(pal.AccentSoft), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
									ui.Icon(iconDownload).Style(style.Width(17), style.Height(17), style.TextColor(pal.Accent))
								})
								ui.Column().Style(style.Gap(2)).Children(func() {
									title := "发现新版本"
									if st.readyToRestart {
										title = "新版本已准备就绪"
									}
									ui.Text(title).Style(style.FontSize(16), style.FontWeight(700), style.TextColor(pal.Text))
									meta := fmt.Sprintf("%s  →  %s", nonEmptyStr(info.CurrentVersion, "当前"), info.LatestVersion)
									if !info.PublishedAt.IsZero() {
										meta += "  ·  " + info.PublishedAt.Local().Format("2006-01-02")
									}
									ui.Text(meta).Style(style.FontSize(12), style.FontFeatures("tnum"), style.TextColor(pal.TextMuted))
								})
							})
							iconButton(iconClose, 15, pal.TextSecondary, "关闭").Key("upd-modal-close").Style(style.Margin(0, -6, 0, 0)).OnClick(func() {
								a.closeUpdateModal()
							})
						})

						// 更新方式说明标签
						if modeDesc := updateModeDescription(info, false); modeDesc != "" {
							ui.Text(modeDesc).Style(style.FontSize(12), style.TextColor(pal.TextSecondary))
						}

						// 更新日志滚动区
						notes := strings.TrimSpace(info.ReleaseNotes)
						if notes == "" {
							notes = "本次更新包含功能体验优化与问题修复，可点击下方链接查看完整发布说明。"
						}
						ui.Box().Style(style.Width(style.Fill), style.Radius(12), style.Background(pal.Canvas), style.Padding(12, 14)).Children(func() {
							ui.ScrollView().Key("desk-upd-notes").Style(style.Width(style.Fill), style.MaxHeight(210)).Children(func() {
								ui.Text(notes).Selectable().Style(style.FontSize(12.5), style.LineHeight(1.65), style.TextColor(pal.TextSecondary))
							})
						})

						// 下载进度条或错误状态
						if st.installing {
							ui.Column().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
								frac := float32(0.35)
								if st.progress >= 0 {
									frac = float32(min(1, max(0, st.progress)))
								}
								ui.Box().Style(style.Width(style.Fill), style.Height(6), style.Radius(3), style.Background(pal.Text.Alpha(0.12)), style.Overflow(style.Clip)).Children(func() {
									ui.Box().Style(style.Height(style.Fill), style.Width(style.Percent(frac*100)), style.Radius(3), style.Background(pal.Accent))
								})
								ui.Row().Style(style.Width(style.Fill), style.Justify(style.SpaceBetween)).Children(func() {
									ui.Text(st.statusText).Style(style.FontSize(12), style.FontFeatures("tnum"), style.TextColor(pal.TextSecondary))
									if st.total > 0 {
										ui.Textf("%s / %s", formatBytes(st.downloaded), formatBytes(st.total)).
											Style(style.FontSize(12), style.FontFeatures("tnum"), style.TextColor(pal.TextMuted), style.NoWrap(true))
									}
								})
							})
						} else if st.statusErr && st.statusText != "" {
							ui.Text(st.statusText).Style(style.FontSize(12), style.TextColor(pal.Danger))
						}

						// 底部按钮区
						ui.Row().Style(style.Width(style.Fill), style.Justify(style.SpaceBetween), style.Align(style.Center), style.Gap(8)).Children(func() {
							ui.Row().Style(style.Align(style.Center), style.Gap(6)).Children(func() {
								if !st.readyToRestart && !st.installing {
									ui.Button("忽略此版本").Key("upd-modal-ignore").OnClick(func() {
										a.IgnoreCurrentUpdate()
									})
								}
								ui.Button("发布页").Key("upd-modal-github").OnClick(func() {
									a.OpenReleasePage()
								})
							})
							ui.Row().Style(style.Align(style.Center), style.Gap(8)).Children(func() {
								if !st.installing {
									ui.Button("稍后再说").Key("upd-modal-later").OnClick(func() {
										a.closeUpdateModal()
									})
								}
								switch {
								case st.readyToRestart:
									ui.PrimaryButton("立即重启应用").Key("upd-modal-restart").OnClick(func() {
										a.RestartToApplyUpdate()
									})
								case info.CanSelfInstall:
									lbl := "下载并更新"
									if st.installing {
										lbl = "正在下载…"
									}
									ui.PrimaryButton(lbl).Key("upd-modal-install").Disabled(st.installing).OnClick(func() {
										a.InstallUpdate()
									})
								default:
									ui.PrimaryButton("下载安装包").Key("upd-modal-dl").OnClick(func() {
										a.OpenUpdateDownload()
									})
								}
							})
						})
					})
				})
			})
		})
	})
}

// renderMobileUpdateModal 移动端更新提示居中弹窗：版本对比、更新日志与一键下载/升级（使用 Modal 遮罩防穿透且禁止点击空白处误关）。
func (a *App) renderMobileUpdateModal() {
	c := ui.Current()
	ui.Show(a.updateModalOpen.Get, func() {
		ui.Overlay(func() {
			backdropAttrs := []style.Attr{
				style.Position(style.Absolute),
				style.Top(0),
				style.Left(0),
				style.Right(0),
				style.Bottom(0),
				style.Align(style.Center),
				style.Justify(style.Center),
				style.Background(style.RGBA(0, 0, 0, 0.56)),
			}
			if !a.isHeadless {
				backdropAttrs = append(backdropAttrs,
					style.Enter(style.Opacity(0)),
					style.Exit(style.Opacity(0)),
					ui.Animate(&ui.Transition{Animation: ui.Animation{Spring: vaulSheetSpring}, Opacity: true}),
				)
			}

			ui.Column().Key("mob-upd-backdrop").Style(backdropAttrs...).Modal().Children(func() {
				modalMaxH := func() float32 {
					winH := c.Size().Get().Height
					if winH <= 0 {
						winH = 844
					}
					sa := c.SafeArea().Get()
					return max(float32(240), winH-sa.Top-sa.Bottom-32)
				}
				panelAttrs := []style.Attr{
					style.Width(func() style.Length {
						winW := c.Size().Get().Width
						if winW <= 0 {
							winW = 390
						}
						return style.Px(max(float32(280), min(float32(348), winW-32)))
					}),
					style.MaxHeight(func() style.Length {
						return style.Px(modalMaxH())
					}),
					style.Padding(18),
					style.Radius(20),
					style.Overflow(style.Clip),
					style.Background(func() style.Color { return a.mobilePalette().Surface }),
					// 深色主题下卡片与压暗遮罩明度接近，补一圈极淡描边保证浮层边界清晰
					style.BorderWidth(0.5),
					style.BorderColor(func() style.Color {
						if a.darkMode.Get() {
							return style.RGBA(255, 255, 255, 0.10)
						}
						return a.mobilePalette().Hairline
					}),
					style.Shadow(style.BoxShadow{X: 0, Y: 18, Blur: 48, Spread: -6, Color: style.RGBA(0, 0, 0, 0.36)}),
				}
				if !a.isHeadless {
					panelAttrs = append(panelAttrs,
						style.Enter(style.Y(12), style.Scale(0.94), style.Opacity(0.4)),
						style.Exit(style.Y(8), style.Scale(0.95), style.Opacity(0)),
						ui.Animate(&ui.Transition{Animation: ui.Animation{Spring: vaulSheetSpring}, Pose: true, Opacity: true}),
					)
				}
				ui.Column().Key("mob-upd-card").Role(ui.RoleDialog).Style(panelAttrs...).Children(func() {
					ui.ScrollView().Key("mob-upd-card-scroll").Style(
						style.Width(style.Fill),
						style.MaxHeight(func() style.Length {
							return style.Px(max(float32(204), modalMaxH()-36))
						}),
					).Children(func() {
						ui.Column().Style(style.Width(style.Fill), style.Gap(12)).Children(func() {
							ui.Dynamic(func() {
								_ = a.updateVer.Get()
								mp := a.mobilePalette()
								st := a.snapshotUpdate()
								if st.info == nil {
									return
								}
								info := st.info

								// 顶部图标 + 标题 + 版本对比 + 关闭按钮
								ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(12)).Children(func() {
									ui.Box().Style(style.Width(40), style.Height(40), style.Radius(12), style.Background(mp.AccentSoft), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).Children(func() {
										ui.Icon(iconDownload).Style(style.Width(19), style.Height(19), style.TextColor(mp.Accent))
									})
									ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
										title := "发现新版本"
										if st.readyToRestart {
											title = "新版本已准备就绪"
										}
										ui.Text(title).Style(style.FontSize(17), style.FontWeight(700), style.TextColor(mp.Text), style.SingleLine(true))
										meta := fmt.Sprintf("%s → %s", nonEmptyStr(info.CurrentVersion, "当前"), info.LatestVersion)
										if !info.PublishedAt.IsZero() {
											meta += " · " + info.PublishedAt.Local().Format("2006-01-02")
										}
										ui.Text(meta).Style(style.FontSize(12), style.FontFeatures("tnum"), style.TextColor(mp.TextSub), style.SingleLine(true))
									})
									mobCircleIconBtn(iconClose, 14, 34, mp.TextSub, mp.SurfaceRaised, "关闭").Key("mob-upd-close").Style(style.NoShrink(true)).OnClick(func() {
										a.closeUpdateModal()
									})
								})

								// 安装包信息或更新方式说明
								if modeDesc := updateModeDescription(info, true); modeDesc != "" {
									ui.Text(modeDesc).Style(style.FontSize(12), style.FontFeatures("tnum"), style.TextColor(mp.TextMuted), style.SingleLine(true))
								}

								// 更新日志滚动区
								notes := strings.TrimSpace(info.ReleaseNotes)
								if notes == "" {
									notes = "本次更新包含体验优化与问题修复，可前往发布页查看完整说明。"
								}
								ui.Box().Style(style.Width(style.Fill), style.Radius(12), style.Background(mp.SurfaceRaised), style.Padding(12)).Children(func() {
									ui.ScrollView().Key("mob-upd-notes").Style(
										style.Width(style.Fill),
										style.MaxHeight(func() style.Length {
											return style.Px(min(float32(190), max(float32(72), modalMaxH()*0.34)))
										}),
									).Children(func() {
										ui.Text(notes).Selectable().Style(style.FontSize(13), style.LineHeight(1.65), style.TextColor(mp.TextSub))
									})
								})

								// 下载进度或错误/引导状态
								if st.installing {
									ui.Column().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
										frac := float32(0.35)
										if st.progress >= 0 {
											frac = float32(min(1, max(0, st.progress)))
										}
										ui.Box().Style(style.Width(style.Fill), style.Height(6), style.Radius(3), style.Background(mp.Text.Alpha(0.12)), style.Overflow(style.Clip)).Children(func() {
											ui.Box().Style(style.Height(style.Fill), style.Width(style.Percent(frac*100)), style.Radius(3), style.Background(mp.Accent))
										})
										ui.Row().Style(style.Width(style.Fill), style.Justify(style.SpaceBetween)).Children(func() {
											ui.Text(st.statusText).Style(style.FontSize(12), style.FontFeatures("tnum"), style.TextColor(mp.TextSub))
											if st.total > 0 && st.downloaded <= st.total && st.total > 1 {
												ui.Textf("%s / %s", formatBytes(st.downloaded), formatBytes(st.total)).
													Style(style.FontSize(12), style.FontFeatures("tnum"), style.TextColor(mp.TextMuted), style.NoWrap(true))
											}
										})
									})
								} else if st.statusErr && st.statusText != "" {
									ui.Text(st.statusText).Style(style.FontSize(12), style.TextColor(mp.Danger))
								} else if (st.awaitingPerm || st.systemPending) && st.statusText != "" {
									ui.Text(st.statusText).Style(style.FontSize(12), style.TextColor(mp.Accent))
								}

								// 通栏主操作按钮
								switch {
								case st.readyToRestart:
									mobActionPill(iconRefresh, "立即重启应用", mp.AccentSolid, colorWhite, 44).Key("mob-upd-modal-restart").Style(style.Width(style.Fill)).OnClick(func() {
										a.RestartToApplyUpdate()
									})
								case info.CanSelfInstall:
									lbl := mobileSelfInstallLabel(st)
									mobActionPill(iconDownload, lbl, mp.AccentSolid, colorWhite, 44).Key("mob-upd-modal-install").Style(style.Width(style.Fill)).Disabled(st.installing || st.systemPending).OnClick(func() {
										a.InstallUpdate()
									})
								default:
									dlLbl := "下载安装包"
									if runtime.GOOS == "android" || strings.HasSuffix(strings.ToLower(info.AssetName), ".apk") {
										dlLbl = "下载安装包 (APK)"
									}
									mobActionPill(iconDownload, dlLbl, mp.AccentSolid, colorWhite, 44).Key("mob-upd-modal-dl").Style(style.Width(style.Fill)).OnClick(func() {
										a.OpenUpdateDownload()
									})
								}

								// 底部次级操作行：紧凑内边距确保 360px 窄屏三键完整展示不裁切，同时保持 44px 触控高度
								compactSecBtn := func(key, text string, fg style.Color, onClick func()) {
									btn := ui.ButtonBase().Key(key).FocusRing(false).Label(text).Style(
										style.Grow(1),
										style.Basis(0),
										style.MinWidth(0),
										style.Height(38),
										style.Padding(0, 6),
										style.Radius(19),
										style.HitSlop(3, 0),
										style.Background(mp.SurfaceRaised),
										style.Align(style.Center),
										style.Justify(style.Center),
										style.Cursor(style.CursorPointer),
										style.Pressed(style.Scale(0.95)),
										ui.Animate(&ui.Transition{Animation: ui.Snappy, Pose: true}),
									)
									btn.Children(func() {
										ui.Text(text).Style(style.FontSize(12.5), style.FontWeight(600), style.TextColor(fg), style.NoWrap(true))
									})
									btn.OnClick(onClick)
								}
								ui.Row().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
									if !st.installing {
										compactSecBtn("mob-upd-modal-later", "稍后再说", mp.Text, func() {
											a.closeUpdateModal()
										})
									}
									if !st.readyToRestart && !st.installing {
										compactSecBtn("mob-upd-modal-ign", "忽略此版本", mp.TextSub, func() {
											a.IgnoreCurrentUpdate()
										})
									}
									compactSecBtn("mob-upd-modal-gh", "发布页", mp.TextSub, func() {
										a.OpenReleasePage()
									})
								})
							})
						})
					})
				})
			})
		})
	})
}

// renderMobileUpdateSubPage 移动端设置二级页：软件更新（GitHub Releases 检查 + 一键下载 APK）。
func (a *App) renderMobileUpdateSubPage() {
	autoSig := ui.NewSignal(a.snapshotUpdate().autoCheck)
	ui.Watch(func() bool {
		_ = a.updateVer.Get()
		return a.snapshotUpdate().autoCheck
	}, func(v, _ bool) {
		if autoSig.Peek() != v {
			autoSig.Set(v)
		}
	})

	ui.Dynamic(func() {
		_ = a.updateVer.Get()
		mp := mobilePaletteFor(a.darkMode.Get())
		st := a.snapshotUpdate()
		hasUpdate := st.info != nil && st.info.HasUpdate

		// 1. 当前版本与检查卡片
		ui.Column().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
			ui.Text("版本信息").Style(style.FontSize(12), style.FontWeight(600), style.TextColor(mp.TextMuted), style.Padding(2, 12, 0, 12))
			ui.Column().Style(style.Width(style.Fill), style.Padding(16), style.Gap(12), mobCardStyle(mp, 16)).Children(func() {
				ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(12)).Children(func() {
					ui.Box().Style(style.Width(42), style.Height(42), style.Radius(12), style.Background(mp.AccentSoft), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
						ui.Icon(iconDownload).Style(style.Width(20), style.Height(20), style.TextColor(mp.Accent))
					})
					ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
						ui.Text("MyBilibili "+nonEmptyStr(st.currentVersion, "开发版")).Style(style.FontSize(15.5), style.FontWeight(700), style.FontFeatures("tnum"), style.TextColor(mp.Text))
						ui.Text("自动获取最新正式版本").Style(style.FontSize(12), style.TextColor(mp.TextSub))
					})
				})

				if st.statusText != "" || !st.lastChecked.IsZero() {
					ui.Column().Style(style.Width(style.Fill), style.Gap(3)).Children(func() {
						if st.statusText != "" {
							stColor := updateSuccessColor(mp.Dark)
							if st.statusErr {
								stColor = mp.Danger
							} else if hasUpdate {
								stColor = mp.Accent
							} else if st.checking {
								stColor = mp.TextSub
							}
							ui.Text(st.statusText).Style(style.FontSize(13), style.FontWeight(600), style.TextColor(stColor))
						}
						if !st.lastChecked.IsZero() {
							ui.Text("上次检查："+st.lastChecked.Local().Format("2006-01-02 15:04:05")).
								Style(style.FontSize(11.5), style.FontFeatures("tnum"), style.TextColor(mp.TextMuted))
						}
					})
				}

				chkLbl := "检查更新"
				if st.checking {
					chkLbl = "正在检查…"
				}
				chkBg, chkFg := mp.AccentSolid, colorWhite
				if hasUpdate {
					chkBg, chkFg = mp.SurfaceRaised, mp.Text
				}
				mobActionPill(iconRefresh, chkLbl, chkBg, chkFg, 44).Key("mob-upd-check").Style(style.Width(style.Fill)).Disabled(st.checking).OnClick(func() {
					a.CheckForUpdates(false)
				})

				ui.Box().Style(style.Width(style.Fill), style.Height(0.5), style.Background(mp.Hairline))

				repoShort := "github.com/" + updater.DefaultGitHubRepo
				repoRow := ui.Row().Key("mob-upd-repo").Role(ui.RoleButton).Label("GitHub 地址").Style(
					style.Width(style.Fill),
					style.MinHeight(44),
					style.Padding(4, 2),
					style.Radius(10),
					style.Align(style.Center),
					style.Justify(style.SpaceBetween),
					style.Gap(10),
					style.Cursor(style.CursorPointer),
					style.Pressed(style.Opacity(0.76)),
				)
				repoRow.Children(func() {
					ui.Row().Style(style.Grow(1), style.MinWidth(0), style.Align(style.Center), style.Gap(10)).Children(func() {
						ui.Icon(iconGitHub).Style(style.Width(20), style.Height(20), style.TextColor(mp.Text), style.NoShrink(true))
						ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
							ui.Text("开源仓库").Style(style.FontSize(14), style.FontWeight(600), style.TextColor(mp.Text), style.NoWrap(true))
							ui.Text(repoShort).Style(style.FontSize(12), style.TextColor(mp.TextMuted), style.SingleLine(true))
						})
					})
					ui.Icon(iconExternalLink).Style(style.Width(15), style.Height(15), style.TextColor(mp.TextMuted), style.NoShrink(true))
				})
				repoRow.OnClick(func() {
					a.OpenGitHubRepo()
				})
			})
		})

		// 2. 新版本详情与一键下载 APK 卡片
		if hasUpdate {
			info := st.info
			ui.Column().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
				ui.Text("可用新版本").Style(style.FontSize(12), style.FontWeight(600), style.TextColor(mp.TextMuted), style.Padding(2, 12, 0, 12))
				ui.Column().Style(style.Width(style.Fill), style.Padding(16), style.Gap(12), mobCardStyle(mp, 16)).Children(func() {
					ui.Row().Style(style.Width(style.Fill), style.Justify(style.SpaceBetween), style.Align(style.Center)).Children(func() {
						ui.Text("新版本 "+info.LatestVersion).Style(style.FontSize(16), style.FontWeight(700), style.FontFeatures("tnum"), style.TextColor(mp.Text))
						if !info.PublishedAt.IsZero() {
							ui.Text(info.PublishedAt.Local().Format("2006-01-02")).Style(style.FontSize(12), style.FontFeatures("tnum"), style.TextColor(mp.TextMuted))
						}
					})
					if desc := updateModeDescription(info, true); desc != "" {
						ui.Text(desc).Style(style.FontSize(12), style.FontFeatures("tnum"), style.TextColor(mp.TextSub), style.SingleLine(true))
					}
					notes := strings.TrimSpace(info.ReleaseNotes)
					if notes == "" {
						notes = "本次更新包含体验优化与问题修复。"
					}
					ui.Box().Style(style.Width(style.Fill), style.Radius(12), style.Background(mp.SurfaceRaised), style.Padding(12)).Children(func() {
						ui.Text(notes).Selectable().Style(style.FontSize(13), style.LineHeight(1.65), style.TextColor(mp.TextSub))
					})

					if st.installing {
						ui.Column().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
							frac := float32(0.35)
							if st.progress >= 0 {
								frac = float32(min(1, max(0, st.progress)))
							}
							ui.Box().Style(style.Width(style.Fill), style.Height(6), style.Radius(3), style.Background(mp.Text.Alpha(0.12))).Children(func() {
								ui.Box().Style(style.Height(style.Fill), style.Width(style.Percent(frac*100)), style.Radius(3), style.Background(mp.Accent))
							})
							ui.Row().Style(style.Width(style.Fill), style.Justify(style.SpaceBetween)).Children(func() {
								ui.Text(st.statusText).Style(style.FontSize(12), style.FontFeatures("tnum"), style.TextColor(mp.TextSub))
								if st.total > 0 && st.downloaded <= st.total && st.total > 1 {
									ui.Textf("%s / %s", formatBytes(st.downloaded), formatBytes(st.total)).
										Style(style.FontSize(12), style.FontFeatures("tnum"), style.TextColor(mp.TextMuted), style.NoWrap(true))
								}
							})
						})
					}

					switch {
					case st.readyToRestart:
						mobActionPill(iconRefresh, "立即重启应用", mp.AccentSolid, colorWhite, 44).Key("mob-upd-restart").Style(style.Width(style.Fill)).OnClick(func() {
							a.RestartToApplyUpdate()
						})
					case info.CanSelfInstall:
						lbl := mobileSelfInstallLabel(st)
						mobActionPill(iconDownload, lbl, mp.AccentSolid, colorWhite, 44).Key("mob-upd-install").Style(style.Width(style.Fill)).Disabled(st.installing || st.systemPending).OnClick(func() {
							a.InstallUpdate()
						})
					default:
						dlLbl := "下载安装包"
						if runtime.GOOS == "android" || strings.HasSuffix(strings.ToLower(info.AssetName), ".apk") {
							dlLbl = "下载安装包 (APK)"
						}
						mobActionPill(iconDownload, dlLbl, mp.AccentSolid, colorWhite, 44).Key("mob-upd-dl").Style(style.Width(style.Fill)).OnClick(func() {
							a.OpenUpdateDownload()
						})
					}
					ui.Row().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
						mobActionPill(nil, "GitHub 发布页", mp.SurfaceRaised, mp.Text, 38).Key("mob-upd-gh").Style(style.Grow(1)).OnClick(func() {
							a.OpenReleasePage()
						})
						mobActionPill(nil, "忽略此版本", mp.SurfaceRaised, mp.TextSub, 38).Key("mob-upd-ign").Style(style.Grow(1)).OnClick(func() {
							a.IgnoreCurrentUpdate()
						})
					})
				})
			})
		}
	})

	// 3. 自动检查开关（独立于 updateVer 动态重绘之外，保持稳定信号与平滑切换动画）
	ui.Column().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
		ui.Text("检查策略").Style(
			style.FontSize(12),
			style.FontWeight(600),
			style.TextColor(func() style.Color { return a.mobilePalette().TextMuted }),
			style.Padding(2, 12, 0, 12),
		)
		ui.Column().Style(
			style.Width(style.Fill),
			style.Padding(14, 16),
			style.Dynamic(func() style.Attr { return mobCardStyle(a.mobilePalette(), 16) }),
		).Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Justify(style.SpaceBetween), style.Align(style.Center), style.Gap(12)).Children(func() {
				ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
					ui.Text("启动时自动检查更新").Style(style.FontSize(14.5), style.FontWeight(600), style.TextColor(func() style.Color { return a.mobilePalette().Text }))
					ui.Text("启动后自动检查新版本，有新版时弹窗提示").Style(style.FontSize(12), style.TextColor(func() style.Color { return a.mobilePalette().TextSub }))
				})
				mobSwitch(autoSig, "启动时自动检查更新", func() {
					a.ToggleAutoCheckUpdate()
				}).Key("mob-upd-auto")
			})
		})
	})
}

func updateSuccessColor(dark bool) style.Color {
	if dark {
		return style.Hex("#34D399")
	}
	return style.Hex("#16A34A")
}

func nonEmptyStr(s, fallback string) string {
	if strings.TrimSpace(s) != "" {
		return s
	}
	return fallback
}
