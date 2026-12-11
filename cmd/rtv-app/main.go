// Command rtv-app is the backend of the Android remote app: it serves the remote UI on
// 127.0.0.1 and controls the TV chosen in the app. The app runs it from its native library
// directory and opens the URL printed on the "RTV_READY" line in a WebView.
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"github.com/sergey-telpuk/rtv/internal/hostcompat"
	"github.com/sergey-telpuk/rtv/internal/remoteapp"
	"github.com/sergey-telpuk/rtv/internal/tv"
	"github.com/sergey-telpuk/rtv/internal/webapi"
	"github.com/sergey-telpuk/rtv/internal/youtube"
)

const appUserID = 1

func main() {
	var (
		dataDir    = flag.String("data", os.Getenv("RTV_DATA_DIR"), "directory for the chosen TV and its pairing token")
		addr       = flag.String("addr", "127.0.0.1:0", "listen address")
		parentPipe = flag.Bool("parent-pipe", false, "exit when stdin is closed (the app process died)")
	)
	flag.Parse()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	hostcompat.Configure(logger)

	if *dataDir == "" {
		home, _ := os.UserHomeDir()
		*dataDir = filepath.Join(home, ".rtv-app")
	}

	controller := tv.NewSwitchableController()
	manager, err := remoteapp.New(*dataDir, controller)
	if err != nil {
		logger.Error("cannot load saved TV", "error", err)
		os.Exit(1)
	}
	observable := tv.NewObservableController(controller)
	defer func() { _ = observable.Close() }()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if *parentPipe {
		var cancel context.CancelFunc
		ctx, cancel = context.WithCancel(ctx)
		go func() {
			_, _ = io.Copy(io.Discard, os.Stdin)
			logger.Info("app closed, stopping")
			cancel()
		}()
	}

	// A fresh secret per start: only the WebView that got the printed URL can use the API, not
	// other apps on the phone that can reach 127.0.0.1.
	secretBytes := make([]byte, 32)
	if _, err := rand.Read(secretBytes); err != nil {
		logger.Error("cannot generate secret", "error", err)
		os.Exit(1)
	}
	secret := hex.EncodeToString(secretBytes)

	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		logger.Error("cannot listen", "addr", *addr, "error", err)
		os.Exit(1)
	}

	server := webapi.New(webapi.Config{
		BotToken:     secret,
		AllowedUsers: map[int64]struct{}{appUserID: {}},
		YouTube:      youtube.NewClient(os.Getenv("YOUTUBE_API_KEY")),
		Setup:        manager,

		DataDir:            *dataDir,
		DebugTimerScale:    os.Getenv("RTV_TIMER_SCALE"),
		DebugUsageInterval: usageInterval(),
	}, observable, logger)

	if cur := manager.Current(); cur.Configured {
		logger.Info("saved TV", "ip", cur.Device.IP, "name", cur.Device.Name, "paired", cur.Paired)
	}
	token := webapi.NewLinkToken(secret, appUserID, time.Now().Add(10*365*24*time.Hour))
	fmt.Printf("RTV_READY http://%s/#k=%s\n", ln.Addr().String(), token)

	if err := server.Serve(ctx, ln); err != nil && ctx.Err() == nil {
		logger.Error("server stopped", "error", err)
		os.Exit(1)
	}
}

// usageInterval lets verification shorten the viewing-time check interval (RTV_USAGE_INTERVAL_MS).
func usageInterval() time.Duration {
	ms, err := strconv.Atoi(os.Getenv("RTV_USAGE_INTERVAL_MS"))
	if err != nil || ms <= 0 {
		return 0
	}
	return time.Duration(ms) * time.Millisecond
}
