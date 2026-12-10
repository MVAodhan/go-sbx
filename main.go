package main

import (
	"embed"
	"log"

	"github.com/wailsapp/wails/v3/pkg/application"

	"go-sbx/internal/sbx"
	"go-sbx/internal/store"
)

// Wails uses Go's `embed` package to embed the frontend files into the binary.
// Any files in the frontend/dist folder will be embedded into the binary and
// made available to the frontend.
// See https://pkg.go.dev/embed for more information.

//go:embed all:frontend/dist
var assets embed.FS

func main() {
	dbPath, err := store.DefaultPath()
	if err != nil {
		log.Fatalf("go-sbx: cannot resolve database path: %v", err)
	}
	st, err := store.New(dbPath)
	if err != nil {
		log.Fatalf("go-sbx: cannot open database %s: %v", dbPath, err)
	}
	defer st.Close()

	sandboxSvc := NewSandboxService(st, &sbx.Runner{})
	if info := sandboxSvc.StartDirInfo(); info.Note != "" {
		log.Print(info.Note)
	}

	app := application.New(application.Options{
		Name:        "go-sbx",
		Description: "Orchestrate local Docker Sandboxes",
		Services: []application.Service{
			application.NewService(sandboxSvc),
		},
		Assets: application.AssetOptions{
			Handler: application.AssetFileServerFS(assets),
		},
		Mac: application.MacOptions{
			ApplicationShouldTerminateAfterLastWindowClosed: true,
		},
	})
	sandboxSvc.bind(app)

	app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:  "go-sbx",
		Width:  1100,
		Height: 720,
		Mac: application.MacWindow{
			InvisibleTitleBarHeight: 50,
			Backdrop:                application.MacBackdropTranslucent,
			TitleBar:                application.MacTitleBarHiddenInset,
		},
		BackgroundColour: application.NewRGB(6, 7, 15),
		URL:              "/",
	})

	// Background polling keeps the merged view fresh; changes are pushed to
	// the frontend via the "sandboxes:changed" event. The frontend bootstraps
	// with an explicit Dashboard() call on mount.
	sandboxSvc.startReconcileLoop()

	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}
