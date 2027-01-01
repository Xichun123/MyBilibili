# MyBilibili 项目状态

## 当前任务

已完成 MyGo 升级至 `v1.0.0-beta.20` 并切换日期版本号（首个日期版本 `27.0101.1`）：
- **版本号规范**：改用 `YY.MMDD.N`；`release.yml` 校验格式并显式注入 Android `versionCode = YY×1000000 + MMDD×100 + N`（MyGo 默认 `major×10000+minor×100+patch` 推导在跨年时会倒退）。
- **beta.20 差异核对**：逐项比对 beta.19→beta.20 源码与文档，本次为缺陷修复与平台打磨（Linux 最低 GTK 降至 4.6、音频输出采样率自动回退、Windows 安装/卸载自动退出运行中的应用、触控滚动命中修正等），无可替换现有自研模块的新能力；`PullToRefresh` 底部越界阻尼与 `overscrollStretch` 相关代码未变，Android 仍无内置 Media3 播放器与自更新，相关自研实现保留。唯一迁移：移动端原视频舞台删除手算 `宽×9/16` 高度，改用原生 `style.AspectRatio(16.0/9)`（修正原先按窗口宽估算导致的比例偏差）。
- **测试修正**：`TestLiveDiscoverSources` 改为比较整期榜单序列（全站音乐榜榜首可连续多期相同）。

已完成 MyGo 框架升级至 `v1.0.0-beta.19` 及全端原生 API 深度迁移（零兼容性残留）：
- **依赖、启动回滚、Android 配置与全桌面 CI 瘦身（`go.mod` / `main.go` / `mygo.json` / `AndroidManifest.xml` / `.github/workflows/release.yml`）**：升级 `github.com/egoist/mygo` 至 `v1.0.0-beta.19`（`go tool mygo version` 确认 `1.0.0-beta.19`）；桌面端启动单实例锁后接入 `mygo.Updater.JudgeStart()` 保护 `app.New(...)` 启动期崩溃自动回滚，并在就绪后单次读取 `mygo.Updater.RolledBack()` 联动日志与 `App.NotifyUpdateRolledBack` 提示；`mygo.json` 启用原生 `android.cleartextLocalhost: true` 并移除 5 项与 `AndroidManifest.xml` 重复的权限，彻底删除自定义 `mybilibili_network_security_config.xml`；发版流水线将 `GOFLAGS=-tags=mygo_nowebview` 扩展至 macOS / Windows / Linux 全部桌面目标。
- **桌面端与共享主题原语原生迁移（`theme.go` / `app.go` / `ui_main.go` / `ui_pages.go` / `ui_nowplaying.go` / `ui_comments.go` / `ui_desk.go` / `ui_tray.go` / `ui_update.go`）**：`buildUITheme` 配置 `MenuHighlight`/`MenuHighlightText` 统一绘制型菜单高亮；删除自绘 `deskSwitch` 与死包装 `ToggleWebDAVAutoSync`/`ToggleAutoCheckUpdate`，全部 7 处桌面开关与移动更新开关迁至原生 `ui.Switch`（经局部 `ui.Themed` 覆写关闭态 `Border` 保障浅/深卡片与白钮均 ≥ 3:1 WCAG 非文本对比度）；`deskSpringSegmented` 升级至 `ui.SegmentedBase` 获得真实 `RoleRadioGroup`/`RoleRadio`、方向键与 `Home`/`End` 漫游焦点；Toast 迁至原生 `ui.ToastViewportBase` + `c.AddToast`/`c.CloseToast`（按 `mainCtx` 隔离托盘与歌词子窗并支持挂载前队列），删除旧 `toastMsg`/`toastKind`/`toastSeq` 与 `renderToast`；全屏播放页、歌词与评论面板全面接入 `ui.Themed(npDarkTheme())` 并删除全部手工 `.ScrollbarStyle(...)`；桌面悬浮歌词启用 Linux 支持（`darwin || windows || linux`），以原生 `Window.SetInputRegion` + 根/解锁槽 `OnHover` 彻底替换 120ms `CursorScreenPoint` 轮询与 `SetIgnoreMouseEvents`；双端更新弹窗迁至原生 `ui.DialogBase` + 零闪烁 `refusable`（`ui.Watch`）拒关守卫；修复桌面 `scrubber` 与托盘 `trayVolumeSlider` 的 `PointerCancel` 卡死缺陷。
- **移动端原生迁移与手势收敛（`ui_mobile.go` / `ui_room.go` / `ui_import.go` / `title_display.go` / `internal/plimport/text.go` / `e2e/tests/{app,android}.e2e.ts`）**：删除 `mobSwitch` 并完全移除 `github.com/egoist/mygo/ui/mobile` 依赖，移动端全部 4 处设置开关迁至共享原生 `ui.Switch`（`HitSlop(12, 4)` 达 `≥ 44×44` 热区 + `Haptics.Light()`）；`mobSegmentedControl` 迁至 `ui.SegmentedBase`，底栏导航接入 `RoleTabList`/`FocusGroup(Horizontal)`；`mobScrubber` 修复 `PointerCancel` 并追加 `.DragAxis()`，迷你播放条追加 `.DragAxis()`，全屏播放页与底部抽屉接入 `.DragAxis(Vertical)`、`ev.Window.Y` 坐标与 `PointerCancel` 回弹并移除重复拖拽挂载；清理 23 处因 beta.18 原生触控预点击失焦而冗余的 `OnClick` `c.Blur()`（保留全部 `OnSubmit`/`Escape`/`Back`/滑动关闭失焦）；顺手补齐 `plimport` 纯文本歌单解析对中文输入法全角连字符 `－` 的切分支持；同步更新桌面与移动 E2E 脚本中 12 处分段控件选择器为 `'radio'`，并适配原生 `ToastViewportBase` 退出提示无障碍节点、中文输入法（WeType）候选提交与无限流歌单分页总数增长断言。
- **已完成验证**：`go tool mygo vet .`（0 警告）、`go vet ./...`（0 警告）、`go tool mygo native check internal/androidmedia`（通过）、`go test -race -count=1 ./...`（全仓 20/20 测试包全通过，含全部 `TestPerfBudget*`、房间头像零重建、分段无障碍、原生开关对比度、`PointerCancel` 与更新弹窗拒关回归）、macOS `.app`（`-tags=mygo_nowebview`）打包 + `MYBILI_SMOKE_EXIT=1` 冒烟与真窗口 E2E（`npm run test:mac`，2/2，19.03s）全通过、Windows/Linux（`-tags=mygo_nowebview,mygo_updates`）交叉编译通过、Android arm64 APK/AAB 打包并通过 `aapt2` 核验原生 `networkSecurityConfig` 与组件清单合并、9 张桌面/移动深浅双主题无头渲染截图视觉复核零缺陷，以及 **Android 物理真机 E2E 全通过**（`PKJ110` / Android 17，以独立隔离包名 `com.mybilibili.debug` 测试并卸载清理，用户正式版 `com.mybilibili` 全程零触碰；`npm run test:android` 1/1 通过，总耗时 144.79s，`logcat` 零崩溃日志）。

## 下一步与阻塞

1. **当前阻塞**：无。
2. **下一步**：全端静态、竞态、构建、双主题视觉与 macOS / Android 双端真机 E2E 均已闭环通过，等待用户确认提交/推送与发版。
3. **后续候选（未批准，不自动开工）**：
   - Android 横屏全屏手势快进与日常听歌细节打磨。
   - 桌面端与手机端 WebDAV 双向合并同步的实机联动复测。
   - 按需扩展 iOS 端。

## 当前有效结论与范围边界

### 已确认的产品取舍与否决项
- **暂不做**：动态音量均衡、空降助手（用户明确跳过）。
- **「一起听」边界**：需同时兼容二人局与多人小房间（默认上限 16 人，支持自由共控 / 房主主控、房主转让与退房顺延）；**暂不做语音连麦、快捷表情与文字弹幕**。
- **更新策略**：更新弹窗**禁止点击空白遮罩关闭**，仅由弹窗按钮关闭；Android 端采用应用内 Ed25519 验签增量更新（`bsdiff + DEFLATE` 二进制差分合包，失败自动回退完整 APK）并通过原生 `PackageInstaller` 拉起安装，未发签名清单时平滑降级浏览器下载。
- **发现与搜索**：发现页含 5 个分段（猜你喜欢 / 热歌榜 / 新歌速递 / 歌单 / 音乐区；移动端精简为 推荐 / 热歌 / 新歌 / 歌单 / 音乐区）；热歌榜主源为 B 站官方「全站音乐榜」周榜；「歌单」板块聚焦 B 站真实多 P 歌单视频（过滤单曲循环与不分 P 串烧，校验 `≥ 5P`，含精选/华语/欧美/日语·ACG/纯音乐/粤语/学习 7 分类）。搜索页提供「单曲 / 歌单」双维度筛选（「歌单」模式检索真实多 P 歌单 `≥ 3P`、剥离通用词并过滤无关跨主题噪声，切换维度自动补查并缓存复用），不设写死热词，仅保留本地最近搜索。
- **桌面端右键菜单**：桌面端曲目列表行（我喜欢的音乐、搜索、本地歌单、B 站收藏、视频分 P 详情、最近播放）、离线下载行、发现/搜索卡片、待播队列抽屉行与侧边栏本地歌单均挂载 MyGo 原生 `ContextMenu`（按需动态构建、零常驻信号订阅），覆盖立即播放、下一首播放、看原视频/MV、喜欢/取消喜欢、一级子菜单直加歌单、移除、离线下载/删缓存、查看全部分集、复制链接与浏览器打开。
- **默认体验与隐私**：原视频（MV）剧场与全屏模式默认隐藏叠加歌词（按 `L` 或按钮可临时开启）；WebDAV 同步绝不上传 B 站登录态与密码，「一起听」本机昵称配置亦仅存本机。
- **「一起听」服务与加入体验**：固定直连官方房间中继（`https://comusic.ixichun.com`），不提供自定义房间服务器配置；支持 `mybilibili://room/<CODE>` 协议唤醒、官网邀请直达页（`https://mybilibili.ixichun.com/join/<CODE>`）、搜索框粘贴邀请链接/口令直达、打开弹窗时单次剪贴板识别一键加入与「粘贴并加入」。
- **跨平台歌单导入**：单智能输入框自动识别 7 大平台公开歌单链接/短链/分享文案（网易云、QQ 音乐、汽水音乐、酷狗及酷狗码、酷我、Spotify、Apple Music）与纯文本/CSV/M3U 文件；仅在纯数字 ID 存在平台歧义时渐进显露来源选择。B 站匹配采用游客态无个性化搜索 + 温控串行限速（遇连续风控自动暂停），按歌名/歌手/时长/版本词一致性/B 站分区打分并缓存 Top 8 候选供零请求秒换源与选分 P；保存歌单时自动保留原平台歌名与歌手，网易云来源同步批量绑定歌曲 ID（歌词与评论即刻生效）。
- **智能精简标题与曲目信息编辑**：按「手动编辑 → 跨平台导入原歌名 → 网易云绑定 → 本地保守精简 → B 站原标题」四级优先级统一全端展示（列表、卡片、底栏/迷你条、全屏播放页、托盘、悬浮歌词兜底、系统锁屏/蓝牙车机与一起听邀请文案）；设置页提供默认开启的「自动精简 B 站视频标题」全端开关，本地解析保留高辨识度版本标记（`Live`/`翻唱`/`钢琴版`/`纯音乐` 等）并防中文 `歌名 - 歌手` 错位倒置，绝不改写原 B 站标题（桌面悬停、双端全屏播放页两行原视频溯源与编辑弹窗/抽屉随时可查，编辑记录按 LWW 随 WebDAV 多端同步）。

### 线上基础设施与发版链路
- **产品官网与邀请落地页**：源码在 `site/`（纯静态 HTML/CSS/JS），部署于 DMIT Caddy（`/var/www/mybilibili.ixichun.com`），绑定 `https://mybilibili.ixichun.com`（Cloudflare 双栈直连）；Caddy 同源反代 `/api/latest.json` 至 R2 镜像实现自动更新下载列表，并重写 `/join/*` 为「一起听」邀请落地页。
- **「一起听」房间中继**：源码在 `cmd/roomserver` 与 `internal/roomserver`（纯内存、带连接/房间/IP 限流）。线上跑在 RackNerd（`mybilibili-room.service`，`127.0.0.1:8090`），经 WireGuard 由 DMIT Caddy 反代至 `https://comusic.ixichun.com`（Cloudflare 双栈直连）；客户端固定直连该官方节点，开箱即用。
- **国内更新镜像**：Cloudflare R2（`mybilibili-releases`）绑定 `https://dl.feralnext.com/mybilibili/`，由 `cmd/r2sync` 在发版时同步并保留近 5 个版本（同步重写更新清单中的 `url`、`appImage.url` 与 `deltas[].url` 至 R2 镜像）。`internal/updater` 优先直连镜像并自动回退 GitHub（桌面与 Android 均强验 `mygo.json` 内嵌 Ed25519 公钥；远端暂无 Android 清单时自动降级常规 Release 检查）。
- **多端发版**：GitHub Actions 产出 macOS（含签名更新清单与增量包）、Windows、Linux（`.deb` / `.rpm` / 纯 Go 自更新 `.AppImage` / `.tar.gz`，且 `linux.webview: false` 去除未使用的 WebKitGTK 依赖）——全部桌面目标统一带 `-tags=mygo_nowebview` 剔除未用 WebView 绑定——以及正式签名 Android arm64 APK/AAB（同步由 `cmd/apkdelta` 生成近 3 个版本的 `.delta` 增量补丁与签名 `update-android-arm64.json`）。

### 易重蹈的高成本工程约束
- **Android 滚动性能红线**：尽管 MyGo `v1.0.0-beta.19` 通过 `paintStretchLayer` GPU 缓存缓解了越界拉伸期的圆角裁剪掉帧，仍坚持移动端滚动卡片、封面、缩略图、迷你播放条与头像零额外裁剪与零过绘红线——封面圆角一律透传至图片原生着色器（`renderFadeCoverWithPlaceholder` / `renderFixedCover`），禁止叠加多层全屏底色或给滚动卡片加高斯 `BoxShadow`。长列表分页必须用 `ui.DynamicOn` + `ui.For` 增量追加，配合临近底部自动预取（`TrackScroll`）与加载中骨架卡片缓冲高度（规避 `beta.19` `touch.go` 底部 `overscrollStretch` 回弹期续滑锁死）；固定 URL 列表封面走终态锁定 `renderFixedCover` 脱离全局 `coverVer` 广播，缩略图拉取走 4 并发 `coverSem` 与 40ms 合并刷新，柔焦背景 `blurCoverBackdrop` 仅在全屏播放页按需后台计算（较 GPU `style.Blur` 显著节省显存与填充率并保留 1.45× 饱和度增强）。
- **MyGo `v1.0.0-beta.20` 框架实测边界**：
  - 移动端 `ScrollView` 仍不可直接挂 `PullToRefresh`（`beta.20` 仍在底部越界时跳过 `0.25x` 阻尼），发现页须保留外层自定义 `DragAxis(Vertical)` 下拉容器。
  - 开关控件统一采用核心原生 `ui.Switch`（经 `appSwitch` 局部 `ui.Themed` 保障关闭态轨道 ≥ 3:1 对比度；移动端加 `HitSlop(12, 4)` 与 `Haptics.Light()`），不再引入 `ui/mobile`（`mobile.Switch` 仍不触发 `OnChange`）。
  - 触控拖拽原语（`beta.17+`）：凡监听 `OnPointer` 且需在滚动容器或可点击子元素上接管拖拽的控件（进度条、迷你播放条、播放页下拉、底抽屉），均须显式声明 `.DragAxis(...)` 并处理 `ui.PointerCancel`；含 `LivePose` 位移的拖拽层须使用 `ev.Window` 坐标避免反向偏移。
  - 状态栏托盘（`internal/app/ui_tray.go`）：macOS 保持 `Popover: false`（防止唤起后台主窗）、`SetMenu(nil)` + `OnRightClick`/`PopUpMenu`（避免常驻菜单吞掉左键迷你播控）与 `SetThemes` 托管深浅外观，禁止在 `ui.Effect` 内读写 `c.Theme()`；Windows 与 Linux 使用 `Tray.OnMenuWillOpen` + 稳定 `MenuItem.ID` 按需重建菜单（Linux 刻意不绑 `OnClick` 以保持 GNOME 单击立即弹菜单）。主窗与悬浮歌词窗关闭/退出统一由 `CloseEvent.Quitting` 区分，退出清理统一放 `OnQuit`。
  - 平台与更新能力边界：无修饰键全局快捷键依赖 `leavesToText` 与 `c.FocusTakesText()` 隔离输入焦点；Android `Back`/`Escape` 保留按 `canHandleEscapeOrBack` 动态挂载以支持首页 2 秒二次返回退出到桌面；Linux 系统分享回退剪贴板；MyGo `beta.20` 仍无内置 Android Media3 后台音画播放器及 Android 自更新/APK 增量能力，`internal/androidmedia`、`internal/updater/android_update.go`、`cmd/apkdelta` 与 `cmd/r2sync` 保持自研。
  - 全仓 HTTP / WebSocket 客户端统一继承 `mygo/netproxy.Transport()`（需定制连接池参数时先 `.Clone()` 避免竞态）。
- **媒体与同步关键约束**：
  - 音画零中断依赖「纯音频常驻主时钟 + 静音视频画轨自动对齐」；桌面端解码器隔离在 `!android` 标签，Android 包体不链接 `tphakala/go-aac`。
  - B 站热歌榜接口中 `related_archive.cid` 可能误填为 `aid`，列表项无 `CID` 时播放高亮统一走 `isCurrentTrack`；`PlayURL` 遇 `-404` 自动查详情自愈一次。
  - 「一起听」播控经 `player.RoomInterceptor` 与 `ApplyRemoteState` 隔离防回环，服务端以递增版本号串行裁决并按 `FromRev` 去重多人播完切歌；客户端采用时钟偏移估算 + 2 秒宽松漂移容忍区间 + 3 秒起播保护期，Android 恢复前台（`HandleResume`）自动唤醒重连。

## 进展与验证

### 活跃工作线：MyGo `v1.0.0-beta.19` 升级与全端原生能力迁移（已通过静态、竞态、四端构建、冒烟、双主题视觉与 macOS/Android 双端真机 E2E 验收）
- **实现模块**：
  - 核心依赖、启动回滚与构建配置：`go.mod`/`go.sum`（升级 `github.com/egoist/mygo` 至 `v1.0.0-beta.19`）、`main.go`（接入 `mygo.Updater.JudgeStart()` 启动期回滚守护与一次性 `mygo.Updater.RolledBack()` 联动 `App.NotifyUpdateRolledBack` 提示）、`mygo.json`（启用 `android.cleartextLocalhost: true` 并去除重复权限）、`internal/androidmedia/kotlin/src/main/AndroidManifest.xml`（移除手写 `networkSecurityConfig`，删除 `res/xml/mybilibili_network_security_config.xml`）、`.github/workflows/release.yml`（全桌面构建统一启用 `-tags=mygo_nowebview`）。
  - 桌面端与共享主题原语：`internal/app/{theme,app,ui_main,ui_pages,ui_nowplaying,ui_comments,ui_desk,ui_tray,ui_update}.go` 配置 `Theme.MenuHighlight`/`MenuHighlightText`、建立 `npDarkTheme()` 并通过 `ui.Themed` 移除全部手工 `.ScrollbarStyle(...)`；删除 `deskSwitch` 与死包装 `ToggleWebDAVAutoSync`/`ToggleAutoCheckUpdate`，统一采用原生 `ui.Switch`（经 `appSwitch` 局部 `ui.Themed` 满足 WCAG ≥ 3:1 关闭态对比度）；`deskSpringSegmented` 升级至 `ui.SegmentedBase`；Toast 迁至 `ui.ToastViewportBase` + `c.AddToast`/`c.CloseToast` 并删除 `renderToast` 及旧 `toast*` 信号；`ui_desk.go` 启用 Linux 并以原生 `Window.SetInputRegion` + `OnHover` 替代 120ms 轮询；双端更新弹窗迁至 `ui.DialogBase` + `refusable`（`ui.Watch`）零闪烁拒关守卫；修复 `scrubber` 与 `trayVolumeSlider` 的 `PointerCancel` 状态卡死。
  - 移动端原生迁移与 E2E 同步：`internal/app/{ui_mobile,ui_room,ui_import,title_display}.go` 删除 `mobSwitch` 与 `ui/mobile` 依赖并全量改用原生 `ui.Switch`（`HitSlop(12, 4)` + `Haptics.Light()`）；`mobSegmentedControl` 迁至 `ui.SegmentedBase`，底栏接入 `RoleTabList`/`FocusGroup(Horizontal)`；`mobScrubber`、迷你条、播放页与底部抽屉全面接入 `DragAxis`、`ev.Window.Y` 与 `PointerCancel` 回弹；清理 23 处因 beta.18 原生触控预点击失焦而冗余的 `OnClick` `c.Blur()`；`internal/plimport/text.go`（含单测）补齐全角连字符 `－` 的歌名/歌手切分；同步更新 `e2e/tests/{app,android}.e2e.ts` 中 12 处分段控件选择器为 `'radio'`，并适配原生 `ToastViewportBase` 退出提示、WeType 中文输入法候选提交与歌单无限流分页断言；补充覆盖开关对比度、分段键盘漫游、原生 Toast、回滚提示、`PointerCancel` 与底部抽屉拖拽的回归测试。
- **已完成验证**：
  - 静态、原生与全仓竞态测试：`go tool mygo vet .` / `go tool mygo vet -json .`（0 警告）、`go vet ./...`（0 警告）、`go tool mygo native check internal/androidmedia`（通过）、`go test -race -count=1 ./...`（全仓 **20/20** 测试包全通过，含全部 `TestPerfBudget*` 与新增桌面/移动回归测试）。
  - 四端构建与冒烟：macOS（`GOFLAGS=-tags=mygo_nowebview go tool mygo build -platform darwin/arm64 -skip-dmg -skip-notarize` 产出 20.5 MB `.app` + `MYBILI_SMOKE_EXIT=1` 冒烟通过）、Windows（`GOOS=windows GOARCH=amd64 go build -tags=mygo_nowebview,mygo_updates ./...`）、Linux（`GOOS=linux GOARCH=amd64 go build -tags=mygo_nowebview,mygo_updates ./...` 验证 Linux 桌面歌词编译）、Android arm64（`go tool mygo build -platform android/arm64` 产出 24.6 MB `.apk` / 13.0 MB `.aab`，`aapt2 dump xmltree` 核验自动生成的 `networkSecurityConfig` 及服务/广播/权限完整合并）。
  - 独立只读视觉复核：9 张桌面/移动深浅双主题无头渲染截图（设置页原生开关对比度与对齐、浅色全局主题下深色 Now Playing 模糊底图与浅色滚动条/反色 Toast、原生 `DialogBase` 更新弹窗、绘制型右键菜单 `MenuHighlight`、移动播放设置页开关、移动发现/搜索 `SegmentedBase` 与底栏）全部零缺陷通过。
  - macOS 真窗口 E2E 验收：`npm run test:mac`（2/2，总耗时 19.03s；用例 1 9.88s、用例 2 8.82s）全通过，实测覆盖深浅主题切换、发现/搜索/播放页原生 `SegmentedBase`（`radio` 角色）切换、B 站实时搜索与多 P 歌单、待播队列、外部歌单导入换源、设置回顶、B 站实播、音质/播放模式/音量浮层、编辑曲目弹窗、MV 剧场切换与「一起听」直连建退房。
  - Android 物理真机 E2E 验收：在 `PKJ110`（Android 17）以独立隔离包名 `com.mybilibili.debug` 安装验证并测后彻底卸载（全程零触碰用户已装正式版 `com.mybilibili`）；`ANDROID_DEVICE=PKJ110 npm run test:android`（1/1，总耗时 144.79s，`tests/android.e2e.ts` 144.16s）全通过且 `logcat` 零崩溃/零 `NetworkSecurity` 报错，完整实测深浅主题切换、发现多 P 歌单、B 站搜索单曲/多 P 歌单无限流分页续载、曲库与外部歌单导入实时匹配换源、原生 `ui.Switch` 设置开关、登录抽屉 `SegmentedBase`、Media3 实播与原生 `cleartextLocalhost` 本地回环代理、曲目编辑/播放模式/待播队列抽屉、竖屏 MV 同步与横屏全屏 `TextureView` MV、歌词与评论抽屉、`comusic.ixichun.com` 一起听建退房以及首页原生 `ToastViewportBase` 二次返回退出与恢复。

### 已完成工作线：MyGo `v1.0.0-beta.16` 升级与全栈特性迁移（已通过静态、竞态、桌面/Linux 构建、无头视觉与 macOS 真窗口 E2E 验收）
- **实现模块**：
  - 升级、发版与更新链路：`go.mod`/`go.sum`（升级至 `github.com/egoist/mygo v1.0.0-beta.16`，迁移测试 `Tester.Access` 至 `AccessAll`/`AccessByRole`）、`mygo.json`（启用 Android `disableNavigationBarContrast: true` 与 `receiveSharedText: true`、Linux `formats: ["deb", "rpm", "appimage"]` 与 `webview: false`）、`.github/workflows/release.yml`（上传 `.AppImage`）、`cmd/r2sync`（镜像重写 `appImage.url`）、`internal/updater` / `cmd/apkdelta` / `cmd/r2sync`（直接调用 `mygo.CompareUpdateVersions` 并删除冗余包装与自研 semver 解析，补全 Linux `.AppImage` 附件匹配）。
  - 后端媒体与模型响应式：`internal/{comments,plimport,bilibili,library,lyrics,player}` 为非可比 / 含 `time.Time` 模型实现完整 `Equal` 方法供 `ui.For`/`ui.List`/`ui.Store` 零重建比对；`internal/player/backend_desktop.go` 启用 `audio.Player.SetPrimary(true)` 按曲目原生采样率切换输出、修复 `OpenFile` 文件句柄所有权并接入 `audio.Player.Err()` 诊断；删除 `internal/bilibili` 3 处历史冗余包装函数。
  - 桌面端与移动端 UI：`main.go`、`internal/app/{app,theme,ui_main,ui_pages,ui_nowplaying,ui_tray,ui_desk,ui_context_menu,ui_mobile,ui_comments,ui_room,ui_import,ui_update,title_display}.go` 全面迁至 `CloseEvent.Quitting`（移除手写退出状态与冗余退出钩子）、接入 `App.OnOpenShare` 冷热启动分享接收（兼容 B 站标题+短链混合文本）与 `Window.Share`/`mygo.Share` 系统分享（桌面右键、移动曲目抽屉、双端一起听邀请，Linux 回退剪贴板）、全局快捷键改用 `c.FocusTakesText()`（移除手动输入焦点绑定与快捷键卸载逻辑）、桌面弹出层启用 `Placement.SwallowOutside`、Windows/Linux 托盘改用 `Tray.OnMenuWillOpen` + 稳定 `MenuItem.ID`（Linux 不绑 `OnClick` 保持 GNOME 单击立即弹菜单）、移动端滚动区接入 `.KeyboardDismiss()` 与 `c.Blur()`、紧凑按钮补齐 `style.HitSlop`、只读正文/评论/标题/房号启用 `.Selectable()`、纯 ASCII 按键帽与徽章启用 `TextBoxTrim`/`TextBoxEdge`，并修复 `hasMobileSheetOpen` 漏判 `editTrackModalOpen`、移动更新开关在 `ui.Dynamic` 内新建信号以及 `ui_import_test` 异步帧竞态 3 项问题。
- **已完成验证**：
  - 静态、原生、竞态与防抖测试：`go tool mygo vet .`（0 问题）、`go vet ./...`（0 问题）、`go tool mygo native check internal/androidmedia`（通过）、`go test -race -count=1 ./...`（19 个测试包全通过，约 10.2s）、歌单导入核心流程测试（`TestPlaylistImportMatchSwapAndSaveFlow`）、性能预算测试（`TestPerfBudgetTrackListQueueAndTheme`、`TestPerfBudgetLyricsSelectorO1`、`TestMobileSearchPlaylistLoadMoreIncrementalAndScroll`）均 0 节点重建通过，全仓零兼容性残留且 E2E 选择器零回归。
  - 测试套件精简：将全仓 `*_test.go` 由 59 个文件 / 17,255 LOC 清理至 45 个文件 / 9,009 LOC（-14 文件、-8,246 LOC、-47.8%），移除机械 `Equal` 样板、框架自身行为测试、截图导出/像素坐标微管理及重复回归测试，保留核心算法/协议/同步/安全不变量、响应式性能预算、现存框架缺陷护栏与全部 `MYBILI_LIVE=1` 实网集成测试；同步精简 E2E 脚本（`e2e/tests/app.e2e.ts` 338→255 行、`e2e/tests/android.e2e.ts` 275→249 行，并为 `android.e2e.ts` 的 `snap()` 增加非巡检早退），复跑 `mygo vet`、`go vet ./...`、`mygo native check` 与 `go test -race -count=1 ./...` 均全通过。
  - 构建、打包与视觉复核：macOS 打包（`.app`/`.dmg`）+ `MYBILI_SMOKE_EXIT=1` 冒烟通过，Windows（`-tags=mygo_nowebview`）交叉编译通过，Linux（`mygo build -platform linux/amd64` 产出 `.deb`/`.rpm`/`.AppImage`/`.tar.gz`/`install.sh`，已核验去除 WebKitGTK 依赖）通过；14 张桌面/移动深浅双主题渲染截图经独立只读视觉复核零缺陷。
  - macOS 真窗口 E2E 验收：`npm run test:mac`（2/2，13.47s）全通过，覆盖发现、多 P 歌单、搜索、队列、导入换源、深浅设置回顶、B 站播放、浮层、全屏播控与编辑、MV 剧场及一起听实网建退房。
  - 未验项：当前主机未安装 Android SDK，本地未执行 `mygo build -platform android/arm64` APK 打包与 Android 真机 E2E（`npm run test:android`）测试（已通过 `mygo native check internal/androidmedia`、`mygo.json` 校验与框架清单生成逻辑核验，待在含 Android SDK 环境或 CI 中复验）。

### 已完成工作线：智能精简 B 站视频标题与单曲信息编辑（已实现并通过双端真机 E2E 与实拍视觉验收）
- **实现模块**：
  - 标题解析、歌词防错配与持久化：`internal/lyrics/display_title.go`（`ParseDisplayTitle`/`ParseTrackDisplayTitle` 保守提炼引擎，含版本标记保留、电影/专辑伪书名号排除、防中文 `A - B` 歌手歌名错位倒置，以及真实 B 站噪声清洗：画质前缀、`4K60帧`/分 P 括号、重复乐队名/演唱会短语、宣发尾缀、歌手后引号金句尾缀与去噪后孤立标点折叠）、`internal/lyrics/lyrics.go`（`CleanTitle` 复用高置信精简结果 + `TitlesPlausiblyMatch` 拦截跨歌名错配网易云歌词与改名建议）、`internal/library/store.go` 与 `sync.go`（`SmartTitleClean` 开关与 `TrackMetaOverrides` 单曲覆盖及 LWW WebDAV 同步，带单 P 裸 BVID/CID 双向 O(1) 索引）。
  - 播放器与全端界面：`internal/player/controller.go`（`SetTrackDisplayResolver`/`RefreshSystemMedia` 系统锁屏与蓝牙车机同步）、`internal/app/title_display.go`（四级解析、专用 `titleMetaVer` 信号零额外唤醒、桌面编辑弹窗与移动编辑抽屉及两行换行网易云建议按钮）、`internal/app/ui_import.go`（导入歌单批量保留原歌名/歌手）、`ui_main.go`/`ui_pages.go`/`ui_mobile.go`/`ui_nowplaying.go`/`ui_context_menu.go`/`ui_tray.go`/`ui_desk.go`/`ui_room.go`（全端接入、双端设置开关、全屏播放页全宽左对齐两行原视频溯源与窄窗 768px 底栏防裁切适配）。
  - 自动化测试：`internal/lyrics/display_title_test.go`、`internal/lyrics/lyrics_test.go`、`internal/library/track_meta_test.go`、`internal/app/ui_title_display_test.go`、`e2e/tests/{app,android}.e2e.ts`。
- **已完成验证**：
  - 静态、竞态与性能预算：`go tool mygo vet .`、`go vet ./...`、`go tool mygo native check internal/androidmedia`、`go test -race -count=1 ./...` 全部通过（`TestPerfBudgetTrackListQueueAndTheme` 验证音量/曲库/主题变更均为 0 节点重建）。
  - 四端构建：macOS 打包、Windows（`-tags=mygo_nowebview`）与 Linux 交叉编译、Android arm64 APK/AAB 打包并同签名覆盖安装至 Redmi K20 Pro 全部成功。
  - 双端真机 E2E 与独立视觉复核：9 张无头多视口双主题截图、macOS 最终真窗口 E2E（`npm run test:mac`，2/2，约 35 秒）与 Redmi K20 Pro 物理真机 E2E（`npm run test:android`，1/1，106.91 秒，`logcat` 零崩溃日志）全部通过；多轮真机实拍截图均经独立只读视觉复核确认零必改缺陷（实测暴露的 6 类真实 B 站脏标题/歌词错配与移动端长建议按钮溢出问题已全部闭环修复并复审通过）。

### 已完成工作线：跨平台外部歌单导入与双端体验优化（已通过双端真机 E2E 与实拍视觉验收）
- **实现模块**：
  - 解析与匹配内核：`internal/plimport/`（`detect.go`、`text.go`、`parser.go`、`netease.go`、`qq.go`、`qishui.go`、`kugou.go`、`kuwo.go`、`spotify.go`、`apple.go`、`matcher.go`），扩展 `internal/bilibili/client.go`（`SearchMatchCandidates` 游客态候选项搜索）与 `internal/library/store.go`（`AddTracksToPlaylist`、`SetNetEaseBindings` 原子批写）。
  - 双端界面与入口：`internal/app/ui_import.go`、`app.go`、`ui_main.go`、`ui_pages.go`、`ui_mobile.go`（桌面侧边栏与移动端曲库歌单入口、搜索框粘贴外部链接直达、剪贴板自动识别横幅、桌面文件选择、后台匹配进度/暂停/继续/仅重试失败/复制未匹配、试听与换源/选分 P 弹窗与抽屉）。
  - 同步顺手修复：放宽桌面「外观与设置」页内容最大宽度至 `1200` 并居中（消除 macOS 宽屏右侧大块留白，同步微调三张主题预览卡高度比例）；将全屏播放页顶栏按钮与播放模式弹出选项由无条件 `ui.Dynamic` 收敛为细粒度 `ui.DynamicOn` / 静态控件，避免音质切换或缓冲刷新瞬间销毁节点导致点击丢失。
  - 自动化测试：`internal/plimport/parser_test.go`、`matcher_test.go`、`live_test.go`、`internal/app/ui_import_test.go` 与 `e2e/tests/{app,android}.e2e.ts`。
- **已完成验证**：
  - 静态、竞态与原生检查：`go tool mygo vet .`、`go vet ./...`、`go tool mygo native check internal/androidmedia`、`go test -race -count=1 ./...` 全部通过。
  - 7 平台与 B 站实网联调：`MYBILI_LIVE=1 go test -v ./internal/plimport` 8/8 通过（网易云 1278 首、QQ 音乐 35 首、汽水音乐 824 首、酷狗码 253 首、酷我 50 首、Spotify 50 首、Apple Music 102 首，B 站实搜 3/3 高置信命中且缓存 8 候选）。
  - 四端构建与双端真机 E2E：macOS、Android arm64 APK、Windows（`-tags=mygo_nowebview`）与 Linux 均构建通过；macOS 真窗 E2E（`npm run test:mac`，2/2，30.45s，覆盖导入实时 B 站匹配、换源弹窗、深浅设置页宽屏排版、切音质与 MV 剧场来回切换、一起听实网建退房）与 Redmi K20 Pro 物理真机 E2E（`npm run test:android`，1/1，102.44s，覆盖移动端歌单导入输入、实时匹配、换源底部抽屉、MV 全屏与一起听）全部通过，双端无头及真机实拍截图均经独立只读视觉复核通过。

### 已发布工作线：搜索页单独搜歌单、分页续载优化与桌面端原生右键菜单
- **实现模块**：
  - 搜歌单：`internal/bilibili/playlists.go` 与 `client.go`（`SearchPlaylistsPage` / `SearchVideosPage`，单页全量校验全部 24 条候选、严格依据 B 站 `numPages` 判定 `hasMore`、剥离通用词与跨主题去噪）、`internal/app/app.go`（`SearchMode`、独立分页缓存、`LoadMoreSearch` 跨页去重，以及 `coverSem` 4 并发缩略图限流、`ensureCoverBackdrop` 按需延迟柔焦、40ms `coverVer` 合并刷新与 `renderFixedCover` 终态脱钩）、`internal/app/ui_pages.go` 与 `internal/app/ui_mobile.go`（双端「单曲 / 歌单」分段器、`ui.DynamicOn` + `ui.For` 增量多 P 卡片网格、移动端临近底部自动预取 + 加载中 4 卡骨架缓冲与独立底部「加载更多」区）。
  - 右键菜单：`internal/app/ui_context_menu.go` 与 `ui_pages.go`/`ui_main.go` 挂载点（覆盖歌曲行、卡片、待播队列与侧边栏本地歌单），顺手修复 `renderTrackCollectionPage` 播放按钮 Key 未追踪信号读取。
  - 回归测试：`internal/bilibili/playlists_test.go`、`internal/app/ui_search_playlist_test.go`（含 `TestMobileSearchPlaylistLoadMoreIncrementalAndScroll` 验证 40→50 卡增量追加零重建、单封面到达仅唤醒 O(1) 绑定及追加后即刻滚动）、`internal/app/ui_context_menu_test.go`、`e2e/tests/app.e2e.ts` 与 `e2e/tests/android.e2e.ts`。
- **已完成验证**：
  - 静态、竞态与实网测试：`mygo vet`、`go vet`、`mygo native check internal/androidmedia`、`go test -race -count=1 ./...`（含 `TestPerfBudgetTrackListQueueAndTheme` 与 `TestMobileSearchPlaylistLoadMoreIncrementalAndScroll`）及 `MYBILI_LIVE=1 go test -v ./internal/bilibili -run "TestLiveSearchPlaylists|TestLiveMusicPlaylists"` 全通过（实网「王力宏」第 1 页 11–12 个 + 后续页持续分页、「草东没有派对」8 个真实多 P 歌单）。
  - 构建与桌面视觉验收：macOS 打包 + `MYBILI_SMOKE_EXIT=1`、Windows/Linux 交叉编译、Android arm64 APK/AAB 打包均通过；7 张桌面（宽/窄/深/浅/右键菜单）与移动（390×844 深/浅）渲染截图经独立只读视觉复核通过（零必修缺陷）。
  - Android 真机验收：已同签名覆盖安装至 Redmi K20 Pro（`com.mybilibili`，`versionCode=116`），全量真机 E2E（`npm run test:android`，1/1，91.83s，覆盖发现页精选/学习歌单、搜索页「单曲/歌单」实搜 `Beyond` + 点击「加载更多歌单」并即刻续滑到底部、播控/MV 全屏/一起听建退房/二次返回退出）通过且零崩溃日志，实拍截图复核正常。
  - 未验项：macOS 真窗口 E2E 因本机正在运行用户正式版 `MyBilibili.app` 未强杀复跑。

### 已发布工作线：发现页多 P 歌单推荐板块
- 已上线 7 分类多 P 歌单推荐（`internal/bilibili/playlists.go`、`internal/app/discover.go`、`ui_pages.go`、`ui_mobile.go`），并通过静态、竞态、实网与双端构建视觉验收。

### 活跃工作线：Android 应用内增量更新（已实现并通过单测与真机启动验证）
- **实现模块**：`internal/apkdelta`、`cmd/apkdelta`、`internal/updater`、`internal/androidmedia/kotlin/.../AppUpdater.kt`、`internal/app/ui_update.go` 与 `.github/workflows/release.yml`（流式 `bsdiff + DEFLATE` 合包、Ed25519 验签与 `PackageInstaller` 安装桥接）。
- **已完成验证**：
  - 静态与单测：`mygo vet`、`go vet`、`mygo native check internal/androidmedia`、`go test -race -count=1 ./...` 全包通过。
  - 真实包体实测：`v0.1.13 → v0.1.14` 正式 APK（22.41 MB）生成补丁 3.44 MB（省 84.7% 流量），流式合包 ~50 ms 且 SHA-256 逐字节一致。
  - 真机验证：`mygo build -platform android/arm64` 构建成功，Redmi K20 Pro（Android 10）安装启动正常且权限与广播接收器合并完整；跨版本线上增量覆盖安装待下一次正式发版后完成闭环实测。

### 活跃工作线：「一起听」功能（已实现、服务端已上线、双端真机已验收）
- **实现模块**：`internal/roomproto`（协议与 6 位防混房间号/口令解析）、`internal/roomserver` + `cmd/roomserver`、`internal/room`（客户端同步引擎）、`internal/player` 拦截集成、`internal/library` 本机配置、`internal/app/ui_room.go`（桌面弹窗/入口/设置卡 + 移动抽屉/二级设置页/共享队列点歌人）。
- **已完成验证**：
  - 静态与竞态测试：`go tool mygo vet .`、`go vet ./...`、`go test -race -count=1 ./...` 全包通过（含性能预算与响应式纯净检查）。
  - 公网实网联调：`MYBILI_LIVE=1 go test -v ./internal/room -run TestLiveRoomServerEndToEnd` 直连 `wss://comusic.ixichun.com/ws` 双端同步与权限切换通过；服务端 `/healthz` 确认零残留房间。
  - 编译与打包：Windows（`-tags mygo_nowebview`）与 Linux 交叉编译、`go tool mygo native check internal/androidmedia`、macOS 打包与 `MYBILI_SMOKE_EXIT=1` 冒烟、Android arm64 APK/AAB 打包均通过。
  - 真机端到端与视觉验收：macOS 真窗口 E2E（`npm run test:mac`，2/2，24.11s）与 Redmi K20 Pro 物理真机 E2E（`npm run test:android`，1/1，77.67s，零崩溃日志）均通过，含直连 `comusic.ixichun.com` 建房与退房实测；双端渲染及真机实拍截图经独立只读视觉复检通过（零必改项）。

### 已稳定基线（桌面端 + Android 端）
- B 站游客预热/WBI/扫码与 Cookie 登录、多源发现与搜索、本地歌单/收藏跨 BV 防重/WebDAV 乐观锁双向合并、128KB 磁盘分片缓存与离线固定下载、多源歌词与网易云/B 站双源只读评论、桌面托盘迷你播控与悬浮歌词、Android Media3 后台前台服务与系统媒体键均已完成并通过真机验证。

## 按需查阅

- 项目规范、B 站接口纪律与常用验收命令：`AGENTS.md`
- 发版用户向更新日志：`CHANGELOG.md`
- 响应式性能预算与关键无头测试：`internal/app/ui_perf_budget_test.go`、`internal/app/ui_room_test.go`、`internal/app/ui_import_test.go`、`internal/app/ui_title_display_test.go`
- 桌面端与 Android 端真机 E2E 脚本：`e2e/tests/app.e2e.ts`、`e2e/tests/android.e2e.ts`
- 重写前完整历史开发日志：`git show HEAD:STATUS.md`
