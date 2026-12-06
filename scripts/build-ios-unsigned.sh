#!/usr/bin/env bash
set -euo pipefail

# 构建用于自签/侧载（AltStore / SideStore / Sideloadly / TrollStore）的 iOS arm64 未签名（ad-hoc）IPA。
# 需要在安装了完整 Xcode（含 iOS SDK）的 macOS 上运行；若已有 Apple Developer 证书与描述文件，
# 直接运行 `go tool mygo build -platform ios` 即可产出正式签名 IPA。

if [[ "$(uname -s)" != "Darwin" ]]; then
  echo "error: scripts/build-ios-unsigned.sh must run on macOS with Xcode installed" >&2
  exit 1
fi

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

for cmd in go jq xcrun xcodebuild plutil ditto codesign; do
  if ! command -v "$cmd" >/dev/null 2>&1; then
    echo "error: required command not found: $cmd" >&2
    exit 1
  fi
done

NAME="$(jq -r '.name' mygo.json)"
IDENTIFIER="$(jq -r '.identifier' mygo.json)"
VERSION="${1:-$(jq -r '.version' mygo.json)}"
MIN_IOS="$(jq -r '.ios.minimumSystemVersion // "17.0"' mygo.json)"
OUT_ROOT="$(jq -r '.out // "build"' mygo.json)"
LAUNCH_BG="$(jq -r '.ios.launchScreen.background // "#0E0F12"' mygo.json)"
SLUG="$(printf '%s' "$NAME" | tr '[:upper:]' '[:lower:]' | tr -cs 'a-z0-9' '-' | sed 's/^-//;s/-$//')"
EXE_NAME="$(printf '%s' "$NAME" | tr -d ' ')"

echo "==> Checking iOS native module (internal/iosmedia)"
go tool mygo native check internal/iosmedia

SDK_PATH="$(xcrun --sdk iphoneos --show-sdk-path)"
SDK_VERSION="$(xcrun --sdk iphoneos --show-sdk-version)"
SDK_BUILD="$(xcrun --sdk iphoneos --show-sdk-build-version || true)"
CLANG_PATH="$(xcrun --sdk iphoneos --find clang)"
TARGET="arm64-apple-ios${MIN_IOS}"

XCODE_INFO="$(xcodebuild -version || true)"
XCODE_VER="$(printf '%s\n' "$XCODE_INFO" | awk '/^Xcode /{print $2}')"
XCODE_BUILD="$(printf '%s\n' "$XCODE_INFO" | awk '/^Build version /{print $3}')"
DT_XCODE=""
if [[ -n "$XCODE_VER" ]]; then
  IFS='.' read -r xm xn xp <<< "$XCODE_VER"
  xm="${xm:-0}"
  xn="${xn:-0}"
  xp="${xp:-0}"
  DT_XCODE="$(printf '%02d%s%s' "$xm" "${xn:0:1}" "${xp:0:1}")"
fi

MYGO_DIR="$(go list -m -f '{{.Dir}}' github.com/egoist/mygo)"
if [[ ! -d "$MYGO_DIR/internal/mobile/ios/Sources/MyGoHost" ]]; then
  echo "error: MyGo iOS host sources not found in $MYGO_DIR" >&2
  exit 1
fi

WORK="$(mktemp -d "${TMPDIR:-/tmp}/mybilibili-ios-unsigned.XXXXXX")"
trap 'chmod -R u+w "$WORK" 2>/dev/null || true; rm -rf "$WORK"' EXIT

OUT_DIR="$ROOT_DIR/$OUT_ROOT/ios-arm64"
mkdir -p "$OUT_DIR"
BUNDLE="$WORK/${NAME}.app"
mkdir -p "$BUNDLE/Frameworks"

echo "==> Compiling Go c-archive (GOOS=ios GOARCH=arm64, min iOS ${MIN_IOS})"
LDFLAGS="-s -w -X github.com/egoist/mygo.production=1 -X github.com/egoist/mygo.packageName=${NAME} -X github.com/egoist/mygo.packageVersion=${VERSION} -X github.com/egoist/mygo.packageIdentifier=${IDENTIFIER}"
GOOS=ios GOARCH=arm64 CGO_ENABLED=1 \
  CC="${CLANG_PATH} -target ${TARGET} -isysroot ${SDK_PATH}" \
  go build -trimpath -buildmode=c-archive -tags mygo_nodownload,mygo_noinspector \
  -ldflags "$LDFLAGS" \
  -o "$WORK/libapp.a" .

echo "==> Compiling MyGo iOS Swift host"
HOST_DIR="$WORK/host"
cp -R "$MYGO_DIR/internal/mobile/ios" "$HOST_DIR"
chmod -R u+w "$HOST_DIR"
xcrun --sdk iphoneos swiftc \
  -parse-as-library -module-name MyGoHost \
  -target "$TARGET" -sdk "$SDK_PATH" \
  -import-objc-header "$HOST_DIR/MyGo.h" \
  -wmo -O -c -o "$WORK/host.o" \
  "$HOST_DIR/Sources/MyGoHost"/*.swift

echo "==> Linking ${NAME}.app/${EXE_NAME}"
xcrun --sdk iphoneos swiftc \
  -target "$TARGET" -sdk "$SDK_PATH" \
  "$WORK/host.o" "$WORK/libapp.a" \
  -o "$BUNDLE/$EXE_NAME" \
  -Xlinker -dead_strip \
  -Xlinker -rpath -Xlinker @executable_path/Frameworks \
  -lresolv \
  -framework UIKit -framework WebKit -framework Metal -framework QuartzCore \
  -framework CoreText -framework CoreGraphics -framework Security -framework CoreFoundation \
  -framework UserNotifications -framework UniformTypeIdentifiers -framework Network -framework AVFoundation

echo "==> Building Swift native module Iosmedia.framework for iphoneos arm64"
MOD_DERIVED="$WORK/modules/Iosmedia"
(
  cd "$ROOT_DIR/internal/iosmedia/swift"
  xcodebuild \
    -scheme Iosmedia \
    -destination "generic/platform=iOS" \
    -derivedDataPath "$MOD_DERIVED" \
    -configuration Release \
    ARCHS=arm64 ONLY_ACTIVE_ARCH=NO \
    IPHONEOS_DEPLOYMENT_TARGET="$MIN_IOS" \
    CODE_SIGNING_ALLOWED=NO \
    -skipPackagePluginValidation -skipMacroValidation -quiet build
)

MOD_PRODUCTS="$MOD_DERIVED/Build/Products/Release-iphoneos"
FOUND_FW=0
for search_dir in "$MOD_PRODUCTS" "$MOD_PRODUCTS/PackageFrameworks"; do
  [[ -d "$search_dir" ]] || continue
  for item in "$search_dir"/*.framework; do
    [[ -e "$item" ]] || continue
    cp -R "$item" "$BUNDLE/Frameworks/"
    if [[ "$(basename "$item")" == "Iosmedia.framework" ]]; then
      FOUND_FW=1
    fi
  done
  for item in "$search_dir"/*.bundle; do
    [[ -e "$item" ]] || continue
    cp -R "$item" "$BUNDLE/"
  done
done
if [[ "$FOUND_FW" -ne 1 ]]; then
  echo "error: Iosmedia.framework was not produced by xcodebuild" >&2
  exit 1
fi

echo "==> Compiling AppIcon and LaunchBackground asset catalog"
CATALOG="$WORK/Assets.xcassets"
mkdir -p "$CATALOG/AppIcon.appiconset" "$CATALOG/LaunchBackground.colorset"
printf '{"info":{"author":"mygo","version":1}}\n' > "$CATALOG/Contents.json"

# 将带透明通道的 icon.png 铺底转为不透明 1024x1024 PNG，符合 iOS SpringBoard 图标规范。
cat > "$WORK/flatten_icon.go" <<'GOEOF'
package main

import (
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
)

func main() {
	in, err := os.Open(os.Args[1])
	if err != nil {
		panic(err)
	}
	defer in.Close()
	src, err := png.Decode(in)
	if err != nil {
		panic(err)
	}
	b := src.Bounds()
	dst := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(dst, dst.Bounds(), &image.Uniform{C: color.RGBA{R: 0x0E, G: 0x0F, B: 0x12, A: 0xFF}}, image.Point{}, draw.Src)
	draw.Draw(dst, dst.Bounds(), src, b.Min, draw.Over)
	out, err := os.Create(os.Args[2])
	if err != nil {
		panic(err)
	}
	if err := png.Encode(out, dst); err != nil {
		panic(err)
	}
	if err := out.Close(); err != nil {
		panic(err)
	}
}
GOEOF
go run "$WORK/flatten_icon.go" "$ROOT_DIR/resources/icon.png" "$CATALOG/AppIcon.appiconset/icon.png"
cat > "$CATALOG/AppIcon.appiconset/Contents.json" <<'JSONEOF'
{"images":[{"filename":"icon.png","idiom":"universal","platform":"ios","size":"1024x1024"}],"info":{"author":"mygo","version":1}}
JSONEOF

HEX="${LAUNCH_BG#\#}"
R_DEC=$((16#${HEX:0:2}))
G_DEC=$((16#${HEX:2:2}))
B_DEC=$((16#${HEX:4:2}))
R_NORM="$(awk -v v="$R_DEC" 'BEGIN { printf "%.3f", v / 255.0 }')"
G_NORM="$(awk -v v="$G_DEC" 'BEGIN { printf "%.3f", v / 255.0 }')"
B_NORM="$(awk -v v="$B_DEC" 'BEGIN { printf "%.3f", v / 255.0 }')"
cat > "$CATALOG/LaunchBackground.colorset/Contents.json" <<JSONEOF
{"colors":[{"idiom":"universal","color":{"color-space":"srgb","components":{"red":"${R_NORM}","green":"${G_NORM}","blue":"${B_NORM}","alpha":"1.000"}}}],"info":{"author":"mygo","version":1}}
JSONEOF

PARTIAL_PLIST="$WORK/assets-info.plist"
xcrun actool --compile "$BUNDLE" --platform iphoneos \
  --minimum-deployment-target "$MIN_IOS" \
  --target-device iphone --target-device ipad \
  --app-icon AppIcon \
  --output-partial-info-plist "$PARTIAL_PLIST" \
  --output-format human-readable-text \
  "$CATALOG" >/dev/null

echo "==> Writing Info.plist and PrivacyInfo.xcprivacy"
cat > "$BUNDLE/Info.plist" <<PLISTEOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>CADisableMinimumFrameDurationOnPhone</key>
	<true/>
	<key>CFBundleDevelopmentRegion</key>
	<string>zh_CN</string>
	<key>CFBundleDisplayName</key>
	<string>${NAME}</string>
	<key>CFBundleExecutable</key>
	<string>${EXE_NAME}</string>
	<key>CFBundleIdentifier</key>
	<string>${IDENTIFIER}</string>
	<key>CFBundleInfoDictionaryVersion</key>
	<string>6.0</string>
	<key>CFBundleName</key>
	<string>${NAME}</string>
	<key>CFBundlePackageType</key>
	<string>APPL</string>
	<key>CFBundleShortVersionString</key>
	<string>${VERSION}</string>
	<key>CFBundleSupportedPlatforms</key>
	<array>
		<string>iPhoneOS</string>
	</array>
	<key>CFBundleVersion</key>
	<string>${VERSION}</string>
	<key>DTCompiler</key>
	<string>com.apple.compilers.llvm.clang.1_0</string>
	<key>DTPlatformBuild</key>
	<string>${SDK_BUILD}</string>
	<key>DTPlatformName</key>
	<string>iphoneos</string>
	<key>DTPlatformVersion</key>
	<string>${SDK_VERSION}</string>
	<key>DTSDKBuild</key>
	<string>${SDK_BUILD}</string>
	<key>DTSDKName</key>
	<string>iphoneos${SDK_VERSION}</string>
	<key>DTXcode</key>
	<string>${DT_XCODE}</string>
	<key>DTXcodeBuild</key>
	<string>${XCODE_BUILD}</string>
	<key>ITSAppUsesNonExemptEncryption</key>
	<false/>
	<key>LSRequiresIPhoneOS</key>
	<true/>
	<key>MinimumOSVersion</key>
	<string>${MIN_IOS}</string>
	<key>NSAppTransportSecurity</key>
	<dict>
		<key>NSAllowsLocalNetworking</key>
		<true/>
	</dict>
	<key>UIApplicationSceneManifest</key>
	<dict>
		<key>UIApplicationSupportsMultipleScenes</key>
		<false/>
	</dict>
	<key>UIApplicationSupportsIndirectInputEvents</key>
	<true/>
	<key>UIBackgroundModes</key>
	<array>
		<string>audio</string>
	</array>
	<key>UIDeviceFamily</key>
	<array>
		<integer>1</integer>
		<integer>2</integer>
	</array>
	<key>UILaunchScreen</key>
	<dict>
		<key>UIColorName</key>
		<string>LaunchBackground</string>
	</dict>
	<key>UIRequiredDeviceCapabilities</key>
	<array>
		<string>arm64</string>
	</array>
	<key>UISupportedInterfaceOrientations</key>
	<array>
		<string>UIInterfaceOrientationPortrait</string>
		<string>UIInterfaceOrientationLandscapeLeft</string>
		<string>UIInterfaceOrientationLandscapeRight</string>
	</array>
	<key>UISupportedInterfaceOrientations~ipad</key>
	<array>
		<string>UIInterfaceOrientationPortrait</string>
		<string>UIInterfaceOrientationPortraitUpsideDown</string>
		<string>UIInterfaceOrientationLandscapeLeft</string>
		<string>UIInterfaceOrientationLandscapeRight</string>
	</array>
</dict>
</plist>
PLISTEOF

# 合并 actool 生成的图标键（CFBundleIcons / CFBundleIcons~ipad）。
if [[ -f "$PARTIAL_PLIST" ]]; then
  /usr/libexec/PlistBuddy -c "Merge $PARTIAL_PLIST" "$BUNDLE/Info.plist" >/dev/null
fi

cat > "$BUNDLE/PrivacyInfo.xcprivacy" <<'PRIVEOF'
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>NSPrivacyAccessedAPITypes</key>
	<array>
		<dict>
			<key>NSPrivacyAccessedAPIType</key>
			<string>NSPrivacyAccessedAPICategoryFileTimestamp</string>
			<key>NSPrivacyAccessedAPITypeReasons</key>
			<array>
				<string>C617.1</string>
			</array>
		</dict>
		<dict>
			<key>NSPrivacyAccessedAPIType</key>
			<string>NSPrivacyAccessedAPICategorySystemBootTime</string>
			<key>NSPrivacyAccessedAPITypeReasons</key>
			<array>
				<string>35F9.1</string>
			</array>
		</dict>
		<dict>
			<key>NSPrivacyAccessedAPIType</key>
			<string>NSPrivacyAccessedAPICategoryDiskSpace</string>
			<key>NSPrivacyAccessedAPITypeReasons</key>
			<array>
				<string>E174.1</string>
			</array>
		</dict>
		<dict>
			<key>NSPrivacyAccessedAPIType</key>
			<string>NSPrivacyAccessedAPICategoryUserDefaults</string>
			<key>NSPrivacyAccessedAPITypeReasons</key>
			<array>
				<string>CA92.1</string>
			</array>
		</dict>
	</array>
	<key>NSPrivacyCollectedDataTypes</key>
	<array/>
	<key>NSPrivacyTracking</key>
	<false/>
	<key>NSPrivacyTrackingDomains</key>
	<array/>
</dict>
</plist>
PRIVEOF

echo "==> Ad-hoc signing frameworks and app bundle (for sideloading / TrollStore)"
for fw in "$BUNDLE"/Frameworks/*.framework; do
  [[ -e "$fw" ]] || continue
  codesign --force --sign - "$fw"
done
codesign --force --sign - "$BUNDLE"

OUT_IPA="$OUT_DIR/${SLUG}-${VERSION}-ios-arm64-unsigned.ipa"
echo "==> Packing ${OUT_IPA}"
IPA_STAGE="$WORK/ipa"
mkdir -p "$IPA_STAGE/Payload"
ditto "$BUNDLE" "$IPA_STAGE/Payload/${NAME}.app"
rm -f "$OUT_IPA"
(cd "$IPA_STAGE" && ditto -c -k --sequesterRsrc --keepParent Payload "$OUT_IPA")

echo "==> Built unsigned iOS IPA: $OUT_IPA"
ls -lh "$OUT_IPA"
