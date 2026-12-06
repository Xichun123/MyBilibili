# MyBilibili

基于 Go 与 [MyGo](https://github.com/egoist/mygo) 构建的原生 B 站听歌客户端，支持桌面端（macOS / Windows / Linux）、Android 端与 iOS 端。

## 主要特性

- **原生听歌体验**：超低内存原生渲染（iOS 基于 Metal、Android 基于 OpenGL ES），支持深色 / 浅色 / 跟随系统主题，移动端提供跟手拖拽抽屉、弹簧滑动指示器与下拉收起播放页等原生交互。
- **随时切看原视频 / MV**：播放音频时可在窗口内无缝切换到原视频画面（封面小窗、剧场、横屏全屏），切画过程音频不中断。
- **高音质与无缝缓存**：支持自动选择最高音质（含 Hi-Res 无损）与单曲音质切换；内置可配置上限的流式磁盘缓存与手动离线下载，无网亦可播放。
- **B 站曲库与本地歌单**：支持扫码及 Cookie 登录，同步个人收藏夹、订阅合集与稍后再看；支持多 P 合集展开、自建歌单与本地搜索历史。
- **多源滚动歌词**：自动清洗合集序号与噪声词，聚合网易云音乐、LRCLIB 与 B 站原视频字幕，支持手动搜词替换与单曲时间轴微调，桌面端提供置顶悬浮歌词窗。
- **多端同步与后台播控**：支持标准 WebDAV（坚果云、Alist、Nextcloud、NAS）双向同步歌单与偏好设置；Android 端基于 Media3、iOS 端基于 AVFoundation 与 MediaPlayer 支持后台保活、锁屏 / 控制中心 / 灵动岛与蓝牙耳机播控。

## 快速开始

确保本地已安装 Go（构建 Android 需 Android SDK / NDK，构建 iOS 需 macOS + 完整 Xcode）：

```bash
# 本地开发运行（桌面端）
go tool mygo dev

# 构建桌面端安装包
go tool mygo build

# 构建 Android 安装包（arm64）
go tool mygo build -platform android/arm64

# 在 iOS 模拟器 / 真机上开发运行（需 macOS + Xcode）
go tool mygo dev -platform ios
go tool mygo dev -platform ios -device "<iPhone 名称或 UDID>"

# 构建 iOS 正式签名安装包（需配置 Apple 签名证书与描述文件）
go tool mygo build -platform ios

# 构建 iOS 侧载用未签名 IPA（无需付费开发者账号，可用 AltStore / SideStore / Sideloadly / TrollStore 安装）
./scripts/build-ios-unsigned.sh

# 运行单元测试
go test ./...
```

## 说明

- 本项目仅用于个人学习与日常听歌，所有内容均直接来源于 B 站公开接口，应用不上传任何 B 站登录凭据。
- 桌面端 AAC 解码底层依赖 `tphakala/go-aac`（LGPL 2.1+），Android 与 iOS 端均使用系统原生硬件解码器且不链接该库；对外分发桌面包前请留意相关开源许可要求。
