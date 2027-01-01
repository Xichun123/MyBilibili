# MyBilibili 项目约定与架构指南

## 项目定位

MyBilibili 是一款基于 Go 与 MyGo (`github.com/egoist/mygo`) 打造的原生 Bilibili 听歌应用：
- 界面风格与核心交互参考 MySpotify（侧边栏 + 悬浮底部播放条 + 全屏正在播放与歌词页），主打超低内存原生体验与**窗口内随时切换看原视频 / MV**（封面小窗、剧场、全屏三态）。
- 先期聚焦桌面端（macOS / Windows / Linux），并在播放内核与系统媒体控制层保持清晰的平台接口边界，便于后续扩展至 Android 端。

## 开发约束

- **开发期原则**：允许直接破坏性更新，不编写也不保留历史数据迁移或旧字段兼容层。
- **界面与文档规范**：界面显示文字与正式文档中不出现任何内部版本号。
- **版本号规范**：采用日期版本号 `YY.MMDD.N`（如 2027-01-01 当天首次发版为 `27.0101.1`，同日再发为 `27.0101.2`），`N` 从 1 起按当天发版次数递增；`mygo.json` 的 `version` 与 Git tag（`v27.0101.1`）保持一致，发布流水线会校验格式并据此推导 Android `versionCode`（`YY×1000000 + MMDD×100 + N`）。
- **发版更新日志规范**：每次发版前须在根目录 `CHANGELOG.md` 顶部补充对应版本（`## YY.MMDD.N`）的简洁用户向中文日志，篇幅简短、不写技术实现细节，只说明新增了什么功能、修复了什么问题；桌面端更新清单（`mygo build`）与 GitHub Actions 发布流水线会自动读取该段落同步到更新弹窗与发布页。
- **发版房间服同步检查**：每次发版前对比上个版本 tag，检查 `cmd/roomserver/`、`internal/roomserver/`、`internal/roomproto/` 是否有变更（`git diff <last-tag>..HEAD -- cmd/roomserver internal/roomserver internal/roomproto`）。仅当上述目录有改动时，须同步交叉编译 `linux/amd64` 二进制并通过 `vpsctl` 原子替换 RackNerd（`rn`）上的 `/opt/mybilibili-room/roomserver`、重启 `mybilibili-room.service`，并验收 `https://comusic.ixichun.com/healthz` 返回 `ok: true` 及 `MYBILI_LIVE=1 go test -v ./internal/room -run TestLiveRoomServerEndToEnd` 通过；未涉及这三处改动时无需重部署房间服。
- **数据最小单元**：统一以 `(bvid, cid)` 作为单曲最小标识，单 P 视频视为分 P 数为 1 的特例。
- **B站接口纪律**：
  - 统一通过 `internal/bilibili` 访问 B站接口；启动时预热 `buvid3` / `buvid4` / `b_nut` / `bili_ticket`。
  - WBI 签名严格按 `encodeURIComponent` 语义编码（空格为 `%20`、百分号编码大写），本地缓存密钥并在风控失效时刷新。
  - 所有翻页接口严格依据 `has_more` 判定，禁止按单页条数截断。
  - 取流优先使用 DASH（`fnval=4048`），常规音轨避开 HE-AAC（`mp4a.40.5`/`40.29`），高音质覆盖 `dash.flac.audio`（Hi-Res `30251`），节点排序降权 `mcdn`、优先正规镜像 CDN，所有分片请求携带 `Referer: https://www.bilibili.com/`、合法 `User-Agent` 与 `Range`。
  - 处理直链约 120 分钟过期：检测 `deadline` 预刷新并在拉流 403 时静默续签并跳回当前进度。
- **开源许可留意**：MyGo `audio/aac` 底层使用 `tphakala/go-aac`（LGPL 2.1+），正式对外打包分发前须核对合规要求。

## 目录与模块架构

- `main.go`：应用入口、单实例/托盘/菜单/窗口初始化。
- `internal/bilibili/`：登录认证（扫码登录、Cookie 持久化与续期）、WBI 签名、搜索/推荐/详情/收藏夹/合集/系列/稍后再看/历史、DASH 流解析、B站字幕。
- `internal/dashhls/`：本地回环零重封装虚拟 HLS 代理与音频 HTTP Range 代理（Keep-Alive 连接池 + Range 透传），为桌面与 Android 原生播放器提供极速 DASH 播放与缓存复用能力。
- `internal/androidmedia/`：MyGo Kotlin 原生模块，封装 AndroidX Media3（`MediaSessionService` + `ExoPlayer` + `TextureView` 原生视频视图）及 Android 后台媒体权限与本地回环安全配置。
- `internal/player/`：播放器核心状态机、队列与音画切换协调器，以及跨平台抽象接口（`AudioBackend` / `VideoInstance` / `SystemMedia`）；桌面端（`!android`）基于 `mygo/audio` 与 `mygo/ui/video`，Android 端（`android`）基于 `internal/androidmedia`（AndroidX Media3）。
- `internal/library/`：本地歌单、同步的收藏夹/合集、播放历史、单曲歌词偏移、多端曲库双向合并模型与持久化。
- `internal/cache/`：流式音频分片磁盘缓存（LRU 淘汰与坏块自愈）与手动固定离线下载管理。
- `internal/webdav/`：标准 WebDAV 多端同步客户端（连接测试、自动建目录、双向合并、上传覆盖与云端恢复）。
- `internal/lyrics/`：分层标题清洗、多源歌词聚合（网易云 + LRCLIB + B站字幕兜底）、LRC 解析与时间轴同步。
- `internal/app/`：MySpotify 风格原生 UI（侧边栏、发现与搜索、收藏与歌单、悬浮播放条、全屏播放页、窗口内三态原视频/MV 叠层与主题管理）。

## 常用命令与验收标准

- 响应式静态检查：`go tool mygo vet .`
- 单元测试：`go test ./...`
- 真实接口与流媒体联调测试：`MYBILI_LIVE=1 go test -v ./internal/bilibili ./internal/dashhls ./internal/player ./internal/lyrics`
- 开发运行：`go tool mygo dev`
- 打包桌面端：`go tool mygo build`
- 打包 Android（arm64）：`go tool mygo build -platform android/arm64`
- 检查 Android 原生模块：`go tool mygo native check internal/androidmedia`
- 每次完成阶段任务或方向变化后，及时同步更新根目录的 `STATUS.md`。
