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

- **范围取舍（用户明确）**：跳过动态音量均衡与空降助手；按用户多端同步需求完成 WebDAV 双向合并同步（兼容坚果云、Alist/OpenList、Nextcloud 与 NAS）。
- **冒烟测试捕获并修复的退出缺陷**：接入桌面悬浮歌词窗后，首次实机冒烟测试发现 `deskLyrics` 窗口在 `OnClose` 中无条件拦截了关闭事件，导致 `mygo.App.Quit()`（含 Cmd+Q 与托盘退出）被取消。已补充 `closing` 状态与 `Destroy()` 销毁逻辑并复测通过。
- **桌面端居中弹窗遮罩压顶缺陷修复**：排查「添加到歌单」弹窗发灰且点不到选项的问题，定位到上次重构引入的层级问题——半透明遮罩 `scrim` 使用了 `Absolute()`，而居中包裹弹窗卡片的 `Column` 处于普通流，导致 MyGo 在绘制与点击命中时均将遮罩压在弹窗上方（同时影响桌面端加歌单、登录、手动搜词三个弹窗）。已将三处居中容器统一改为 `Absolute()` 兄弟层，并顺手补齐 `toastMsg` 在主线程与后台协程间的锁保护；新增 `TestDesktopModalsNotBlockedByScrim`（含像素亮度与命中校验）并通过 `go test -race ./...` 与 `go tool mygo build` 冒烟验证。
- **本地歌单重命名功能补齐（桌面端 + 移动端 + 多端同步）**：数据层新增 `Store.RenamePlaylist`（去首尾空白、空名与不存在校验、同名免写盘、更新 `NameUpdatedAt`/`UpdatedAt` 并触发 WebDAV 自动同步）；桌面端在左侧栏「我的歌单」行增加悬停/选中显现的重命名按钮，并在歌单详情页操作栏新增「重命名」按钮，统一唤起居中重命名弹窗（自动聚焦全选原名、支持回车保存与 Esc/遮罩关闭，沿用 `Absolute()` 兄弟层防遮罩压顶）；移动端在歌单操作栏新增重命名按钮与 Vaul 风格底部抽屉。已补充数据层、WebDAV 合并与桌面/移动端无头 UI 测试，独立复跑 `go vet ./...`、`go test -race -count=1 ./...`、`go tool mygo build` 及实机启动退出冒烟全部通过。
- **状态栏迷你播控卡片与右键快捷菜单（桌面端）**：新增 `internal/app/ui_tray.go`，托盘图标与浮层统一由 `App.AttachTray` 管理（`main.go` 只传入图标与显示/隐藏主窗口、退出回调）。左键在菜单栏图标下方弹出宽 336、随内容自适应高度（上限 540）的非激活毛玻璃浮动面板（`Popover: false` + `Vibrancy: mygo.VibrancyPopover` + `CornerRadius: 12` + `Shadow: true`；避开 MyGo `NSPopover` 锚定托盘时调用 `activateIgnoringOtherApps` 把后台主窗口一并拉到前台的问题）：正在播放封面与歌名（点击回到全屏播放页）、红心、进度条与等宽时间、循环模式/上一首/38px 圆形播放键/下一首/一键看 MV（打开主窗口并切到剧场模式）、横向音量条与静音、桌面歌词开关与锁定、行内展开的音质列表与「接下来播放」列表（两者互斥；队列视口严格显示完整 4 行、超出滚动，标题栏显示「共 N 首」；音质码率统一标注为「N kbps」）、打开主窗口与退出；macOS 下沿用系统毛玻璃材质并按系统深浅外观取色，其他平台使用自绘圆角表面。右键弹出动态快捷菜单（显示/隐藏主窗口、桌面悬浮歌词与锁定勾选、立即同步曲库〔未配置 WebDAV 时禁用并提示〕、检查更新、退出）；Linux 因 AppIndicator 不回调点击，改为常驻菜单并在顶部提供「打开迷你播控」。托盘悬停提示随曲目与播放状态更新，菜单栏图标旁不显示文字。浮层关闭即销毁窗口并重置展开状态，退出时在 `App.Close` 中销毁浮层与托盘，不拦截退出。新增 `ui_tray_test.go`（假播放器注入的无头交互测试、非激活浮层配置回归测试与菜单构建测试），深浅主题与毛玻璃/自绘表面多状态截图已逐张复核。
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

  - GitHub Actions 正式签名发布：已完成 macOS（arm64/amd64，含增量更新包与 Ed25519 签名清单）、Windows（amd64/arm64）、Linux（amd64/arm64）及正式签名 Android（arm64 APK）全平台构建校验与正式上线；移动端更新方式当前保持浏览器下载完整 APK/IPA，暂不投入自建增量补丁或应用内安装器。
- [x] iOS 端适配（`internal/iosmedia` + `internal/dashhls` 音频虚拟 HLS + `internal/player/backend_ios.go` + `internal/player/ios_bridge.go` + `scripts/build-ios-unsigned.sh` + `.github/workflows/ios.yml`）：
  - 新增 `internal/iosmedia` Swift 原生模块（`Package.swift` 仅声明 `.iOS(.v17)`，零侵入 macOS/Linux/Windows/Android 构建）：基于 `AVAudioSession`（`.playback` 类别、电话中断暂停与按需续播、拔耳机/断开 AirPods 自动暂停、`mediaServicesWereReset` 自愈）、`AVPlayer`（支持变速保调与切歌防竞态）与 `MPNowPlayingInfoCenter` / `MPRemoteCommandCenter` 提供后台保活、锁屏、控制中心与蓝牙耳机播控。
  - 新增基于 `UIView` + `AVPlayerLayer` 的静音硬件解码原视频画轨视图（`ui.NativeView`），全程静音且不干扰主音频会话，延续「纯音频常驻主时钟 + 静音视频画轨自动对齐」架构实现零中断纯音频 ↔ 原视频切换；横屏全屏视频适配 iPhone 灵动岛/刘海全屏铺满与透明点击承接层。
  - `internal/dashhls` 新增 `RegisterAudioHLS` 音频零重封装虚拟 HLS v7 VOD 端点（自动扫描 `ftyp`/`moov`/`sidx` 生成 `/a/<id>/index.m3u8` + `init.mp4` + `seg.m4s`，并兼容非 fMP4/裸 FLAC 降级），彻底解决 iOS `AVPlayer` 播放 B 站 DASH fMP4 在线分片及 `.m4s` 离线文件时的时长识别、精准 Seek 与 Hi-Res FLAC 硬解难题；同时在音质无缝切换前冻结旧实例实时进度，避免切音质回跳至 `0:00`。
  - 桌面端解码器收敛至 `!android && !ios` 构建标签（iOS 包体不再链接 `tphakala/go-aac`）；开启 iOS HE-AAC 硬件解码兜底；接入 `mygo.App.OnMemoryWarning` 在系统内存紧张时自动释放非当前封面与评论头像缓存；更新 `mygo.json` 补齐 `backgroundModes: ["audio"]`、`launchScreen` 与 `NSAppTransportSecurity.NSAllowsLocalNetworking: true`；补齐 iOS 更新包 `.ipa` 识别与移动端下载按钮文案。
  - 新增 `scripts/build-ios-unsigned.sh` 与 `.github/workflows/ios.yml`（并在 `release.yml` 接入 iOS 矩阵），支持在 macOS / GitHub Actions 上直接产出可侧载的未签名 arm64 IPA（兼容 AltStore / SideStore / Sideloadly / Impactor / TrollStore）及配置证书后的正式签名 IPA；已在 GitHub Actions `macos-latest` 跑通模拟器构建、iOS Simulator 实机拉起冒烟 E2E、arm64 IPA 打包校验，并在实体 iPhone（iOS 26.6）通过 Impactor 侧载成功运行。
  - 搜索体验与短链直达升级（桌面端 + 移动端同步）：`internal/bilibili` 升级为官网同款 WBI 搜索（每页 36 条，第 1 页综合排序并发合并 `search/all/v2` 的匹配 UP 主最新投稿与额外视频召回），支持 5 维排序（综合 / 最多播放 / 最新发布 / 最多收藏 / 最多弹幕）、无重复翻页（最多 50 页）以及 `b23.tv` / `bili2233.cn` 分享短链与 `av` 号自动解析直达；补齐移动端搜索与短链端到端交互 E2E（离线 mock + `MYBILI_LIVE=1` 真接口实测），并修复异步链接跳转时的主线程状态更新竞态。
  - PR 评审安全与真机体验加固：短链重定向强制升级 `https` 并限制 B 站域名白名单与超时错误透传；`av` 号改走本地算法免网络往返、搜索风控统一包装 `ErrRiskControl` 并限制 `all/v2` 额外等待上限与精确 UP 置顶；`Iosmedia.swift` 修复来电/Siri 中断回声清空自动续播、补齐切歌窗口 `beginBackgroundTask("TrackTransition")` 保活、在异步派发前同步更新快照避免锁屏 NowPlaying 回写旧值、消除切音质 `pendingSeekSeconds` + `play()` 竞态并仅对 `.m3u8`/本地文件启用精确定时；`dashhls` 无锁中断关闭避免弱网切歌阻塞播放主锁，加固 64 位 MP4 box 边界与旧实例控制短路；补齐横屏全屏 MV 叠加歌词安全区避让、前台低内存保留近期封面与 `coverSem` 并发限流、异步短链 `searchSeq` 复核、iOS 更新页侧载提示及 CI 权限/精简。

## 下一步候选

- 在实体 iPhone 上继续完成锁屏播控、后台切歌、AirPods 断开自动暂停、Hi-Res FLAC 与横屏全屏 MV 零中断切换的长时体验回归
