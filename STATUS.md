# MyBilibili 开发状态

## 当前阶段

桌面端与 Android 端核心功能均已完成并通过真机实测：桌面端通过 22 组真窗口视觉巡检与自动化回归，Android 端已在 Android 16 真机（`PKJ110`）实测通过安装启动、在线音频与 HE-AAC 兜底播放、全屏播放页、原视频 `TextureView` 零中断切画、退后台 `MediaSessionService` 前台保活与系统媒体按键（暂停 / 恢复 / 切歌）联动。

## 里程碑清单

- [x] 竞品与技术深度调研（覆盖 Biu、BBPlayer、bili-fm、MySpotify、MyGo 框架边界与 B站接口避坑）
- [x] 脚手架初始化（MyGo 原生项目、Git 仓库、`AGENTS.md`、`STATUS.md`、Serena Go 语言服务）
- [x] `internal/bilibili`：访客预热、WBI 签名、扫码登录与持久化、搜索/推荐/详情分P/收藏夹/合集/DASH 流与字幕（含真实接口实测）
- [x] `internal/dashhls` + `internal/player`：平台抽象播放引擎、纯音频流式解码与 403 续播、本地零重封装纯视频虚拟 HLS 代理（按当前音频进度预热对应分片），采用「纯音频常驻主时钟 + 静音视频画轨自动对齐」架构实现纯音频 ↔ 原视频零音频中断切换（含竞态检查与真流实测）
- [x] `internal/cache`：128KB 磁盘分片缓存（坏块自愈 + 可配置上限 LRU 自动淘汰）与手动固定离线下载（永不自动清理，无网直接解码本地音频）
- [x] `internal/library` + `internal/lyrics` + `internal/webdav`：本地歌单/持久化、标题清洗、网易云/LRCLIB/B站字幕多源歌词与偏移校准，以及防覆盖 WebDAV 多端双向合并同步（歌单内单曲 LWW-Element-Set 增删时间戳、最近播放按单曲播放时间排序、HTTP ETag `If-Match`/`If-None-Match` 乐观锁 + 412 自动重拉合并重试、等价快照跳过冗余上传、同步期间新改动自动排队补同步，绝不上传 B 站登录态与密码）
- [x] `internal/app`：
  - 全面对齐 MySpotify 的中性灰视觉与 Oklch 强调色、24×24 矢量图标集、弹簧播放/暂停按钮、自绘丝滑进度条、竖直弹出音量面板（支持滚轮调节）
  - 全屏播放页自动居中平滑滚动歌词、剧场/全屏原视频模式下鼠标静置 3 秒自动淡出控件并隐藏指针
  - 桌面端视觉与原生动效同步升级（融合 Vaul、Motion Primitives、Sonner 与去边框分层设计语言）：
    - 重构深浅双主题色板（深色黑曜石三层表面 `#0F1014 / #15161B / #1B1C24`，浅色浅雾画布 `#F4F5F8` 配纯白柔和阴影浮卡），去掉生硬 1px 盒框；侧边栏改为清爽无边框色块胶囊并带平滑悬停过渡
    - 全站引入桌面端弹簧滑动分段控件（B 站收藏与合集三栏、登录弹窗、播放页毛玻璃「歌词 / 待播队列」、设置页音质/缓存/第二行歌词切换）、封面 280ms 柔和淡入（`renderFadeCover`）与发现页卡片悬停浮现播放圆钮
    - 右侧待播队列抽屉升级为全窗遮罩 + Vaul 弹簧滑入（含小封面缩略图与点击空白关闭），登录 / 手搜歌词 / 加歌单弹窗接入弹簧缩放淡入与遮罩关闭；桌面端 Sonner 提示改置底部居中避开标题栏与控件，并区分成功/报错语义色
    - 桌面版「外观与设置」重整为 macOS 系统设置风格分组页：三列迷你桌面窗口主题预览卡、可视化双色存储占用进度条、原生弹簧拨动开关、紧凑字号步进器、WebDAV 绿色成功状态提示及双列键帽快捷键速查卡
    - 全屏正在播放页统一无边框毛玻璃胶囊按钮与居中白色圆形主播放/暂停按钮
  - 独立透明置顶桌面悬浮歌词窗（不抢焦点、悬停拖拽与播控、锁定后鼠标穿透并保留中央解锁热区）
  - 左侧栏「离线下载」管理页与设置页缓存上限/清理、桌面歌词开关与字号设置、默认偏好音质与原视频（MV）叠加歌词开关、WebDAV 多端同步配置
  - 底部播放条与全屏正在播放页左上角音质标均支持点击展开音质切换弹窗，可查看当前曲目全部可用档位（含 Hi-Res 无损 / 192K 高品质 / 132K 标准 / 64K 流畅）并在当前进度无缝切流
  - 原视频（MV）剧场与全屏模式默认隐藏叠加歌词（避免与自带内嵌歌词的 MV 重叠），需要时可点击右上角「歌词」胶囊或按 `L` 键随时开启，并联动显示歌词时间微调按钮
  - 搜索页自动识别长视频与合集视频并并发补齐精确分 P 数，直接在时长列左侧显示与收藏夹一致的 `100P` / `200P` 展开按钮，一键展开全部分 P 曲目并支持返回原搜索列表
  - macOS 菜单栏无文字单色模板图标与 1024×1024 彩色超椭圆 Dock 图标（头戴耳机 + 小电视双眼统一设计），以及右侧全宽标题拖拽条与队列抽屉顶栏拖拽
- [x] `e2e/`：接入 `@e2e-dev/desktop` 与 `@e2e-dev/mobile`（直连物理 USB Android 真机，不依赖 Mac 模拟器），按 `macos` / `android` 平台隔离套件（`npm run test:mac` / `npm run test:android`）；完成桌面端 22 组画面与 Android 真机 17 组画面（深浅双主题全覆盖）四轮像素级视觉巡检与验收
- [x] Android 端扩展（`internal/androidmedia` + `internal/player/backend_android.go` + `internal/app/ui_mobile.go` + `internal/app/ui_motion.go`）：
  - 基于 MyGo Kotlin 原生模块接入 AndroidX Media3（`MediaSessionService` + `ExoPlayer` + `ForwardingPlayer`），补齐前台媒体服务、锁屏/通知栏与蓝牙耳机播控、音频焦点避让、拔耳机自动暂停、`WAKE_MODE_NETWORK` 保活以及本地回环 `127.0.0.1` 明文通信白名单
  - 本地代理服务新增 `/a/<id>` HTTP Range 音频端点，让 Android 端 ExoPlayer 直接复用 128KB 磁盘分片缓存、LRU 淘汰与 403 自动续签；离线固定曲目直读本地文件
  - 新增基于 `TextureView` 的静音硬件解码原视频画轨视图（`ui.NativeView`），延续「纯音频常驻主时钟 + 静音视频画轨自动对齐」架构实现零中断纯音频 ↔ 原视频切换，退后台自动暂停画轨、全屏自动切横屏并隐藏系统栏
  - 移动端视觉与原生动效深度精修（借鉴 `egoist/mygo-music`、`OuterTune`、`awesome-design-md` 与 Vaul / Motion Primitives / Sonner 设计思路）：
    - 去边框化分层表面色板（深色 `#0E0E12/#18181F/#22222C`、浅色 `#F3F4F8` 画布配纯白阴影浮卡）与自动状态栏深浅图标同步；发现页 16:10 通栏封面卡片（含按压缩放反馈与 280ms 封面柔和淡入）与一体化胶囊直达栏；搜索页仅保留持久化本地「最近搜索」记录（移除写死热词）、出结果自动收起并将多 P 角标移入缩略图；曲库单行横向滚动胶囊标签与真实用户头像；移动端专属两级原生分组设置页（一级置顶真实圆形头像账号卡 + 两组内缩发丝线菜单，二级含三列迷你手机主题预览卡、勾选音质列表、可视化存储空间条、行内分组 WebDAV 表单）
    - **Vaul 风格原生跟手拖拽抽屉**：全部底部抽屉（待播队列 / 登录 / 手搜歌词 / 加歌单 / 新建歌单）支持弹簧滑升、1:1 跟手向下拖拽、向上越界橡皮筋阻尼、按甩动速度松手关闭，以及底层页面同步微缩圆角景深（浅色下自动切换纯黑状态栏与景深无缝一体）
    - **弹簧滑动指示器**：底部导航栏激活胶囊跨 Tab 弹簧横移、三段/两段式分段控件单胶囊滑块（含非选中项之间自动淡隐发丝线与浅色双层阴影）、播放页顶栏 `歌曲 | MV` 弹簧毛玻璃切换器
    - **全屏播放页与全局质感**：桌面端与移动端统一采用 18 桶饱和度加权 HSV 主色提取 + 48×48 柔焦彩色玻璃封面氛围层 + 通顶到底无断层渐变；移动端支持轻扫迷你播放条向上展开、按住播放页顶栏或封面跟手下拉收起，以及 Sonner 风格轻盈浮层提示胶囊
  - 桌面端解码器拆入 `!android` 构建标签，Android 包体不再链接 `tphakala/go-aac`
  - 成功编译输出正式签名 Android APK 与 AAB，经 `aapt2` 与 `apksigner` 实测确认最终 APK 已正确合并 `PlaybackService`、后台媒体权限、`127.0.0.1` 明文安全策略与正式签名证书

## 决策日志与实测记录

- **六项日常体验缺陷修复与功能补齐（桌面端 + 移动端，含真机 E2E 实测）**：
  - **GitHub 开源仓库展示美化**：在桌面端设置页「软件更新」卡片与移动端「设置 → 软件更新 → 版本信息」卡片中引入官方 GitHub Octocat 与外链图标，升级为圆角仓库行卡（简洁短链 `github.com/Xichun123/MyBilibili` + 桌面端一键复制地址与「访问仓库」胶囊按钮）。
  - **评论展开保持滚动位置**：将桌面端全屏评论面板与移动端评论抽屉（含楼中楼子视图）的 `ScrollView` 抽离出 `commentsVer` 动态块并按结构帧键隔离，同时绑定持久化 `ScrollState`（刷新评论时主动归零），彻底消除点击「展开全文 / 收起」「查看回复」「加载更多」或移动端楼中楼返回后跳回顶部的问题。
  - **搜索栏输入 `l` 与全局快捷键冲突根治**：在 `App` 新增统一文本输入框焦点追踪（`bindTextInput` 覆盖桌面与移动端全部输入控件），在输入框聚焦时动态卸载无修饰键全局 `ui.Shortcut`（`Space` / `[` / `]` / `M` / `L`，其中 `L` 仅在观看原视频 MV 剧场或全屏时挂载），防止底层框架标记按键已处理而截断系统输入法与字符录入。
  - **单按钮三态播放模式下拉选择器**：移除桌面端底栏与全屏播放页中令人困惑的双按钮轮换设计，统一为单按钮三态展示 + 点击展开 `PopoverBase` 下拉选单（移动端唤起 Vaul 底部选择抽屉），一步直选「列表循环 / 单曲循环 / 随机播放」并持久化至本地状态。
  - **跨 BV 号收藏单曲防重模式（可开关）**：在 `internal/library/dedup.go` 复用分层标题清洗（`lyrics.CleanTitle`）与版本修饰词规整实现跨 BV 号同名曲目检测（兼容 `歌手-歌名`/`歌名-歌手` 反序、保护不同显式原唱与单字歌名防误伤，并顺带兼容单 P 视频 `CID == 0` 精确去重）；桌面端与移动端设置页提供持久化开关，开启后在点红心或加入歌单命中同名时弹出对比确认弹窗/抽屉（歌单选择器同步显示「已在歌单」「已有同名」标记），同步修正移动端全屏播放页顶部 Toast 避让 `[歌曲 | MV]` 分段栏。
  - **Android 首页二次返回防误触退出到桌面**：将 `registerShortcuts` 中的 `ui.KeyEscape` / `ui.KeyBack` 由常驻挂载改为按 `canHandleEscapeOrBack` 动态挂载；仅在有弹层、抽屉、播放页、全屏视频、二级设置页、非首页标签或首页未进入退出确认窗口时接管返回。在「发现」首页首次执行返回会弹出「再按一次返回退出到桌面」并开启 2 秒确认窗口（超时、切换页面或退后台恢复时自动解除防误触）；2 秒内再次返回时快捷键已卸载，MyGo 上报 `SetBackAvailable(false)` 将返回权交还系统正常退出到桌面且再次切回正常恢复。
  - **实测验收**：新增 `internal/library/dedup_test.go` 与 `internal/app/ui_ux_fixes_test.go`，通过 `go tool mygo vet .`、`go test -race -count=1 ./...`、`go tool mygo native check internal/androidmedia`、Windows/Linux 交叉编译与 macOS / Android 实机构建；macOS 桌面端真窗 E2E（`npm run test:mac` 2/2 通过，验证搜索框连续输入 `love music l`、防重开关、美化 GitHub 行卡与底栏单按钮播放模式下拉切换）与 Redmi K20 Pro 物理真机 Android E2E（`npm run test:android` 1/1 通过，零崩溃日志，完整验证防重开关、GitHub 行卡、播放模式抽屉、评论抽屉、原视频 MV 与首页二次返回防误触确认退出到桌面并重新唤起恢复），并对双端关键实机截图完成独立视觉复核（零缺陷）。
- **Android 真机底部滑动抖动与滚动掉帧根因定位修复（Redmi K20 Pro 实测验收）**：
  - **真机根因定位**：在物理 USB 真机 Redmi K20 Pro（Snapdragon 855 Plus / Adreno 640 / Android 10，`1080×2340`）复现此前已包含提交 `09c885d` 的安装包，结合 `SurfaceFlinger --latency`、逐帧录屏位移分析与 MyGo `MYGO_FRAME_STATS` / 框架渲染源码排查，发现 `09c885d` 仅规避了 `ScrollView.PullToRefresh` 在底部越界跳过 `0.25x` 阻尼导致 4 倍拉伸的次因，而造成真机底部滑动剧烈卡顿抖动的真正根因有三处渲染瓶颈：
    1. **越界拉伸期 CPU 裁剪蒙版重绘风暴**：移动端发现页卡片、封面容器、歌单/搜索缩略图、迷你播放条与头像普遍在 `ui.Image` 外层包裹 `style.Overflow(style.Clip)` + `style.Radius(...)`。Android 底部越界拉伸（`overscrollStretch`）对滚动容器施加纵向缩放矩阵时，MyGo `internal/gpu/gpu.go` 会将缩放变换下的圆角裁剪回退为每帧 CPU 光栅化覆盖蒙版（`raster.ClipMask`）并重新上传 GPU，导致发现页底部越界帧耗从 `66 ms` 暴涨至 `149–215 ms`（仅 5–6.7 FPS，搜索页峰值达 `414 ms`）；且回弹积分器受 `dt<=50ms` 限幅呈约 3 倍慢放、每帧跳变 35–40px，残余回弹态还会吞掉紧随其后的向下手势并反向拉伸。
    2. **四层冗余全屏底色与封面双层过绘**：移动端同时叠加了四层全屏不透明背景（`e.root` 主题底色 + `ui_main.go` 根 `Box` + `mob-shell-outer` + `mob-shell-root`）以及每张已加载封面背后的两层冗余底色（整卡 `Surface` + `coverBox` 的 `SurfaceRaised`）。受 Android 状态栏安全区偏移影响，MyGo 遮挡剔除（`planCull`）未能剔除任何一层（`0 ops culled`），每帧在 GLES 着色器中多绘约 1000 万像素导致 GPU 持续满载 99.9%，正常滑动仅 15–20 FPS。
    3. **浅色模式多卡片高斯阴影拆分**：浅色主题 `mobCardStyle` 为每张滚动卡片施加 `Blur: 10` 高斯 `BoxShadow`（及迷你播放条 `Blur: 20` 阴影），在滚动与越界时把浅色发现页批次推高至 89 批次、帧耗反弹至 `55 ms`。
  - **修复与旧提交清理**：
    - `internal/app/ui_motion.go`：扩展 `renderFadeCover` 支持透传原生 `style.Radius(...)` 着色器圆角，并新增 `renderFadeCoverWithPlaceholder`，让占位底色随 `LiveOpacity` 归零自动跳过绘制，消除封面加载完成后的底层过绘。
    - `internal/app/ui_mobile.go` + `internal/app/ui_main.go`：移除全部移动端卡片/缩略图/迷你播放条/头像外层冗余 `style.Overflow(style.Clip)`；移动端根 `Box` 及无抽屉展开时的 `mob-shell-outer`/`mob-shell-root` 改为透明，由 `uiTheme.Background` 统一填充整屏底色；发现页卡片深浅双主题统一仅对底部文字区绘制 `Surface` 圆角、封面区由图片原生圆角直绘；浅色 `mobCardStyle` 改用 `0.5dp` 极细边框替代高频高斯阴影并收敛迷你播放条阴影半径；同时保留 `09c885d` 规避框架 `PullToRefresh` 底部 4 倍拉伸的核心机制与 `bot=96` 留白，移除其外层 `wrap` 上冗余的 `style.Overflow(style.Clip)`。
  - **真机前后对比与全量验收**：在同台 Redmi K20 Pro 真机沿完全相同手势路径复测——搜索页滚动帧间隔由 `49.7 ms`（最高 `414 ms`）降至 `16.6 ms` 满帧 **60 FPS**；发现页底部越界由 `149.1–215 ms`（6.7 FPS）降至深浅双主题均稳定 `23–26 ms`（SurfaceFlinger 中位 `33.2 ms`、帧间位移平滑单调、零反向拉伸陷阱、较原版提速 **4.5–6.5 倍**）；深浅主题真机截图核验卡片圆角、封面与底栏视觉完整，补充深浅主题与封面淡入回归测试并通过全量 `go tool mygo vet .`、`go vet ./...`、`go test -race -count=1 ./...` 与 Android 原生模块检查。
- **更新弹窗防误触、版本信息补齐 GitHub 地址与简洁发版日志流水线**：
  - **更新弹窗禁止点击空白处关闭**：将桌面端 `renderDesktopUpdateModal` 与移动端 `renderMobileUpdateModal` 由带 `layerOutside` 外部点击关闭的 `ui.DialogBase` 改为 `ui.Show` + `ui.Overlay` + `.Modal()`，保留焦点锁定、点击防穿透与平滑进出场动效，同时彻底禁止点击/轻触遮罩空白处误关更新弹窗，仅通过弹窗内明确按钮（「关闭」「稍后再说」「忽略此版本」等）关闭。
  - **版本信息补齐 GitHub 地址**：在桌面端设置页「软件更新」卡片及移动端「设置 → 软件更新 → 版本信息」卡片中新增项目 GitHub 仓库地址（`https://github.com/Xichun123/MyBilibili`）与一键打开按钮（`OpenGitHubRepo`）。
  - **简洁用户向更新日志流水线**：新增根目录 `CHANGELOG.md` 并在 `.github/workflows/release.yml` 改为自动提取当前版本的简洁中文更新说明写入 GitHub Release（不再使用冗长的自动提交记录），同步对接 MyGo 原生桌面更新清单与 Cloudflare R2 `latest.json`，并将「简短、不讲技术细节、只写新增功能与修复问题」的日志规范写入 `AGENTS.md`。
- **Android 端发现页底部越界拉伸抖动修复与模拟器实测验收**：
  - 根因定位：在 Android 16 arm64 模拟器（`LegCap_API36`）复现并逐帧测量发现，发现页此前直接将框架 `ScrollView.PullToRefresh` 挂在主滚动容器上；MyGo 底层在 Android `overscrollStretch` 模式下会因容器带有 `PullToRefresh` 而跳过 `0.25x` 越界阻尼缩放，导致滑到页面底部后再向上划一次时整屏卡片纵向剧烈拉伸（实测卡片高度由正常 `477px` 暴涨至 `541px`～`632px`，增幅 `+13.4%`～`+32.5%`）并猛烈回弹抖动；同时悬浮迷你播放条出现时原 `84dp` 底部留白略紧。
  - 修复方案：在 `internal/app/ui_mobile.go` 中移除 `ScrollView.PullToRefresh`，新增外层 `DragAxis(style.Vertical)` 下拉刷新容器（`renderMobileDiscoverPullToRefresh`）接管顶部下拉并渲染悬浮圆形加载指示器，在发现页 `ScrollView` 上增加 `OnPress` 阻断层防止触摸停顿超过 `pressDelay` 后向上拖动被外层截获，并将有播放曲目时的底部安全留白由 `84` 调至 `96` 以完整避开悬浮播放条。
  - 实测验收：在 `internal/app/ui_discover_test.go` 补充移动端触摸停顿滚动、底部越界不误触与顶部下拉刷新回归测试（含响应式纯净检查）；重编 Android arm64 APK 并安装至 `LegCap_API36` 模拟器实测验证，底部越界拉伸幅度由最高 `+32.5%` 降至 Android 原生轻微的 `+3.2%` 且无剧烈回弹抖动，顶部下拉刷新指示器与整批换新正常、底行卡片标题与歌手完整避开悬浮播放条，搜索/曲库/设置页底部滚动与 `logcat` 均无异常。
- **启动自动检测到新版本改为弹窗提示（桌面端 + 移动端统一居中弹窗）**：
  - 将启动后自动检查更新发现未忽略新版本时的提醒方式，从底部轻提示升级为直接弹出醒目的原生 `DialogBase` 居中更新弹窗（不再发冗余轻提示）：桌面端自动打开现有居中更新详情弹窗，移动端新增适配手机屏宽与深浅主题的居中更新弹窗（`renderMobileUpdateModal`，含弹簧缩放淡入/淡出、遮罩点击与返回键关闭、不触发底部抽屉背景微缩）；若移动端当前已停留在「设置 → 软件更新」二级页则跳过重复弹窗。
  - 完整保留「忽略此版本」静默策略（已忽略版本、已是最新、无正式发布或网络失败在自动检查下仍完全静默；手动点「检查更新」仍会清除忽略标记并展示弹窗），同步更新桌面与移动端设置页开关说明文案。
  - 在 `internal/app/ui_update_test.go` 补齐双端自动弹窗、忽略版本、静默兜底、移动端居中与遮罩层级像素校验及更新二级页防重复弹窗测试（均通过响应式健康检查），独立验收通过 `go tool mygo vet .`、`go vet ./...`、`go test -race -count=1 ./...`、Linux/Windows 交叉编译、`go tool mygo native check internal/androidmedia`、macOS 实机构建与 `MYBILI_SMOKE_EXIT=1` 冒烟启动退出以及移动端深浅双主题居中弹窗截图视觉复检。
- **发现页「热歌榜」切换为 B 站官方「全站音乐榜」周榜**：按用户选择将 `MusicHotRank` 主数据源从「音乐中枢综合热歌榜」切换为 B 站官方「全站音乐榜」（`toplist/all_period` + `toplist/music_list`），默认加载最新一期、点刷新切换近期往期周榜，接口不可用时自动依次兜底至综合热歌榜与音乐区热榜，同步更新桌面与移动端发现页副标题文案及单测/实网回归验证。
- **Android 模拟器全流程实测、热歌榜 `-404`（跨平台）与横屏全屏偏移修复**：
  - 在 Android 16 arm64 模拟器（`LegCap_API36`）完成最新 APK 全新安装与端到端全流程实测，并在实测与截图视觉审计中发现并修复两处真实问题：
    1. **发现页「热歌榜」取流 `-404`（跨平台问题）**：实网核验 B 站综合热歌榜接口（`comprehensive/web/rank`）全部 20 条记录中 `related_archive.cid` 均误填为 `related_archive.aid`，而外层 `cid` 才是真实分 P `cid`，导致新装冷启动用户在「热歌榜」点「播放全部」直接报 `code=-404`。已在 `internal/bilibili/discover.go` 拦截 `ra.cid == ra.aid` 避免覆盖真实外层 `cid`，并在 `internal/bilibili/client.go` 的 `PlayURL` 增加 `-404` 失效 CID 自动查详情自愈重试一次；补齐 `discover_test.go`、`client_test.go` 及 `TestLiveDiscoverSources` 实网 `PlayURL` 回归验证。
    2. **Android 横屏全屏 MV 挖孔屏偏移**：`internal/app/ui_mobile.go` 中 `renderMobileVideoFullScreen` 未像竖屏播放页一样用负 `SafeArea` 抵消根容器内边距，导致横屏全屏视频舞台整体右偏、左侧多出黑边且左侧控件双重缩进。已统一改为绝对定位抵消安全区贴边铺满，竖屏与全屏视频挂载同步切为 `ui.DynamicOn(getVideo, ...)`。
  - 修复并重打 APK 清数据复测通过：
    - 完整 Android E2E 套件（`e2e/tests/android.e2e.ts`）首次执行即 1/1 零重试通过（40.48s），覆盖深/浅双主题、发现页、中文搜索、曲库四栏、设置页、扫码/Cookie 登录抽屉、热歌榜真播、待播队列、竖屏 MV（实帧渲染且无同步遮罩）、横屏全屏 MV（实帧渲染、无遮罩且水平左右对称居中）、全屏滚动歌词页与评论底部抽屉，20 张截图中的关键页面均完成独立视觉核验。
    - 退后台保活与系统媒体按键实测通过：切至桌面后 `PlaybackService` 保持 `isForeground=true`（`mediaPlayback` 前台服务 + 3 按钮媒体通知栏），音频进度在后台持续推进，系统媒体键 `PAUSE` / `PLAY` / `NEXT` 在后台均可即时暂停、恢复与切换下一首并同步刷新 `MediaSession` 元数据，全程 `logcat` 零崩溃/零 ANR。
    - 全量静态检查与交叉验证通过：`go tool mygo vet .`、`go vet ./...`、`go test -race -count=1 ./...`、`MYBILI_LIVE=1` 实网热歌榜取流、`go tool mygo native check internal/androidmedia` 及 Windows/Linux 交叉编译均通过。
- **macOS（及跨端）原视频 MV 卡在「正在加载原视频画面…」根因修复**：
  - 根因定位：MyGo 保留式响应式迁移后，`internal/app/ui_main.go` 将带副作用的 `SyncVideoOnMainThread()` 放入仅依赖 `playerVer` 的 `ui.NewMemo` 中，且 `internal/player/controller.go` 的 `SyncVideoOnMainThread()` 在 `videoReady`/`videoSynced`/`videoBuffering`/异常状态变更后从未触发 `notify()`；即使底层 AVFoundation 在 0.5s 内解码出首帧，memo 因返回同一 `VideoInstance` 指针而吞掉更新、`playerVer` 不递增，导致桌面与移动端加载暗幕（`curtainAlpha` / `VideoReady`）永远不会撤去，且 Android 非信号轮询与持续音画漂移纠正也受同根因影响。
  - 根因修复：`SyncVideoOnMainThread()` 新增前后快照状态比对，仅在快照可见视频状态变化时触发 `notify()`，并在 `videoPlayer.Err() != nil` 时关闭失效实例、清理 HLS 会话并安全回退纯音频；`ui_main.go` 改为 `ui.Signal[player.VideoInstance]` + `ui.Watch` 驱动主线程同步（纯音频态零 `playTick` 开销，开启原视频后同步响应 `playTick` 与桌面端 `Ready/Buffering/Err` 信号）；`ui_nowplaying.go` 改为按 `VideoInstance` 引用 `ui.DynamicOn` 挂载视频层以支持同模式切歌替换。
  - 实证验收：新增 `internal/app/ui_video_test.go`（覆盖桌面剧场/封面小窗、移动端全屏/封面、先播后跳 89s、非信号轮询、错误回退与 `assertCleanReactivity`）与 `MYBILI_LIVE=1` 真网 macOS AVFoundation 像素级验证（复现并修复同款多 P 歌单视频 `BV1pr6aYiE97` 01:29 播放态与暂停态切入 MV，约 0.7–1.0s 撤幕并渲染真实视频画面），同步在 `e2e/tests/app.e2e.ts` 补齐「正在加载原视频画面…」退幕断言；`go tool mygo vet .`、`go vet ./...`、`go test -race -count=1 ./...`、性能预算测试（纯音频 80 行歌词切行保持 `Made=0, Bindings=13`）、Windows/Linux 交叉编译与 `go tool mygo build` + `MYBILI_SMOKE_EXIT=1` 全部通过。
- **国内直连更新加速通道（Cloudflare R2 + 自有域名 `dl.feralnext.com`）与双源自动回退**：
  - 在 Cloudflare 账号（APAC 区域）创建 `mybilibili-releases` R2 存储桶并绑定自定义域名 `dl.feralnext.com`，生成仅限该存储桶读写的最小权限 S3 API 凭证写入 GitHub Actions Secrets（`R2_ACCOUNT_ID` / `R2_BUCKET` / `R2_ACCESS_KEY_ID` / `R2_SECRET_ACCESS_KEY`）。
  - 新增零外部依赖同步工具 `cmd/r2sync` 并接入 `.github/workflows/release.yml` 的 `publish` 阶段：每次发版自动将全平台安装包、桌面更新归档/增量补丁、重写下载地址后的签名 `update-*.json` 及 `latest.json` 并发同步至 `https://dl.feralnext.com/mybilibili/`，并自动保留最近 5 个版本目录、清理更早历史对象（长期占用控制在 650 MB 以内，远低于 R2 10 GB 免费额度）。
  - 升级 `internal/updater` 为全平台「自有域名直连优先 + GitHub 自动回退」架构：桌面端通过 `mygo.Updater.SetSource` 优先从 `dl.feralnext.com` 读取更新清单与下载归档/增量补丁（仍强制执行内置 Ed25519 公钥验签），镜像不可用时自动回退 GitHub；移动端与非原生通道优先拉取 `dl.feralnext.com/mybilibili/latest.json` 获取直连 APK 下载地址，失败无缝回退 GitHub 网页与 API 通道；同步更新桌面与移动端设置页更新源文案。
  - 已完成当前线上全平台产物回填至 `dl.feralnext.com` 并实网验收通过：强制屏蔽 GitHub（HTTP 500）下安卓检查与桌面签名清单直连均正常通过，APK 直链返回 HTTP/2 200；`go tool mygo vet .`、`go vet ./...`、`go test -race -count=1 ./...` 全 12 个测试包零竞态通过。
- **Android 端检查更新规避 GitHub REST API 匿名限流**：
  - 定位到 Android 端不走桌面签名清单，此前每次检查更新都直接请求 `api.github.com/repos/.../releases/latest`，在共享代理或移动网络出口 IP 上容易触发匿名每小时 60 次限额（HTTP 403/429），弹出「GitHub 接口访问受限，请稍后再试」。
  - 改造 `internal/updater` 为「GitHub Web 优先 + REST API 按需补全 + Web 附件兜底」流程：优先通过不受 REST API 限额约束的 `github.com/<repo>/releases/latest` 探测最新标签，当前已是最新版本时单次请求直接结束、零 API 配额消耗；检测到新版本时短超时尝试 REST API 补全更新日志与精确文件大小，一旦触发 403/429 或异常立即无缝回退解析 `github.com/<repo>/releases/expanded_assets/<tag>` 获取当前平台安装包直链（如 Android arm64 APK）与发布时间。
  - 新增模拟 403/429 限流、无更新零 API 调用、纯 HTML 重定向、无正式发布及实网回退测试，通过 `go tool mygo vet .`、`go vet ./...`、`go test -race -count=1 ./...`、`MYBILI_LIVE=1` 实网强制 403 回退验证及 `go tool mygo build -platform android/arm64` 编译打包。
- **「发现音乐」多源推荐体系升级（桌面端 + 移动端）**：
  - 移除已停更的旧版 `ranking/v2?rid=3` 与已下线的 `dynamic/region` 回退路径，在 `internal/bilibili/discover.go` 新增四个实网在更数据源及多级自动兜底：B 站官方音乐综合热歌榜（`centralization/interface/music/comprehensive/web/rank`，支持翻页换批，兜底至全站音乐周榜 `toplist` 与去噪后的新版 `ranking/v2?rid=1003`）、新歌速递（`centralization/interface/new/music`）、新版音乐分区推荐流（`region/feed/rcmd?from_region=1003`，递增 `display_id` 真换一批并过滤 60 秒以下短段子）以及免登录相关推荐（`archive/related`，优先排序音乐分区曲目）。
  - 在 `internal/app/discover.go`、桌面端与移动端发现页同步接入四段弹簧切换（**猜你喜欢 / 热歌榜 / 新歌速递 / 音乐区**）：已有红心或播放历史的用户默认进入「猜你喜欢」（从本地红心/最近播放/歌单随机抽取最多 3 首种子并发拉取相似曲目并轮询交错去重，点刷新优先切换未用过的种子）；冷启动无记录用户默认进入「热歌榜」，切至「猜你喜欢」时提供友好引导；热歌榜与音乐区点刷新或下拉刷新真正翻页/换批；卡片对无时长字段的新歌条目自动隐藏时长角标避免显示 `00:00`。
  - 新增 `internal/bilibili/discover_test.go` 与 `internal/app/ui_discover_test.go`，通过 `go tool mygo vet .`、`go vet ./...`、`go test -race -count=1 ./...`、`MYBILI_LIVE=1` 实网联调、macOS 打包与独立冒烟启停、macOS 真窗口 E2E（`npm run test:mac`，2/2 用例，10.28s）及 Android arm64 打包编译。
- **macOS 菜单栏点击崩溃与移动端开关状态丢失修复**：
  - **macOS 菜单栏点击崩溃**：定位到 `internal/app/ui_tray.go` 状态栏浮层在开启毛玻璃（`Vibrancy`）或跟随系统主题时，`ui.Effect` 内读取 `c.Theme()` 后再调用 `c.SetTheme(buildUITheme(...))` 写入新主题指针，触发 MyGo 响应式自激循环（`panic: reactive: effects keep waking each other`）。改为在毛玻璃或跟随系统主题时直接调用 `c.SetThemes(lightTheme, darkTheme)` 托管系统外观切换、不再在主题副作用内读 `c.Theme()`；已在真实 macOS 打包产物上沿原路径连续验证点击菜单栏图标打开、收起、再打开均无崩溃。
  - **移动端 WebDAV 自动同步（及同根因的 MV 叠加歌词、自动检查更新）开关状态丢失**：定位到 MyGo `mobile.Switch` 仅在自身 `OnClick` 中翻转信号而不会触发 `OnChange`，导致移动端全部 3 处 `.OnChange(...)` 持久化回调均未执行；用户开启 WebDAV 自动同步时仅翻转了临时局部信号，点击保存时仍把旧的 `false` 写回磁盘。新增统一封装 `mobSwitch` 接管 `OnClick` 触发轻触反馈与业务持久化回调，移除多余临时信号并同步修复 3 处移动端开关；新增 `TestTrayPopoverVibrancyAndSystemThemeNoCycle` 与 `TestMobileSwitchesPersistOnClick`，通过 `go tool mygo vet .`、`go vet ./...`、`go test -race -count=1 ./...`、macOS 实机菜单栏点击验收与 Android arm64 打包编译。
- **范围取舍（用户明确）**：跳过动态音量均衡与空降助手；按用户多端同步需求完成 WebDAV 双向合并同步（兼容坚果云、Alist/OpenList、Nextcloud 与 NAS）。
- **冒烟测试捕获并修复的退出缺陷**：接入桌面悬浮歌词窗后，首次实机冒烟测试发现 `deskLyrics` 窗口在 `OnClose` 中无条件拦截了关闭事件，导致 `mygo.App.Quit()`（含 Cmd+Q 与托盘退出）被取消。已补充 `closing` 状态与 `Destroy()` 销毁逻辑并复测通过。
- **桌面端居中弹窗遮罩压顶缺陷修复**：排查「添加到歌单」弹窗发灰且点不到选项的问题，定位到上次重构引入的层级问题——半透明遮罩 `scrim` 使用了 `Absolute()`，而居中包裹弹窗卡片的 `Column` 处于普通流，导致 MyGo 在绘制与点击命中时均将遮罩压在弹窗上方（同时影响桌面端加歌单、登录、手动搜词三个弹窗）。已将三处居中容器统一改为 `Absolute()` 兄弟层，并顺手补齐 `toastMsg` 在主线程与后台协程间的锁保护；新增 `TestDesktopModalsNotBlockedByScrim`（含像素亮度与命中校验）并通过 `go test -race ./...` 与 `go tool mygo build` 冒烟验证。
- **本地歌单重命名功能补齐（桌面端 + 移动端 + 多端同步）**：数据层新增 `Store.RenamePlaylist`（去首尾空白、空名与不存在校验、同名免写盘、更新 `NameUpdatedAt`/`UpdatedAt` 并触发 WebDAV 自动同步）；桌面端在左侧栏「我的歌单」行增加悬停/选中显现的重命名按钮，并在歌单详情页操作栏新增「重命名」按钮，统一唤起居中重命名弹窗（自动聚焦全选原名、支持回车保存与 Esc/遮罩关闭，沿用 `Absolute()` 兄弟层防遮罩压顶）；移动端在歌单操作栏新增重命名按钮与 Vaul 风格底部抽屉。已补充数据层、WebDAV 合并与桌面/移动端无头 UI 测试，独立复跑 `go vet ./...`、`go test -race -count=1 ./...`、`go tool mygo build` 及实机启动退出冒烟全部通过。
- **状态栏迷你播控卡片与右键快捷菜单（桌面端）**：新增 `internal/app/ui_tray.go`，托盘图标与浮层统一由 `App.AttachTray` 管理（`main.go` 只传入图标与显示/隐藏主窗口、退出回调）。左键在菜单栏图标下方弹出宽 356、随内容自适应高度（上限 540）的非激活毛玻璃浮动面板（`Popover: false` + `Vibrancy: mygo.VibrancyPopover` + `CornerRadius: 12` + `Shadow: true`；避开 MyGo `NSPopover` 锚定托盘时调用 `activateIgnoringOtherApps` 把后台主窗口一并拉到前台的问题）：正在播放封面与歌名（点击回到全屏播放页）、红心、进度条与等宽时间、循环模式/上一首/38px 圆形播放键/下一首/一键看 MV（打开主窗口并切到剧场模式）、横向音量条与静音、桌面歌词开关与锁定、行内展开的音质列表与「接下来播放」列表（两者互斥；队列视口严格显示完整 4 行、超出滚动，标题栏显示「共 N 首」；音质码率统一标注为「N kbps」）、打开主窗口与退出；macOS 下沿用系统毛玻璃材质并按系统深浅外观取色，其他平台使用自绘圆角表面。右键弹出动态快捷菜单（显示/隐藏主窗口、桌面悬浮歌词与锁定勾选、立即同步曲库〔未配置 WebDAV 时禁用并提示〕、检查更新、退出）；Linux 因 AppIndicator 不回调点击，改为常驻菜单并在顶部提供「打开迷你播控」。托盘悬停提示随曲目与播放状态更新，菜单栏图标旁不显示文字。浮层关闭即销毁窗口并重置展开状态，退出时在 `App.Close` 中销毁浮层与托盘，不拦截退出。新增 `ui_tray_test.go`（假播放器注入的无头交互测试、非激活浮层配置回归测试与菜单构建测试），深浅主题与毛玻璃/自绘表面多状态截图已逐张复核。
- **应用内检查更新与签名发版流水线（GitHub Releases + MyGo 原生自更新）**：
  - 在仓库外生成 MyGo Ed25519 更新签名密钥对，将私钥写入 GitHub Secret `MYGO_UPDATER_PRIVATE_KEY`、公钥与仓库 `Xichun123/MyBilibili` 写入 `mygo.json`，并升级 `.github/workflows/release.yml` 为桌面端自动生成、校验并上传签名 `update-*.json` 清单及 `.tar.gz`/`.delta` 更新包（先传包后传清单）。
  - 新增 `internal/updater` 双轨更新引擎：签名桌面发布包优先走 `mygo.Updater` 实现应用内下载、Ed25519 验签、实时进度条、原地覆盖与一键重启更新（若线上 Release 尚未含清单则自动平滑降级）；Android 端及开发/本地构建走 GitHub Releases API 对比语义版本并自动匹配当前平台安装包（`.apk`/`.dmg`/`-setup-*.exe`/`.deb`/`.tar.gz`）一键打开下载。
  - 持久化本地「启动时自动检查更新」（默认开启，启动后延迟 4 秒后台静默检查，发现未忽略新版本轻提示）与「忽略此版本」状态；补齐桌面端设置页「软件更新」卡片、居中更新详情弹窗（严格高于遮罩、含更新日志与下载进度）、状态栏右键菜单「检查更新」项、侧边栏设置未读红点，以及移动端设置二级页「软件更新」与一键下载 APK。
  - 已通过 `go vet ./...`、`go test -race -count=1 ./...`、带 `MYGO_UPDATER_PRIVATE_KEY` 的签名 `go tool mygo build`（验证产出 `update-darwin-arm64.json` 与 `.tar.gz`）、实机启动退出冒烟以及 6 张深浅主题界面独立视觉审查（零必改项）。
- **双源只读评论（网易云热评 + B 站原视频评论，桌面端 + 移动端）**：
  - 新增 `internal/comments` 双源只读评论引擎与 `internal/bilibili/replies.go`：网易云评论优先走免登录明文 `v2` 接口（支持最热 / 推荐〔`sortType=99`〕/ 最新与楼中楼回复），风控时自动降级纯 Go 标准库 `eapi` 加密通道与 `v1` 兜底；B 站评论复用现有 WBI 签名与登录态拉取视频评论、UP 主置顶与楼中楼，支持自动提取 `MM:SS` 时间点点击空降，未登录态明确提示并可一键登录查看完整评论区。内置 110+ 网易云与 B 站常用方括号文本表情到系统原生 Emoji 映射、长评 5 行折叠、已删除引用安全兜底、会话内 TTL 缓存与独立有界 80 张缩略图 LRU 头像缓存（`?param=80y80` / `@80w_80h_1c.jpg`）。
  - 统一歌词与评论的网易云歌曲绑定：`internal/library` 新增按单曲 `(bvid, cid)` 持久化的 `NetEaseBinding` 并纳入 WebDAV LWW 双向同步；`internal/lyrics` 保留命中歌曲 ID 并提供高置信度自动匹配（无匹配自动平滑切到 B 站评论，评论顶部清晰展示匹配来源并支持一键「换一首」同步更新绑定）。
  - 桌面端在全屏正在播放页右侧分段切换扩展为 `歌词 | 评论 | 队列 (N)`，支持磨砂卡片、内联楼中楼展开、长评展开与一键复制；移动端在正在播放页辅助操作行新增评论入口，滑出 Vaul 风格深色底部抽屉及抽屉内「回复详情」子视图（触屏端去除桌面滚动条右留白以保持卡片左右对称）。仅在评论视图可见时按需加载并做切歌 320ms 防抖；已在 Android 16 真机（`PKJ110`）实测走通网易云热评、楼中楼、「换一首」改绑与冷重启持久化、B 站原生评论及 6 张真机截图视觉复检。
- **搜索 / 收藏夹 / 合集列表播放高亮失效修复（桌面端 + 移动端）**：定位到 B 站搜索、收藏夹与合集接口不返回 `cid`（列表项 `CID == 0`、`Key()` 仅为 `BVID`），而播放器开播后解析视频详情将当前曲目更新为真实 `CID`（`Key()` 变为 `BVID:CID`），导致列表行等值比对恒为 `false`。统一抽离 `isCurrentTrack`（列表项无 `CID` 时按 `BVID` 匹配，双方均有 `CID` 时严格按 `(BVID, CID)` 匹配以保证多 P 详情页精确高亮），覆盖桌面端与移动端全部 6 处曲目列表/卡片视图；同时在当前播放行新增强调色声波图标（桌面端替代序号、移动端置于歌名前），新增 `ui_search_highlight_test.go` 做像素级高亮与多 P 隔离回归测试并通过全量 `go test -race` 与桌面端构建冒烟。
- **严格按 MyGo 1.0 官方文档完成全仓深度优化与性能预算固化**：
  - **依赖与网络传输**：升级 MyGo 框架依赖至最新 `v1.0.0-beta.6`；将全部 8 处 HTTP 客户端（B 站接口、WebDAV、歌词、双源评论、本地 DASH/HLS 代理、音频分片缓存、远程流与更新器）统一接入 MyGo 系统代理传输层（`mygo/netproxy`），对需要自定义连接池参数的客户端统一使用 `.Clone()` 避免并发修改共享传输层产生数据竞态；Windows 发版流水线（`.github/workflows/release.yml`）按文档补齐 `-tags=mygo_nowebview` 裁剪冗余 WebView 运行时。
  - **桌面端生命周期规范化**：`main.go` 接入 `RequestSingleInstanceLock` 与 `OnSecondInstance`（重复启动自动唤醒已有主窗口，移动端与冒烟模式跳过）；将资源清理迁至 `OnQuit`（`App.Close()` 增加 `sync.Once` 幂等保护），补齐 `OnQuitCanceled` 与 `OnWindowAllClosed`；为 `deskLyrics` 补齐 `SetQuitting`/`SetClosing` 退出态联动，解决迁出 `OnBeforeQuit` 后悬浮歌词窗拦截导致 `Quit()` 被取消的问题。
  - **长列表虚拟化、细粒度选中状态与滚动位置保持**：重构待播队列抽屉与正在播放队列为 `ui.List` 固定行高虚拟滚动；重构收藏夹、历史、本地歌单、搜索、发现与离线下载页为 `ui.For` 键控协调 + `ui.NewMemoFunc(..., slices.Equal)` 数据快照 + `ui.NewSelector` O(1) 选中态广播（含 `bar-mv`/`bar-speed` 消除音量变动引发的节点重建）；全屏歌词面板改用 `ui.NewSelector` + 原生 `ScrollIntoView(..., Align: Center, Animation: Smooth)` 居中平滑滚动；主内容滚动区按页面键绑定持久化 `ui.ScrollState`，切换页面往返保持阅读位置。
  - **桌面端弹层原生化与视觉微体验**：将登录、手动搜词、加入歌单、歌单重命名、软件更新详情弹窗及右侧待播队列抽屉统一迁移至 MyGo 原生 `ui.DialogBase` 浮层体系（自带弹簧入场/退场动画、自动背景淡入淡出、焦点锁定与 Escape 层级退栈，移动端 Vaul 跟手拖拽抽屉保持不变）；在 `theme.go` 引入包级 `style.LightDark` 双色令牌与复用样式束减少主题切换绑定开销；全屏正在播放页封面与歌名/作者接入 `ui.ContentTransition` 平滑切换，多处纯文本加载占位替换为官方 `plugins/loading` 旋转弧指示器（`loading.Arc`）。
  - **性能预算测试与全量实测验收**：新增 `internal/app/ui_perf_budget_test.go`（`Tester.Stats()` 量化预算 + `netproxy` 克隆防竞态回归测试）：60 首搜索列表+60 首队列下调节音量 `Made=0, Bindings=18, Restyled=0`；40 首收藏页触发无关曲库版本递增 `Made=0, Bindings=6`；深浅主题切换 `Made=0, Bindings=44`；80 行双语歌词切行 `Made=0, Bindings=13, Restyled=6`。全量验收结果：`go tool mygo vet .`、`go vet ./...`、`go test -race -count=1 ./...`（全部 11 个测试包）、`go tool mygo native check internal/androidmedia`、Windows（`-tags mygo_nowebview`）与 Linux 交叉编译、macOS 原生打包 + `MYBILI_SMOKE_EXIT=1` 真机启动退出冒烟、macOS 真窗口 E2E（`npm run test:mac`，2/2 用例，11.29s）以及 Android arm64 原生构建（`.apk`/`.aab`）全部通过。
- **MyGo 保留式响应式界面全量迁移（零兼容层）**：
  - 升级 MyGo 依赖并彻底移除全部旧版即时模式渲染、帧内状态钩子与过渡兼容代码，全站桌面端与移动端视图（主框架、发现/搜索/收藏/歌单/设置、全屏正在播放与 MV 叠层、双源评论、托盘迷你播控、桌面悬浮歌词、应用内更新弹窗及 Vaul 跟手抽屉）全面重构为细粒度信号（`*ui.Signal`）、派生计算（`ui.Memo`）、受控边界（`ui.Show` / `ui.Dynamic` / `ui.DynamicOn`）、声明式样式（`style.*`）与原生入场/弹簧过渡动画。
  - `internal/player` 原生视频视图接口同步迁移至返回 `ui.Element`；所有窗口上下文读取统一在组件顶层捕获，消除跨线程或测试中写入信号时的上下文异常。
  - 在主流程及全部无头 UI 测试（桌面/移动导航、双源评论、重命名与登录弹窗、播放高亮、托盘浮层、更新页）接入响应式健康检查（验证无未追踪信号读取、无静态副作用、无视图内写信号）。
  - 验收结果：`go tool mygo vet .` 零告警、`go vet ./...` 通过、`go test -race -count=1 ./...` 全 11 个测试包零竞态通过、Windows/Linux 交叉编译通过、`go tool mygo native check internal/androidmedia` 通过、macOS 原生打包（`.app` / `.dmg`）及 `MYBILI_SMOKE_EXIT=1` 真机启动退出通过、macOS 真窗口 E2E（`npm run test:mac`，2/2 用例，11.75s，期间同步定位并修复了搜索页后台补齐分 P 数触发整表重建导致点击丢失的保留式渲染回归，桌面与移动端均改为独立 `searchPagesVer` 局部更新）、Android arm64 原生打包（`.apk` / `.aab`）通过。
- **全界面 E2E 视觉巡检与系统性修复**：逐屏截取并复核全部 22 组真实窗口画面（浅色与深色双主题），集中修复 10 类界面与交互缺陷：
  - 修复超过 10 小时多 P 视频时长折行（列表/离线下载/底部播放条/视频剧场时长统一加宽并禁止折行），并将 `140P` 等多 P 徽标移至时长列左侧，使所有行右侧时长与操作图标严格垂直对齐；行号宽度扩容至 32px 以兼容三位数收藏夹列表。
  - 修复音量弹窗滑块横向溢出的底层问题（MyGo 内置 `ui.Slider` 不支持竖向绘制，改用 `ui.SliderBase().Vertical()` 自绘竖直轨道、进度填充与圆点）。
  - 将主窗口重构为上下停靠结构（非半透明底栏叠加），彻底消除底栏透字与底部内容被遮挡问题，并修正滚动容器 `Basis(0).MinHeight(0)` 与内边距，使侧边栏与主内容区高度严格止于播放条之上。
  - 为主内容滚动区按页面与收藏夹/详情 ID 绑定独立 Key，修复从滚动后的设置页或长列表切换页面时未回到顶部的体验问题；同步修复「B 站收藏与合集」切换标签时沿用旧标签列表的问题。
  - 发现页卡片改为自适应等宽 `ui.Grid`（3/4/5 列）与统一底栏高度，修复含 `2P` 徽标卡片高度突出及右侧留白不对称的问题。
  - 全屏正在播放页与原视频剧场顶栏接入 `c.TitleBar()` 避让，彻底消除返回按钮与 macOS 交通灯重叠；正在播放页在浅色模式下也统一使用深色高对比强调色与深色圆角搜词弹窗。
  - 为多 P 视频详情页补充顶部「← 返回」按钮，补齐待播队列抽屉、搜词弹窗与加入歌单弹窗的悬停高亮、滚动容器与窄窗防挤压约束。
- **实测验证结果**：
  - Go 静态检查与单元测试：`go vet ./... && go test -v -count=1 ./...` 全部通过（覆盖缓存读写/LRU 淘汰/固定下载、多端曲库合并、本地 WebDAV 测试服务双向同步与 401 鉴权、持久化、播放器、歌词、无头 UI 交互）。
  - B 站真实接口与流媒体联调：`MYBILI_LIVE=1 go test -v -count=1 ./internal/bilibili ./internal/dashhls ./internal/player ./internal/lyrics` 全部通过（实时搜索 23 条、真实 192K DASH `.m4s` 20 秒连续解码与 30 秒跳转、99 行虚拟 HLS 清单、66 行网易云同步歌词）。
  - macOS 原生构建与冒烟：`go tool mygo build` 生成 `MyBilibili.app` 与 DMG，`MYBILI_SMOKE_EXIT=1` 实机启动并干净退出通过。
  - macOS 真窗口 E2E 与视觉巡检：`CI=1 E2E_TELEMETRY_DISABLED=1 npm run test:mac` 全部真窗口用例通过（2/2，18.7s），并完成桌面端深浅双主题 9 组真窗口两轮像素级视觉复检（发现并修复 Sonner 提示遮挡、侧边栏红条错位、队列抽屉顶白与遮罩断层、WebDAV 成功文案误红及搜索栏双层套框，复检 0 项必改项）
  - Android 编译、产物与真机实测：`go tool mygo native check internal/androidmedia`、`go tool mygo vet .`、`go test -race -count=1 ./...` 全部通过；`go tool mygo build -platform android/arm64` 成功产出 APK/AAB 并经 `aapt2` 核验 Manifest 与 `127.0.0.1` 明文安全策略；在 Android 16 物理真机（`PKJ110`，`1440×3168`）安装实测发现并修复仅提供 HE-AAC（`mp4a.40.5`）视频的 Android 硬解兜底、发现页直达输入框窄屏占位提示及亮色视频下控制按钮底色，随后沿同路径复测确认真实起播、原视频零中断同步（`42.3s -> 48.3s`）、退后台 `PlaybackService` 前台保活（`isForeground=true`）以及 `MEDIA_PAUSE` / `MEDIA_PLAY` / `MEDIA_NEXT` 后台切歌全部通过。

  - GitHub Actions 正式签名发布：已完成 macOS（arm64/amd64，含增量更新包与 Ed25519 签名清单）、Windows（amd64/arm64）、Linux（amd64/arm64）及正式签名 Android（arm64 APK）全平台构建校验与正式上线；移动端更新方式当前保持浏览器下载完整 APK，暂不投入自建增量补丁或应用内安装器。

## 下一步候选

- 按实际日常听歌反馈持续打磨 Android 端细节（如横屏全屏手势快进、WebDAV 与桌面端跨端双向同步实测），按需扩展 iOS 端
