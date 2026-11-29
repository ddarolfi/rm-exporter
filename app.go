package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"rm-exporter/backend"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// App struct
type App struct {
	ctx       context.Context
	rm_reader backend.RmReader
	tablet    *backend.Tablet
	selection backend.FileSelection

	rm_export      backend.RmExport
	export_options backend.RmExportOptions
}

//go:embed wails.json
var wailsJSON string

// NewApp creates a new App application struct
func NewApp() *App {
	return &App{}
}

// startup is called when the app starts. The context is saved
// so we can call the runtime methods
func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
}

// shutdown is called when the app closes; the SSH session is closed cleanly
// so a temporary usb0 address is removed again.
func (a *App) shutdown(ctx context.Context) {
	a.Disconnect()
}

func (a *App) GetAppVersion() string {
	m := make(map[string]interface{})
	err := json.Unmarshal([]byte(wailsJSON), &m)
	if err != nil {
		return "0.0.0"
	}
	return m["info"].(map[string]interface{})["productVersion"].(string)
}

// IsIpValid reports whether s is an IP address (USB mode).
func (a *App) IsIpValid(s string) bool {
	return backend.IsIpValid(s)
}

// IsHostValid reports whether s is a plausible hostname or IP address.
func (a *App) IsHostValid(s string) bool {
	return backend.IsHostValid(s)
}

/*
Connect opens the connection configured by the frontend (SSH by default, or
the USB web interface) and reads the document tree.
*/
func (a *App) Connect(config backend.ConnectionConfig) error {
	tablet, err := backend.Connect(config, func(format string, args ...any) {
		runtime.LogInfof(a.ctx, "[%v] "+format, append([]any{time.Now().UTC()}, args...)...)
	})
	if err != nil {
		return err
	}

	reader := backend.RmReader{}
	if err := reader.Read(tablet); err != nil {
		tablet.Close()
		return err
	}

	a.Disconnect()
	a.tablet = tablet
	a.rm_reader = reader
	a.selection = backend.NewFileSelection(reader.GetChildrenMap())
	return nil
}

// Disconnect closes the connection to the tablet, if any.
func (a *App) Disconnect() {
	if a.tablet == nil {
		return
	}
	if err := a.tablet.Close(); err != nil {
		runtime.LogWarningf(a.ctx, "closing the tablet connection: %v", err)
	}
	a.tablet = nil
}

// ConnectionInfo describes the live connection for the UI.
func (a *App) ConnectionInfo() map[string]string {
	info := map[string]string{"mode": "", "endpoint": ""}
	if a.tablet == nil {
		return info
	}
	info["mode"] = string(a.tablet.Mode())
	info["endpoint"] = a.tablet.BaseURL()
	return info
}

func (a *App) GetFolder(id backend.DocId) []backend.DocInfo {
	return a.rm_reader.GetFolder(id)
}

func (a *App) GetFolderSelection(id backend.DocId) []backend.SelectionInfo {
	return a.selection.GetFolderSelection(id)
}

func (a *App) GetItemSelection(id backend.DocId) backend.SelectionInfo {
	return a.selection.GetItemSelection(id)
}

func (a *App) OnItemSelect(id backend.DocId, selection bool) {
	a.selection.Select(id, selection)
}

func (a *App) GetCheckedFilesCount() int {
	return a.selection.GetCheckedFilesCount()
}

func (a *App) SetExportOptions(options backend.RmExportOptions) {
	a.export_options = options
}

func (a *App) GetExportOptions() backend.RmExportOptions {
	return a.export_options
}

func (a *App) InitExport() {
	a.rm_export = backend.InitExport(a.ctx, a.export_options, a.GetCheckedFiles(), a.tablet)
}

func (a *App) Export() {
	started := func(item backend.DocInfo) {
		runtime.LogInfof(a.ctx, "[%v] Started file id=%v", time.Now().UTC(), item.Id)
		runtime.EventsEmit(a.ctx, "started", item.Id)
	}

	finished := func(item backend.DocInfo) {
		runtime.LogInfof(a.ctx, "[%v] Finished file id=%v", time.Now().UTC(), item.Id)
		runtime.EventsEmit(a.ctx, "finished", item.Id)
	}

	failed := func(item backend.DocInfo, err error) {
		runtime.LogInfof(a.ctx, "[%v] Failed file id=%v, error: %v", time.Now().UTC(), item.Id, err)
		runtime.EventsEmit(a.ctx, "failed", item.Id, err.Error())
	}

	a.rm_export.Export(started, finished, failed)
}

/* Includes path for every checked file */
func (a *App) GetCheckedFiles() []backend.DocInfo {
	return a.rm_reader.GetCheckedFiles(&a.selection)
}

func (a *App) DirectoryDialog() string {
	dir, err := runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{})
	if err != nil {
		return ""
	}
	return dir
}

// KeyFileDialog lets the user pick an SSH private key.
func (a *App) KeyFileDialog() string {
	file, err := runtime.OpenFileDialog(a.ctx, runtime.OpenDialogOptions{
		Title: "Select an SSH private key",
	})
	if err != nil {
		return ""
	}
	return file
}
