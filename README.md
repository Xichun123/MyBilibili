# MyBilibili

基于 Go 与 [MyGo](https://github.com/egoist/mygo) 构建的原生 B 站听歌客户端，支持桌面端（macOS / Windows / Linux）与 Android 端。

## 主要特性

- **原生听歌体验**：超低内存原生渲染，支持深色 / 浅色 / 跟随系统主题，Android 端提供跟手拖拽抽屉、弹簧滑动指示器与下拉收起播放页等原生交互。
- **随时切看原视频 / MV**：播放音频时可在窗口内无缝切换到原视频画面（封面小窗、剧场、横屏全屏），切画过程音频不中断。
- **高音质与无缝缓存**：支持自动选择最高音质（含 Hi-Res 无损）与单曲音质切换；内置可配置上限的流式磁盘缓存与手动离线下载，无网亦可播放。
- **B 站曲库与本地歌单**：支持扫码及 Cookie 登录，同步个人收藏夹、订阅合集与稍后再看；支持多 P 合集展开、自建歌单与本地搜索历史。
- **多源滚动歌词**：自动清洗合集序号与噪声词，聚合网易云音乐、LRCLIB 与 B 站原视频字幕，支持手动搜词替换与单曲时间轴微调，桌面端提供置顶悬浮歌词窗。
- **多端同步与后台播控**：支持标准 WebDAV（坚果云、Alist、Nextcloud、NAS）双向同步歌单与偏好设置；Android 端基于 Media3 支持后台保活与锁屏/耳机播控。

## 快速开始

确保本地已安装 Go（以及构建 Android 时所需的 Android SDK / NDK 环境）：

```bash
# 本地开发运行（桌面端）
go tool mygo dev

# 构建桌面端安装包
go tool mygo build

# 构建 Android 安装包（arm64）
go tool mygo build -platform android/arm64

# 运行单元测试
go test ./...
```

## 开源许可与说明

- 本项目主体源码采用 [MIT License](LICENSE) 开源；仅用于个人学习与日常听歌，所有内容均直接来源于 B 站公开接口，应用不上传任何 B 站登录凭据。
- 桌面端（macOS / Windows / Linux）AAC 解码底层依赖 `github.com/tphakala/go-aac`（LGPL-2.1+，Android 端不链接）；完整许可原文及替换重编译说明见 [THIRD_PARTY_LICENSES.md](THIRD_PARTY_LICENSES.md) 与 [LICENSES/LGPL-2.1.txt](LICENSES/LGPL-2.1.txt)。
