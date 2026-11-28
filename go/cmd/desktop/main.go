//go:build desktop

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"sync"

	nativeview "github.com/GroupMerhab/nativeView/bindings/go"

	"facebook-auto/internal/config"
	"facebook-auto/internal/db"
	"facebook-auto/internal/gui"
)

func main() {
	runtime.LockOSThread()
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "facebook-auto desktop:", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if err := cfg.EnsureDirs(); err != nil {
		return err
	}
	store, err := db.Open(cfg.DBPath)
	if err != nil {
		return err
	}
	defer store.Close()
	srv := gui.New(cfg, store)
	if err := srv.Start(); err != nil {
		return err
	}
	defer srv.Close(context.Background())

	app, err := nativeview.NewApp()
	if err != nil {
		return err
	}
	defer app.Destroy()
	win, err := app.CreateWindow(nativeview.WindowConfig{Title: "Facebook Auto", Width: 1280, Height: 860, MinWidth: 900, MinHeight: 600, Resizable: true})
	if err != nil {
		return err
	}
	var loadOnce sync.Once
	var openExternal = func(raw string) {
		var url string
		if err := json.Unmarshal([]byte(raw), &url); err != nil {
			url = raw
		}
		if url == "" {
			return
		}
		_ = exec.Command("open", url).Start()
	}
	win.OnMessage(func(_ *nativeview.Window, event, payload string) {
		if event == "openExternal" {
			openExternal(payload)
		}
	})
	win.OnReady(func(w *nativeview.Window) {
		loadOnce.Do(func() {
			w.LoadURL(srv.Addr)
			w.EvalJS(`window.facebookAuto=window.facebookAuto||{};window.facebookAuto.openExternal=(u)=>{try{if(window.nvSend){window.nvSend('openExternal',JSON.stringify(String(u)));return;} }catch(e){} };`)
		})
	})
	win.OnClose(func(_ *nativeview.Window) { app.Quit() })
	win.Show()
	app.Run()
	return nil
}
