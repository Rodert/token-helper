// token-helper entry point: Wails app bootstrap, single-instance and deeplink forwarding.
package main

import (
	"embed"
	"log"
	"os"
	"strings"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
)

//go:embed all:frontend/dist
var assets embed.FS

func main() {
	app := NewApp()
	for _, arg := range os.Args[1:] {
		if strings.HasPrefix(arg, "token-helper://") {
			app.pendingDeeplink = arg
		}
	}
	err := wails.Run(&options.App{
		Title:     "token-helper",
		Width:     1080,
		Height:    760,
		MinWidth:  860,
		MinHeight: 600,
		AssetServer: &assetserver.Options{
			Assets: assets,
		},
		BackgroundColour: &options.RGBA{R: 24, G: 24, B: 27, A: 1},
		OnStartup:        app.startup,
		OnBeforeClose:    app.beforeClose,
		Bind:             []interface{}{app},
		SingleInstanceLock: &options.SingleInstanceLock{
			UniqueId:               "com.token-helper.app",
			OnSecondInstanceLaunch: app.secondInstance,
		},
	})
	if err != nil {
		log.Fatal(err)
	}
}
