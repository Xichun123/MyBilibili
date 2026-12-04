# MyBilibili 开发状态

## 当前阶段

桌面端第二阶段视觉与核心体验升级已完成并通过全链路验证：界面与交互全面对齐 MySpotify，新增桌面悬浮歌词窗、流式分片离线缓存与手动固定离线下载、WebDAV 多端双向同步，并接入 `e2e`（`@e2e-dev/desktop`）跑通 macOS 原生真窗口自动化回归。

## 里程碑清单

- [x] 竞品与技术深度调研（覆盖 Biu、BBPlayer、bili-fm、MySpotify、MyGo 框架边界与 B站接口避坑）
- [x] 脚手架初始化（MyGo 原生项目、Git 仓库、`AGENTS.md`、`STATUS.md`、Serena Go 语言服务）
- [x] `internal/bilibili`：访客预热、WBI 签名、扫码登录与持久化、搜索/推荐/详情分P/收藏夹/合集/DASH 流与字幕（含真实接口实测）
- [x] `internal/dashhls` + `internal/player`：平台抽象播放引擎、纯音频流式解码与 403 续播、本地零重封装 HLS 代理、纯音频 ↔ 原视频无缝切流（含真流实测）
- [x] `internal/cache`：128KB 磁盘分片缓存（坏块自愈 + 可配置上限 LRU 自动淘汰）与手动固定离线下载（永不自动清理，无网直接解码本地音频）
- [x] `internal/library` + `internal/lyrics` + `internal/webdav`：本地歌单/持久化、标题清洗、网易云/LRCLIB/B站字幕多源歌词与偏移校准，以及基于时间戳与删除墓碑的 WebDAV 多端双向合并同步（含自动防抖同步，绝不上传 B 站登录态与密码）
- [x] `internal/app`：
  - 全面对齐 MySpotify 的中性灰视觉与 Oklch 强调色、24×24 矢量图标集、弹簧播放/暂停按钮、自绘丝滑进度条、竖直弹出音量面板（支持滚轮调节）
  - 全屏播放页自动居中平滑滚动歌词、剧场/全屏原视频模式下鼠标静置 3 秒自动淡出控件并隐藏指针
  - 独立透明置顶桌面悬浮歌词窗（不抢焦点、悬停拖拽与播控、锁定后鼠标穿透并保留中央解锁热区）
  - 左侧栏「离线下载」管理页与设置页缓存上限/清理、桌面歌词开关与字号设置、WebDAV 多端同步配置
  - macOS 菜单栏无文字单色模板图标与 1024×1024 彩色超椭圆 Dock 图标（头戴耳机 + 小电视双眼统一设计），以及右侧全宽标题拖拽条与队列抽屉顶栏拖拽
- [x] `e2e/`：接入 `@e2e-dev/desktop`，跑通 macOS 真窗口回归测试

## 决策日志与实测记录

- **范围取舍（用户明确）**：跳过动态音量均衡与空降助手；按用户多端同步需求完成 WebDAV 双向合并同步（兼容坚果云、Alist/OpenList、Nextcloud 与 NAS）。
- **冒烟测试捕获并修复的退出缺陷**：接入桌面悬浮歌词窗后，首次实机冒烟测试发现 `deskLyrics` 窗口在 `OnClose` 中无条件拦截了关闭事件，导致 `mygo.App.Quit()`（含 Cmd+Q 与托盘退出）被取消。已补充 `closing` 状态与 `Destroy()` 销毁逻辑并复测通过。
- **实测验证结果**：
  - Go 静态检查与单元测试：`go vet ./... && go test -v -count=1 ./...` 全部通过（覆盖缓存读写/LRU 淘汰/固定下载、多端曲库合并、本地 WebDAV 测试服务双向同步与 401 鉴权、持久化、播放器、歌词、无头 UI 交互）。
  - B 站真实接口与流媒体联调：`MYBILI_LIVE=1 go test -v -count=1 ./internal/bilibili ./internal/dashhls ./internal/player ./internal/lyrics` 全部通过（实时搜索 23 条、真实 192K DASH `.m4s` 20 秒连续解码与 30 秒跳转、99 行虚拟 HLS 清单、66 行网易云同步歌词）。
  - macOS 原生构建与冒烟：`go tool mygo build` 生成 `MyBilibili.app` 与 DMG，`MYBILI_SMOKE_EXIT=1` 实机启动并干净退出通过。
  - macOS 真窗口 E2E 回归：`e2e doctor` 全绿，`CI=1 E2E_TELEMETRY_DISABLED=1 npx e2e run` 两条真窗口用例全部通过（6.29 秒，覆盖真实搜索、待播队列抽屉、离线下载页、主题/缓存/桌面歌词/WebDAV 同步设置切换、真实起播、竖直音量面板、全屏歌词页及原视频 MV 剧场往返切换）。

## 下一步候选

- 扩展 Android 端（适配手机触屏布局 + AndroidX Media3 后台播控与视频插件，直接复用 WebDAV 多端同步）
