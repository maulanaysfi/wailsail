package main

import (
	"embed"
	"log"
	"log/slog"
	"path/filepath"
	"strings"

	"github.com/wailsapp/wails/v3/pkg/application"

	"wailsail/internal/exec"
	"wailsail/internal/kube"
	"wailsail/internal/logs"
	"wailsail/internal/portforward"
	"wailsail/internal/settings"
)

//go:embed all:frontend/dist
var assets embed.FS

//go:embed icon.png
var appIcon []byte

//go:embed scripts/version
var appVersion string

func main() {
	// Services are constructed before the app exists, so the emitter looks
	// the running app up lazily.
	emit := func(name string, data any) {
		if app := application.Get(); app != nil {
			app.Event.Emit(name, data)
		}
	}

	settingsPath, err := settings.DefaultPath()
	if err != nil {
		log.Fatal(err)
	}

	var appLogger *slog.Logger
	if logCloser, logWriter, logPath, lerr := settings.OpenAppLog(settingsPath); lerr != nil {
		log.Printf("app log: %v", lerr)
	} else {
		defer logCloser.Close()
		appLogger = slog.New(slog.NewTextHandler(logWriter, nil))
		log.Printf("wailsail %s started (log: %s)", strings.TrimSpace(appVersion), logPath)
	}

	settingsSvc := settings.NewServiceWithVersion(settingsPath, appVersion)
	mgr := kube.NewManager()
	if st, err := settingsSvc.Get(); err != nil {
		log.Printf("settings: %v", err)
	} else {
		mgr.SetKubeconfigPaths(st.KubeconfigPaths)
	}

	app := application.New(application.Options{
		Name:        "wailsail",
		Description: "An original Kubernetes desktop client written in Go with Wails v3",
		Icon:        appIcon,
		Logger:      appLogger,
		Windows: application.WindowsOptions{
			WebviewUserDataPath: filepath.Dir(settingsPath),
		},
		Services: []application.Service{
			application.NewService(kube.NewService(mgr, emit)),
			application.NewService(logs.NewService(mgr, emit)),
			application.NewService(exec.NewService(mgr, emit)),
			application.NewService(portforward.NewService(mgr, emit)),
			application.NewService(settingsSvc),
		},
		Assets: application.AssetOptions{
			Handler: application.AssetFileServerFS(assets),
		},
		Mac: application.MacOptions{
			ApplicationShouldTerminateAfterLastWindowClosed: true,
		},
	})

	app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:            "wailsail",
		Width:            1360,
		Height:           860,
		MinWidth:         900,
		MinHeight:        560,
		BackgroundColour: application.NewRGB(20, 22, 28),
		URL:              "/",
	})

	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}
