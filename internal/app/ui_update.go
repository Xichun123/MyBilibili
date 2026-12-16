package app

import (
	"context"
	"fmt"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/mobile"

	"mybilibili/internal/updater"
)

type updateSnapshot struct {
	currentVersion string
	checking       bool
	installing     bool
	readyToRestart bool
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

// ToggleAutoCheckUpdate 切换启动时静默检查更新并持久化。
func (a *App) ToggleAutoCheckUpdate() {
	a.dataMu.Lock()
	next := !a.autoCheckUpdate
	a.autoCheckUpdate = next
	a.dataMu.Unlock()
	_ = a.store.SetAutoCheckUpdate(next)
	if next {
		a.showToast("已开启启动时自动检查更新")
	} else {
		a.showToast("已关闭启动时自动检查更新")
	}
}

// CheckForUpdates 向 GitHub 检查最新版本（silent=true 用于启动静默检查，不打扰用户）。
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
		a.updateStatusText = "正在从 GitHub 检查更新…"
		a.updateStatusErr = false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	a.updateCancel = cancel
	a.dataMu.Unlock()
	a.invalidate()

	go func() {
		defer cancel()
		info, err := a.updaterSvc.Check(ctx)

		a.dataMu.Lock()
		a.updateChecking = false
		a.updateCancel = nil
		ignored := a.ignoredUpdateVer
		if err != nil {
			if !silent {
				a.updateStatusText = err.Error()
				a.updateStatusErr = true
			}
			a.dataMu.Unlock()
			if !silent {
				a.showToast(err.Error())
			} else {
				a.invalidate()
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
				if info.LatestVersion != ignored {
					toast = "发现新版本 " + info.LatestVersion + "，可在设置中查看更新"
				}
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
		if openModal && runtime.GOOS != "android" && runtime.GOOS != "ios" {
			a.updateModalOpen = true
		}
		a.dataMu.Unlock()

		if toast != "" {
			a.showToast(toast)
		} else {
			a.invalidate()
		}
	}()
}

// InstallUpdate 开始下载并安装更新：桌面签名发布包走应用内自动覆盖，其他安装或 Android 跳转浏览器下载安装包。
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
	a.updateProgress = 0
	a.updateDownloaded = 0
	a.updateTotal = 0
	a.updateStatusText = "正在下载并校验更新包…"
	a.updateStatusErr = false
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	a.updateCancel = cancel
	a.dataMu.Unlock()
	a.invalidate()

	go func() {
		defer cancel()
		var lastReport time.Time
		err := info.Install(ctx, func(downloaded, total int64) {
			now := time.Now()
			if total > 0 && downloaded < total && now.Sub(lastReport) < 120*time.Millisecond {
				return
			}
			lastReport = now
			pct := float64(-1)
			if total > 0 {
				pct = min(1, max(0, float64(downloaded)/float64(total)))
			}
			a.dataMu.Lock()
			a.updateDownloaded = downloaded
			a.updateTotal = total
			a.updateProgress = pct
			if pct >= 0 {
				a.updateStatusText = fmt.Sprintf("正在下载更新… %d%%", int(pct*100+0.5))
			} else {
				a.updateStatusText = fmt.Sprintf("正在下载更新… %s", formatBytes(downloaded))
			}
			a.dataMu.Unlock()
			a.invalidate()
		})

		a.dataMu.Lock()
		a.updateInstalling = false
		a.updateCancel = nil
		if err != nil {
			a.updateStatusText = "更新安装失败：" + err.Error()
			a.updateStatusErr = true
			a.dataMu.Unlock()
			a.showToast("更新安装失败：" + err.Error())
			return
		}
		a.updateProgress = 1
		a.updateReadyToRestart = true
		a.updateStatusText = "新版本已就绪，重启应用后生效"
		a.updateStatusErr = false
		a.dataMu.Unlock()
		a.showToast("新版本已下载就绪，重启后立即生效")
	}()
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

// IgnoreCurrentUpdate 忽略当前检测到的新版本提醒（静默检查不再提示该版本）。
func (a *App) IgnoreCurrentUpdate() {
	a.dataMu.Lock()
	var ver string
	if a.updateInfo != nil {
		ver = a.updateInfo.LatestVersion
	}
	if ver != "" {
		a.ignoredUpdateVer = ver
	}
	a.updateModalOpen = false
	a.dataMu.Unlock()
	if ver != "" {
		_ = a.store.SetIgnoredUpdateVersion(ver)
		a.showToast("已忽略版本 " + ver + " 的提醒")
	} else {
		a.invalidate()
	}
}

func (a *App) openUpdateModal() {
	a.dataMu.Lock()
	a.updateModalOpen = true
	a.dataMu.Unlock()
	a.invalidate()
}

func (a *App) closeUpdateModal() {
	a.dataMu.Lock()
	a.updateModalOpen = false
	a.dataMu.Unlock()
	a.invalidate()
}

func (a *App) isUpdateModalOpen() bool {
	a.dataMu.RLock()
	open := a.updateModalOpen
	a.dataMu.RUnlock()
	return open
}

// renderDesktopUpdateSettingsCard 桌面端「外观与设置」中的软件更新分组卡片。
func (a *App) renderDesktopUpdateSettingsCard(c *ui.Context, pal Palette) {
	st := a.snapshotUpdate()
	hasUpdate := st.info != nil && st.info.HasUpdate

	ui.Column(c).FillWidth().Gap(8).Children(func() {
		ui.Text(c, "软件更新").FontSize(12.5).FontWeight(700).TextColor(pal.TextMuted).PaddingLeft(4)
		card := ui.Column(c).FillWidth().Padding(16, 20).Gap(14)
		deskCardStyle(card, pal, 16)
		card.Children(func() {
			// 第一行：当前版本与来源 + 主操作按钮
			ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(16).Children(func() {
				ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
					ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
						verLabel := "当前版本 " + nonEmptyStr(st.currentVersion, "开发构建")
						ui.Text(c, verLabel).FontSize(14).FontWeight(600).FontFeatures("tnum").TextColor(pal.Text)
						if st.readyToRestart {
							ui.Box(c).Padding(2, 8).Radius(999).Background(ui.Hex("#16A34A").Alpha(0.16)).Children(func() {
								ui.Text(c, "待重启升级").FontSize(11).FontWeight(600).TextColor(updateSuccessColor(pal.Dark)).NoWrap()
							})
						} else if hasUpdate {
							ui.Box(c).Padding(2, 8).Radius(999).Background(pal.AccentSoft).Children(func() {
								ui.Text(c, "新版本 "+st.info.LatestVersion).FontSize(11).FontWeight(600).FontFeatures("tnum").TextColor(pal.Accent).NoWrap()
							})
						}
					})
					ui.Text(c, "更新源：GitHub Releases（"+updater.DefaultGitHubRepo+"）").FontSize(12).TextColor(pal.TextMuted).SingleLine()
				})

				ui.Row(c).AlignItems(ui.Center).Gap(8).Shrink(0).Children(func() {
					switch {
					case st.readyToRestart:
						if ui.PrimaryButton(c.Key("upd-restart-now"), "立即重启应用").Clicked() {
							a.RestartToApplyUpdate()
						}
					case hasUpdate:
						primaryLbl := "前往下载"
						if st.info.CanSelfInstall {
							primaryLbl = "下载并更新"
						}
						if st.installing {
							primaryLbl = "正在下载…"
						}
						if ui.PrimaryButton(c.Key("upd-action"), primaryLbl).Disabled(st.installing).Clicked() {
							a.InstallUpdate()
						}
						if ui.Button(c.Key("upd-detail"), "更新日志").Clicked() {
							a.openUpdateModal()
						}
					default:
						chkLbl := "检查更新"
						if st.checking {
							chkLbl = "检查中…"
						}
						if ui.PrimaryButton(c.Key("upd-check"), chkLbl).Disabled(st.checking || st.installing).Clicked() {
							a.CheckForUpdates(false)
						}
					}
					if hasUpdate && !st.readyToRestart {
						if ui.Button(c.Key("upd-recheck"), "重新检查").Disabled(st.checking || st.installing).Clicked() {
							a.CheckForUpdates(false)
						}
					}
				})
			})

			// 下载进度条（桌面应用内更新下载期间显示）
			if st.installing {
				ui.Column(c).FillWidth().Gap(6).Children(func() {
					frac := float32(0.35)
					if st.progress >= 0 {
						frac = float32(min(1, max(0, st.progress)))
					}
					ui.Box(c).FillWidth().Height(6).Radius(3).Background(pal.Text.Alpha(0.12)).Clip().Children(func() {
						ui.Box(c).FillHeight().WidthPercent(frac * 100).Radius(3).Background(pal.Accent)
					})
					ui.Row(c).FillWidth().Justify(ui.SpaceBetween).Children(func() {
						ui.Text(c, st.statusText).FontSize(11.5).FontFeatures("tnum").TextColor(pal.TextSecondary)
						if st.total > 0 {
							ui.Textf(c, "%s / %s", formatBytes(st.downloaded), formatBytes(st.total)).
								FontSize(11.5).FontFeatures("tnum").TextColor(pal.TextMuted).NoWrap()
						}
					})
				})
			} else if st.statusText != "" || !st.lastChecked.IsZero() {
				ui.Row(c).FillWidth().Gap(14).AlignItems(ui.Center).Wrap().Children(func() {
					if !st.lastChecked.IsZero() {
						ui.Text(c, "上次检查："+st.lastChecked.Local().Format("2006-01-02 15:04:05")).
							FontSize(12).FontFeatures("tnum").TextColor(pal.TextMuted)
					}
					if st.statusText != "" && !(hasUpdate && !st.readyToRestart && !st.statusErr && !st.checking) {
						stColor := updateSuccessColor(pal.Dark)
						if st.statusErr {
							stColor = pal.Danger
						} else if st.checking {
							stColor = pal.TextSecondary
						}
						ui.Text(c, st.statusText).FontSize(12).FontWeight(500).TextColor(stColor)
					}
				})
			}

			ui.Box(c).FillWidth().Height(1).Background(pal.Border)

			// 第二行：启动时自动检查更新开关
			ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(16).Children(func() {
				ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
					ui.Text(c, "启动时自动检查更新").FontSize(14).FontWeight(600).TextColor(pal.Text)
					ui.Text(c, "启动后在后台静默检查 GitHub 新版本，仅在发现未忽略的新版本时轻提示").
						FontSize(12).TextColor(pal.TextMuted)
				})
				if deskSwitch(c.Key("upd-auto"), st.autoCheck, "启动时自动检查更新", pal) {
					a.ToggleAutoCheckUpdate()
				}
			})
		})
	})
}

// renderDesktopUpdateModal 桌面端更新详情与一键升级居中弹窗（严格位于半透明遮罩之上）。
func (a *App) renderDesktopUpdateModal(c *ui.Context, pal Palette) {
	st := a.snapshotUpdate()
	if st.info == nil {
		a.closeUpdateModal()
		return
	}
	info := st.info
	winW, _ := c.Size()
	modalW := float32(468)
	if winW > 0 && winW-32 < modalW {
		modalW = max(float32(300), winW-32)
	}

	ui.Box(c.Key("desk-upd-layer")).Absolute().Top(0).Left(0).Right(0).Bottom(0).Children(func() {
		scrim := ui.ButtonBase(c.Key("desk-upd-scrim")).Absolute().Top(0).Left(0).Right(0).Bottom(0).
			Background(pal.Overlay).FocusRing(false).Label("关闭更新遮罩")
		if scrim.Clicked() {
			a.closeUpdateModal()
		}
		// 居中容器与遮罩同为 Absolute 兄弟节点，确保弹窗严格绘制并命中在半透明遮罩之上
		ui.Column(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).AlignItems(ui.Center).Justify(ui.Center).PassThrough().Children(func() {
			card := ui.Column(c.Key("desk-upd-card")).Width(modalW).Padding(22).Gap(14)
			deskCardStyle(card, pal, 16)
			card.Shadow(0, 20, 56, -8, ui.RGBA(0, 0, 0, 0.34))
			card.Clicked() // 拦截弹窗内空白点击，避免误触背板关闭
			if card.Shortcut(0, ui.KeyEscape) {
				a.closeUpdateModal()
			}
			if !a.isHeadless {
				entered := ui.Local(card, "modal-in", func() bool { return false })
				pose := ui.Pose{}
				if !*entered {
					pose, *entered = ui.Pose{Y: 14, Scale: 0.96, Fade: 0.55}, true
					c.Invalidate()
				}
				card.AnimatePose(pose, ui.Animation{Spring: vaulSheetSpring})
			}

			card.Children(func() {
				// 顶部标题行
				ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(10).Children(func() {
					ui.Row(c).AlignItems(ui.Center).Gap(10).Children(func() {
						ui.Box(c).Size(34, 34).Radius(10).Background(pal.AccentSoft).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
							ui.Icon(c, iconDownload).Size(17, 17).TextColor(pal.Accent)
						})
						ui.Column(c).Gap(2).Children(func() {
							title := "发现新版本"
							if st.readyToRestart {
								title = "新版本已准备就绪"
							}
							ui.Text(c, title).FontSize(16).FontWeight(700).TextColor(pal.Text)
							meta := fmt.Sprintf("%s  →  %s", nonEmptyStr(info.CurrentVersion, "当前"), info.LatestVersion)
							if !info.PublishedAt.IsZero() {
								meta += "  ·  " + info.PublishedAt.Local().Format("2006-01-02")
							}
							ui.Text(c, meta).FontSize(12).FontFeatures("tnum").TextColor(pal.TextMuted)
						})
					})
					if iconButton(c.Key("upd-modal-close"), iconClose, 15, pal.TextSecondary, "关闭").MarginRight(-6).Clicked() {
						a.closeUpdateModal()
					}
				})

				// 更新方式说明标签
				modeDesc := "来源：GitHub Releases"
				if info.CanSelfInstall {
					modeDesc = "支持应用内自动验签下载，完成后一键重启升级"
				} else if info.AssetName != "" {
					if info.AssetSize > 0 {
						modeDesc = fmt.Sprintf("已匹配当前平台安装包：%s（%s）", info.AssetName, formatBytes(info.AssetSize))
					} else {
						modeDesc = "已匹配当前平台安装包：" + info.AssetName
					}
				}
				ui.Text(c, modeDesc).FontSize(12).TextColor(pal.TextSecondary)

				// 更新日志滚动区
				notes := strings.TrimSpace(info.ReleaseNotes)
				if notes == "" {
					notes = "本次更新包含功能体验优化与问题修复，可点击下方链接查看完整发布说明。"
				}
				ui.Box(c).FillWidth().Radius(12).Background(pal.Canvas).Padding(12, 14).Children(func() {
					ui.Scroll(c.Key("desk-upd-notes")).FillWidth().MaxHeight(210).Children(func() {
						ui.Text(c, notes).FontSize(12.5).LineHeight(1.55).TextColor(pal.TextSecondary)
					})
				})

				// 下载进度条或错误状态
				if st.installing {
					ui.Column(c).FillWidth().Gap(6).Children(func() {
						frac := float32(0.35)
						if st.progress >= 0 {
							frac = float32(min(1, max(0, st.progress)))
						}
						ui.Box(c).FillWidth().Height(6).Radius(3).Background(pal.Text.Alpha(0.12)).Clip().Children(func() {
							ui.Box(c).FillHeight().WidthPercent(frac * 100).Radius(3).Background(pal.Accent)
						})
						ui.Row(c).FillWidth().Justify(ui.SpaceBetween).Children(func() {
							ui.Text(c, st.statusText).FontSize(12).FontFeatures("tnum").TextColor(pal.TextSecondary)
							if st.total > 0 {
								ui.Textf(c, "%s / %s", formatBytes(st.downloaded), formatBytes(st.total)).
									FontSize(12).FontFeatures("tnum").TextColor(pal.TextMuted).NoWrap()
							}
						})
					})
				} else if st.statusErr && st.statusText != "" {
					ui.Text(c, st.statusText).FontSize(12).TextColor(pal.Danger)
				}

				// 底部按钮区
				ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(8).Children(func() {
					ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
						if !st.readyToRestart && !st.installing {
							if ui.Button(c.Key("upd-modal-ignore"), "忽略此版本").Clicked() {
								a.IgnoreCurrentUpdate()
							}
						}
						if ui.Button(c.Key("upd-modal-github"), "发布页").Clicked() {
							a.OpenReleasePage()
						}
					})
					ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
						if !st.installing {
							if ui.Button(c.Key("upd-modal-later"), "稍后再说").Clicked() {
								a.closeUpdateModal()
							}
						}
						switch {
						case st.readyToRestart:
							if ui.PrimaryButton(c.Key("upd-modal-restart"), "立即重启应用").Clicked() {
								a.RestartToApplyUpdate()
							}
						case info.CanSelfInstall:
							lbl := "下载并更新"
							if st.installing {
								lbl = "正在下载…"
							}
							if ui.PrimaryButton(c.Key("upd-modal-install"), lbl).Disabled(st.installing).Clicked() {
								a.InstallUpdate()
							}
						default:
							if ui.PrimaryButton(c.Key("upd-modal-dl"), "下载安装包").Clicked() {
								a.OpenUpdateDownload()
							}
						}
					})
				})
			})
		})
	})
}

// renderMobileUpdateSubPage 移动端设置二级页：软件更新（GitHub Releases 检查 + 一键下载 APK）。
func (a *App) renderMobileUpdateSubPage(c *ui.Context, mp mobilePalette) {
	st := a.snapshotUpdate()
	hasUpdate := st.info != nil && st.info.HasUpdate

	// 1. 当前版本与检查卡片
	ui.Column(c).FillWidth().Gap(8).Children(func() {
		ui.Text(c, "版本信息").FontSize(12).FontWeight(600).TextColor(mp.TextMuted).Padding(2, 12, 0, 12)
		card := ui.Column(c).FillWidth().Padding(16).Gap(12)
		mobCardStyle(card, mp, 16)
		card.Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(12).Children(func() {
				ui.Box(c).Size(42, 42).Radius(12).Background(mp.AccentSoft).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
					ui.Icon(c, iconDownload).Size(20, 20).TextColor(mp.Accent)
				})
				ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
					ui.Text(c, "MyBilibili "+nonEmptyStr(st.currentVersion, "开发版")).FontSize(15.5).FontWeight(700).FontFeatures("tnum").TextColor(mp.Text)
					ui.Text(c, "更新源：GitHub Releases").FontSize(12).TextColor(mp.TextSub)
				})
			})

			if st.statusText != "" || !st.lastChecked.IsZero() {
				ui.Column(c).FillWidth().Gap(3).Children(func() {
					if st.statusText != "" {
						stColor := updateSuccessColor(mp.Dark)
						if st.statusErr {
							stColor = mp.Danger
						} else if hasUpdate {
							stColor = mp.Accent
						} else if st.checking {
							stColor = mp.TextSub
						}
						ui.Text(c, st.statusText).FontSize(13).FontWeight(600).TextColor(stColor)
					}
					if !st.lastChecked.IsZero() {
						ui.Text(c, "上次检查："+st.lastChecked.Local().Format("2006-01-02 15:04:05")).
							FontSize(11.5).FontFeatures("tnum").TextColor(mp.TextMuted)
					}
				})
			}

			chkLbl := "检查更新"
			if st.checking {
				chkLbl = "正在检查…"
			}
			chkBg, chkFg := mp.Accent, colorWhite
			if hasUpdate {
				chkBg, chkFg = mp.SurfaceRaised, mp.Text
			}
			btn := mobActionPill(c.Key("mob-upd-check"), iconRefresh, chkLbl, chkBg, chkFg, 42).FillWidth().Disabled(st.checking)
			if btn.Clicked() {
				a.CheckForUpdates(false)
			}
		})
	})

	// 2. 新版本详情与一键下载 APK 卡片
	if hasUpdate {
		info := st.info
		ui.Column(c).FillWidth().Gap(8).Children(func() {
			ui.Text(c, "可用新版本").FontSize(12).FontWeight(600).TextColor(mp.TextMuted).Padding(2, 12, 0, 12)
			card := ui.Column(c).FillWidth().Padding(16).Gap(12)
			mobCardStyle(card, mp, 16)
			card.Children(func() {
				ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "新版本 "+info.LatestVersion).FontSize(16).FontWeight(700).FontFeatures("tnum").TextColor(mp.Text)
					if !info.PublishedAt.IsZero() {
						ui.Text(c, info.PublishedAt.Local().Format("2006-01-02")).FontSize(12).FontFeatures("tnum").TextColor(mp.TextMuted)
					}
				})
				if info.AssetName != "" {
					assetDesc := info.AssetName
					if info.AssetSize > 0 {
						assetDesc += " · " + formatBytes(info.AssetSize)
					}
					ui.Text(c, assetDesc).FontSize(12).FontFeatures("tnum").TextColor(mp.TextSub).SingleLine()
				}
				notes := strings.TrimSpace(info.ReleaseNotes)
				if notes == "" {
					notes = "本次更新包含体验优化与问题修复。"
				}
				ui.Box(c).FillWidth().Radius(12).Background(mp.SurfaceRaised).Padding(12).Children(func() {
					ui.Text(c, notes).FontSize(13).LineHeight(1.5).TextColor(mp.TextSub)
				})

				dlLbl := "下载安装包"
				lowAsset := strings.ToLower(info.AssetName)
				isIOSPkg := runtime.GOOS == "ios" || strings.HasSuffix(lowAsset, ".ipa")
				if runtime.GOOS == "android" || strings.HasSuffix(lowAsset, ".apk") {
					dlLbl = "下载安装包 (APK)"
				} else if isIOSPkg {
					dlLbl = "下载安装包 (IPA)"
				}
				if mobActionPill(c.Key("mob-upd-dl"), iconDownload, dlLbl, mp.Accent, colorWhite, 42).FillWidth().Clicked() {
					a.OpenUpdateDownload()
				}
				if isIOSPkg {
					ui.Text(c, "提示：Safari 无法直接安装 .ipa，下载后请通过 AltStore / SideStore / Sideloadly / TrollStore 侧载安装。").
						FontSize(11.5).LineHeight(1.45).TextColor(mp.TextMuted)
				}
				ui.Row(c).FillWidth().Gap(8).Children(func() {
					if mobActionPill(c.Key("mob-upd-gh"), nil, "GitHub 发布页", mp.SurfaceRaised, mp.Text, 38).Grow(1).Clicked() {
						a.OpenReleasePage()
					}
					if mobActionPill(c.Key("mob-upd-ignore"), nil, "忽略此版本", mp.SurfaceRaised, mp.TextSub, 38).Grow(1).Clicked() {
						a.IgnoreCurrentUpdate()
					}
				})
			})
		})
	}

	// 3. 自动检查开关
	ui.Column(c).FillWidth().Gap(8).Children(func() {
		ui.Text(c, "检查策略").FontSize(12).FontWeight(600).TextColor(mp.TextMuted).Padding(2, 12, 0, 12)
		card := ui.Column(c).FillWidth().Padding(14, 16)
		mobCardStyle(card, mp, 16)
		card.Children(func() {
			ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(12).Children(func() {
				ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
					ui.Text(c, "启动时自动检查更新").FontSize(14.5).FontWeight(600).TextColor(mp.Text)
					ui.Text(c, "后台静默检查 GitHub 新版本，有新版时轻提示").FontSize(12).TextColor(mp.TextSub)
				})
				autoOn := st.autoCheck
				if mobile.Switch(c.Key("mob-upd-auto"), &autoOn).Changed() {
					a.ToggleAutoCheckUpdate()
				}
			})
		})
	})
}

func updateSuccessColor(dark bool) ui.Color {
	if dark {
		return ui.Hex("#34D399")
	}
	return ui.Hex("#16A34A")
}

func nonEmptyStr(s, fallback string) string {
	if strings.TrimSpace(s) != "" {
		return s
	}
	return fallback
}
