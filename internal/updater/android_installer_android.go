//go:build android

package updater

import (
	"io"

	"mybilibili/internal/androidmedia"
)

type nativeAndroidInstaller struct {
	inner androidmedia.AppUpdater
}

func defaultAndroidInstaller() AndroidInstaller {
	u, err := androidmedia.NewAppUpdater()
	if err != nil || u == nil {
		return nil
	}
	return &nativeAndroidInstaller{inner: u}
}

func (n *nativeAndroidInstaller) SourceAPKPath() string {
	return n.inner.SourceAPKPath()
}

func (n *nativeAndroidInstaller) CanRequestPackageInstalls() bool {
	return n.inner.CanRequestPackageInstalls()
}

func (n *nativeAndroidInstaller) OpenInstallPermissionSettings() error {
	return n.inner.OpenInstallPermissionSettings()
}

func (n *nativeAndroidInstaller) InstallAPK(apkPath string) error {
	return n.inner.InstallAPK(apkPath)
}

func (n *nativeAndroidInstaller) OnInstallEvent(cb func(event AndroidInstallEvent)) io.Closer {
	if cb == nil {
		return nil
	}
	return n.inner.OnInstallEvent(func(ev androidmedia.InstallEvent) {
		cb(AndroidInstallEvent{
			Status:  ev.Status,
			Message: ev.Message,
		})
	})
}
