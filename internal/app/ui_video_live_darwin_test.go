//go:build darwin

package app

import (
	"os"
	"testing"

	"github.com/egoist/mygo"
)

func TestMain(m *testing.M) {
	if os.Getenv("MYBILI_LIVE") != "1" {
		os.Exit(m.Run())
	}
	code := 1
	mygo.App.WhenReady(func() {
		go func() {
			code = m.Run()
			mygo.App.Quit()
		}()
	})
	_ = mygo.App.Run()
	os.Exit(code)
}
