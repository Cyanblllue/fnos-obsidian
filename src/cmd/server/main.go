package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"fnos-obsidian/internal/config"
	"fnos-obsidian/internal/server"
)

func main() {
	var (
		port        = flag.String("port", "3080", "HTTP listen port")
		host        = flag.String("host", "0.0.0.0", "HTTP listen host")
		dataDir     = flag.String("data-dir", "", "App config/state directory (defaults to TRIM_PKGVAR or ./var)")
		appRoot     = flag.String("app-root", "", "fnOS app root directory (/var/apps/obsidian)")
		initPwdEnv  = flag.Bool("init-password-from-env", false, "Initialize password from OBSIDIAN_INIT_PASSWORD env var and exit")
		onlyIfUnset = flag.Bool("only-if-unset", false, "With --init-password-from-env, skip if password already exists")
	)
	flag.Parse()

	resolvedDataDir := *dataDir
	if resolvedDataDir == "" {
		resolvedDataDir = os.Getenv("TRIM_PKGVAR")
	}
	if resolvedDataDir == "" {
		resolvedDataDir = "./var"
	}

	resolvedAppRoot := *appRoot
	if resolvedAppRoot == "" {
		resolvedAppRoot = "/var/apps/obsidian"
	}

	store, err := config.LoadStore(resolvedDataDir)
	if err != nil {
		log.Fatalf("load config store failed: %v", err)
	}

	if *initPwdEnv {
		if *onlyIfUnset && store.HasPassword() {
			fmt.Println("password already configured, keeping existing password")
			return
		}
		pwd := os.Getenv("OBSIDIAN_INIT_PASSWORD")
		if pwd == "" {
			log.Fatalf("OBSIDIAN_INIT_PASSWORD is empty")
		}
		if err := store.SetPassword(pwd); err != nil {
			log.Fatalf("set password failed: %v", err)
		}
		fmt.Println("password updated successfully")
		return
	}

	// Also pick up initial password on startup if none set yet and env provided
	if !store.HasPassword() {
		if envPwd := os.Getenv("OBSIDIAN_INIT_PASSWORD"); len(envPwd) >= 4 {
			_ = store.SetPassword(envPwd)
		}
	}

	// Persist active port so index.cgi always knows which local port to forward to
	_ = os.WriteFile(filepath.Join(resolvedDataDir, "port.txt"), []byte(*port), 0644)

	srvHandler, err := server.New(store, resolvedAppRoot)
	if err != nil {
		log.Fatalf("init server failed: %v", err)
	}

	addr := fmt.Sprintf("%s:%s", *host, *port)
	httpSrv := &http.Server{
		Addr:              addr,
		Handler:           srvHandler,
		ReadHeaderTimeout: 15 * time.Second,
		ReadTimeout:       120 * time.Second,
		WriteTimeout:      120 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	go func() {
		log.Printf("fnos-obsidian listening on http://%s (data-dir=%s)", addr, resolvedDataDir)
		if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("http listen failed: %v", err)
		}
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	<-sigCh

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(ctx)
}
