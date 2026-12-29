# MyBilibili 项目状态

## 当前任务

已完成基于 `frontend-design-craft` 的原生客户端（桌面 + 移动）全端 UI 设计审查与 Wave 1 整改落地（暂不动 `site/`）：
- **全局视觉与对比度（`theme.go` / `ui_desk.go` / `ui_context_menu.go` / `display_title.go`）**：双主题 `TextMuted` 提升至 WCAG AA ≥ 4.5:1、修复品牌 `Accent` / `AccentHover` 对比度与悬停方向、`buildUITheme` 同步 `Selection`/`Focus`/`Danger` 消除 Tailwind 蓝泄漏、修复 `Color.Alpha` 乘法衰减（`tokMultiP*`/`pillBadge`）与 `deskSwitch` 关态轨道对比度；桌面悬浮歌词底板提至 `0.78` + Oklch 亮度钳位 `L >= 0.84` + 动态窗高与 `Gap(8)` 分隔；右键菜单 `.Danger()` 破坏性项统一沉底并加分隔线隔离；修复智能标题精简残留未闭合左括号并补充 17 项边界测试。
- **桌面端主界面与共享弹窗（`ui_main.go` / `ui_pages.go` / `ui_nowplaying.go` / `ui_comments.go` / `ui_room.go` / `ui_import.go`）**：本地歌单删除接入 `DialogBase` 二次确认；修复 `960–1094px` 桌面全屏播放页右栏横溢（歌词工具折叠进「歌词调整」弹层）、修复浅色主题全屏播放页深黑滚动条与歌词区留白并移除冗余 `原视频：` 行；双端评论空降时间戳补 `Wrap(true)`；修正登录扫码「关闭」与防重「取消」主次颠倒；收口发现页/房间/导入/设置页多重 `PrimaryButton`、移除底栏冗余 `bar-lrc`、设置页收窄 `MaxWidth(840)`、侧栏顶部避让 macOS 交通灯、拆除一起听 5 层套娃与导入静态胶囊墙，精简冗余副标题文案，并将桌面/移动一起听房内面板的 `avatarVer` 订阅下沉至 `renderRoomAvatar` 局部 `ui.DynamicOn`（消除头像异步加载重建面板吞掉「退出房间」点击的竞态）。
- **移动端方案 A、迷你条红心与触控人体工学（`app.go` / `icons.go` / `ui_mobile.go` / `ui_update.go` / `e2e/tests/android.e2e.ts`）**：移动色板 `TextMuted` 与实心强调按钮补齐 WCAG AA 对比度；曲目行右侧 3 键收口为方案 A 单枚 `44×44px` `⋯`（兼支持长按同开统一单曲操作底抽屉，已喜欢/已下载/下载进度移入副标题前缀，歌单移除与删单/删离线全面接入二次确认）；底部迷你播放条在播放键左侧新增快捷红心喜欢按钮，右侧收口为无碰撞双 `44×44px` 按钮（`[♡ 喜欢] + [▶/❚❚]`）并支持左右轻扫切歌及 `16px` 侧边安全边距；全系触控原语补足 `44×44px` 消除 `HitSlop` 断崖、两处进度条热区升至 `44px`、360/390px 歌词工具栏零裁切、底抽屉软键盘避让外移防压扁、`mobileSheetPalette()` 修复浅色播放页抽屉闪白、360px 移动更新弹窗防溢并精简双端 3 重 GitHub 套娃卡。
- **官网与邀请落地页（`site/`，已部署至 `https://mybilibili.ixichun.com`）**：修复 375px/360px 移动端下载区 OS 切换栏裁断 `Android`（改 2×2 网格 + `selectOS` 滚动定位）、顶栏与 Hero 元信息挤压以及全页 `<44×44px` 触控热区清零；修复 `join.html` 微信/QQ 内置浏览器主次 CTA 倒置（置顶「复制邀请口令」为主按钮）并新增点房号复制与「输入其他房间号」；修复深色主按钮与浅色输入框 WCAG 对比度、补齐 H3/正文 1.25× 字阶与中文行高、清理 Hero 冗余切换 Tab/Bento 假频谱与技术黑话；基于 `v0.1.21` 实网高清《夜曲》封面与网易云歌词重截零 Toast 的 `desk-nowplaying.webp`、`mob-lyrics.webp`、`mob-room.webp`，经无头 Chrome 11 张桌面/375px/360px/微信 UA 截图验收零缺陷并已通过 SSH 同步上线至 DMIT `/var/www/mybilibili.ixichun.com`（线上 `curl` 核验 HTTP 200 及字节级生效）。
- **已完成验证**：`go tool mygo vet .`（0 警告）、`go vet ./...`（通过）、`go tool mygo native check internal/androidmedia`（通过）、`go test -race -count=1 ./...`（全仓 17 个有测包全通过，含全部 `TestPerfBudget*`、房间头像零重建测试 `TestRoomAvatarUpdateDoesNotRebuildControls` 及新增 25+ 回归测试）、`go tool mygo build -platform darwin/arm64 -skip-dmg -skip-notarize`（4.8s 产出最新 `.app`）、macOS 真窗口 E2E（`npm run test:mac`，**2/2 passed，15.42s**）、16 张原生端 2x After 图 + 11 张官网 2x After 图全检通过、`v0.1.21` Release CI 绿灯且线上 `latest.json` 与官网均已生效；未验项：本机无 Android SDK，Android APK 与真机 E2E 待 CI/真机复测。

## 下一步与阻塞

1. **当前阻塞**：无。
2. **下一步**：等待用户确认是否将本次本地 `site/` 改造与截图提交（`7478e03` / `b4f69d2` + `STATUS.md`）推送至远端 `origin/main`。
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
- **多端发版**：GitHub Actions 产出 macOS（含签名更新清单与增量包）、Windows（`-tags=mygo_nowebview`）、Linux（`.deb` / `.rpm` / 纯 Go 自更新 `.AppImage` / `.tar.gz`，且 `linux.webview: false` 去除未使用的 WebKitGTK 依赖）与正式签名 Android arm64 APK/AAB（同步由 `cmd/apkdelta` 生成近 3 个版本的 `.delta` 增量补丁与签名 `update-android-arm64.json`）。

### 易重蹈的高成本工程约束
- **Android 滚动性能红线**：尽管 MyGo `v1.0.0-beta.16` 通过 `paintStretchLayer` GPU 缓存缓解了越界拉伸期的圆角裁剪掉帧，仍坚持移动端滚动卡片、封面、缩略图、迷你播放条与头像零额外裁剪与零过绘红线——封面圆角一律透传至图片原生着色器（`renderFadeCoverWithPlaceholder` / `renderFixedCover`），禁止叠加多层全屏底色或给滚动卡片加高斯 `BoxShadow`。长列表分页必须用 `ui.DynamicOn` + `ui.For` 增量追加，配合临近底部自动预取（`TrackScroll`）与加载中骨架卡片缓冲高度（规避 MyGo `touch.go` 底部 `overscrollStretch` 回弹期续滑锁死）；固定 URL 列表封面走终态锁定 `renderFixedCover` 脱离全局 `coverVer` 广播，缩略图拉取走 4 并发 `coverSem` 与 40ms 合并刷新，柔焦背景 `blurCoverBackdrop` 仅在全屏播放页按需后台计算。
- **MyGo 框架实测避坑**：
  - 移动端 `ScrollView` 不可直接挂 `PullToRefresh`（beta.16 仍会在底部越界时跳过 `0.25x` 阻尼），发现页须保留外层自定义 `DragAxis(Vertical)` 下拉容器。
  - `mobile.Switch` 仍不会触发 `OnChange`，移动端持久化开关一律使用 `mobSwitch` 接管 `OnClick`。
  - 状态栏托盘（`internal/app/ui_tray.go`）：macOS 保持 `Popover: false`（防止唤起后台主窗）、`SetMenu(nil)` + `OnRightClick`/`PopUpMenu`（避免常驻菜单吞掉左键迷你播控）与 `SetThemes` 托管深浅外观，禁止在 `ui.Effect` 内读写 `c.Theme()`；Windows 与 Linux 使用 `Tray.OnMenuWillOpen` + 稳定 `MenuItem.ID` 按需重建菜单（Linux 刻意不绑 `OnClick` 以保持 GNOME 单击立即弹菜单）。主窗与悬浮歌词窗关闭/退出统一由 `CloseEvent.Quitting` 区分，退出清理统一放 `OnQuit`。
  - 无修饰键全局快捷键（`Space`/`[`/`]`/`M`/`L`）统一依赖 MyGo 内置 `leavesToText` 与 `c.FocusTakesText()` 隔离输入焦点；Android `Back`/`Escape` 保留按 `canHandleEscapeOrBack` 动态挂载以支持首页 2 秒二次返回退出到桌面。
  - 全仓 HTTP / WebSocket 客户端统一继承 `mygo/netproxy.Transport()`（需定制连接池参数时先 `.Clone()` 避免竞态）。
- **媒体与同步关键约束**：
  - 音画零中断依赖「纯音频常驻主时钟 + 静音视频画轨自动对齐」；桌面端解码器隔离在 `!android` 标签，Android 包体不链接 `tphakala/go-aac`。
  - B 站热歌榜接口中 `related_archive.cid` 可能误填为 `aid`，列表项无 `CID` 时播放高亮统一走 `isCurrentTrack`；`PlayURL` 遇 `-404` 自动查详情自愈一次。
  - 「一起听」播控经 `player.RoomInterceptor` 与 `ApplyRemoteState` 隔离防回环，服务端以递增版本号串行裁决并按 `FromRev` 去重多人播完切歌；客户端采用时钟偏移估算 + 2 秒宽松漂移容忍区间 + 3 秒起播保护期，Android 恢复前台（`HandleResume`）自动唤醒重连。

## 进展与验证

### 活跃工作线：MyGo `v1.0.0-beta.16` 升级与全栈特性迁移（已通过静态、竞态、桌面/Linux 构建、无头视觉与 macOS 真窗口 E2E 验收）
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
