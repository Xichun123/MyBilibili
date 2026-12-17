# 第三方开源许可说明（Third-Party Licenses）

MyBilibili 主体代码采用 [MIT License](LICENSE) 开源。构建和分发过程中使用的核心第三方组件及其许可协议如下。

## LGPL-2.1+ 组件与重编译说明

### `github.com/tphakala/go-aac`

- **项目地址**：<https://github.com/tphakala/go-aac>
- **许可协议**：GNU Lesser General Public License v2.1 or later（[LGPL-2.1 完整原文](LICENSES/LGPL-2.1.txt)）
- **使用范围**：仅在桌面端构建（macOS / Windows / Linux，`!android` 构建标签）通过 `github.com/egoist/mygo/audio/aac` 链接，用于解码 B 站 AAC-LC 音频流。Android 安装包（APK / AAB）由 AndroidX Media3 解码，不链接该库。
- **替换与重编译说明（LGPL-2.1 第 6 条）**：本仓库完整公开客户端源码与 Go 模块清单（`go.mod` / `go.sum`）。任何使用者均可按以下步骤将 `github.com/tphakala/go-aac` 替换为自行修改的版本并重新构建桌面客户端：

```bash
# 1. 克隆本仓库
git clone https://github.com/Xichun123/MyBilibili.git
cd MyBilibili

# 2. 在 go.mod 中将 github.com/tphakala/go-aac 指向你修改后的本地路径或仓库
go mod edit -replace github.com/tphakala/go-aac=/path/to/your/go-aac
go mod tidy

# 3. 重新编译桌面端
go tool mygo build
```

## 其他主要第三方依赖

| 组件 | 许可协议 | 用途 |
| :--- | :--- | :--- |
| [github.com/egoist/mygo](https://github.com/egoist/mygo) | MIT | 跨平台原生 UI、桌面音频/视频与打包工具链 |
| [AndroidX Media3](https://github.com/androidx/media) | Apache-2.0 | Android 端音频/视频播放与后台媒体会话服务 |
| [github.com/coder/websocket](https://github.com/coder/websocket) | ISC | 「一起听」客户端与服务端 WebSocket 通信 |
| [github.com/skip2/go-qrcode](https://github.com/skip2/go-qrcode) | MIT | 扫码登录二维码生成 |
| [golang.org/x/image](https://pkg.go.dev/golang.org/x/image) | BSD-3-Clause | 封面图片格式解码（WebP 等） |
| [github.com/mewkiz/flac](https://github.com/mewkiz/flac) | Public Domain / Unlicense | 桌面端 Hi-Res FLAC 音频解码（经由 `mygo/audio/flac`） |
