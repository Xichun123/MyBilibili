//go:build !android

package updater

func defaultAndroidInstaller() AndroidInstaller { return nil }
