package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/sergey-telpuk/rtv/internal/bot"
	"github.com/sergey-telpuk/rtv/internal/config"
	"github.com/sergey-telpuk/rtv/internal/hostcompat"
	"github.com/sergey-telpuk/rtv/internal/lan"
	"github.com/sergey-telpuk/rtv/internal/telegram"
	"github.com/sergey-telpuk/rtv/internal/tv"
	"github.com/sergey-telpuk/rtv/internal/webapi"
	"github.com/sergey-telpuk/rtv/internal/youtube"
)

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{
		Level: slog.LevelInfo,
	}))

	hostcompat.Configure(logger)

	cfg, err := config.LoadFromEnv()
	if err != nil {
		logger.Error("invalid configuration", "error", err)
		os.Exit(1)
	}

	rawController, err := newController(cfg)
	if err != nil {
		logger.Error("failed to initialize TV controller", "error", err)
		os.Exit(1)
	}
	controller := tv.NewObservableController(rawController)
	defer func() {
		if closeErr := controller.Close(); closeErr != nil {
			logger.Error("failed to close TV controller", "error", closeErr)
		}
	}()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	if cfg.WebDevMode {
		logger.Warn("WEB_DEV_MODE is enabled: anyone who can reach the web UI port can control the TV")
	}

	ytClient := youtube.NewClient(cfg.YouTubeAPIKey)
	if ytClient.UsesAPIKey() {
		logger.Info("youtube search uses the YouTube Data API (YOUTUBE_API_KEY)")
	}

	tgClient := telegram.NewClient(cfg.TelegramToken)
	if cfg.TelegramAPIURL != "" {
		tgClient = tgClient.WithBaseURL(cfg.TelegramAPIURL)
	}
	tgBot := bot.New(tgClient, controller, cfg.AllowedUserIDs, logger).
		WithWebAppURL(cfg.WebAppLaunchURL()).
		WithYouTube(ytClient)
	if cfg.WebLinkEnabled {
		tgBot = tgBot.WithWebLink(func(userID int64) (string, error) {
			base, err := webRemoteBaseURL(cfg)
			if err != nil {
				return "", err
			}
			return base + "/#k=" + webapi.NewLinkToken(cfg.TelegramToken, userID, time.Now().Add(webapi.LinkTokenTTL)), nil
		})
		if base, err := webRemoteBaseURL(cfg); err == nil {
			logger.Info("web remote available on the home network", "url", base+"/", "hint", "send /web to the bot for a personal link")
		}
	}

	webServer := webapi.New(webapi.Config{
		Addr:         fmt.Sprintf(":%d", cfg.WebPort),
		BotToken:     cfg.TelegramToken,
		AllowedUsers: cfg.AllowedUserIDs,
		DevMode:      cfg.WebDevMode,
		CORSOrigins:  cfg.WebCORSOrigins,
		YouTube:      ytClient,
	}, controller, logger)

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	errCh := make(chan error, 2)
	go func() { errCh <- fmt.Errorf("bot: %w", tgBot.Run(runCtx)) }()
	go func() { errCh <- fmt.Errorf("web UI: %w", webServer.Run(runCtx)) }()

	exitCode := 0
	for i := 0; i < 2; i++ {
		if err := <-errCh; err != nil && !errors.Is(err, context.Canceled) {
			logger.Error("component stopped with error", "error", err)
			exitCode = 1
		}
		cancel()
	}

	if exitCode != 0 {
		_ = controller.Close()
		os.Exit(exitCode)
	}
	logger.Info("rtv stopped gracefully")
}

// webRemoteBaseURL is WEB_URL, or http://<this device's LAN IP>:<WEB_PORT>. The address is looked up
// for every link because phones get new DHCP leases.
func webRemoteBaseURL(cfg *config.Config) (string, error) {
	if cfg.WebURL != "" {
		return cfg.WebURL, nil
	}
	target := ""
	if cfg.TVIP != "" {
		target = net.JoinHostPort(cfg.TVIP, "8001")
	}
	ip, err := lan.Address(target)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("http://%s:%d", ip, cfg.WebPort), nil
}

func newController(cfg *config.Config) (tv.Controller, error) {
	switch cfg.TVDriver {
	case config.DriverSamsung:
		return tv.NewSamsungController(tv.SamsungConfig{
			Host:      cfg.TVIP,
			Port:      cfg.TVPort,
			UseTLS:    cfg.TVUseTLS,
			AppName:   cfg.TVAppName,
			Token:     cfg.TVToken,
			TokenFile: cfg.TVTokenFile,
			MAC:       cfg.TVMAC,
		})
	case config.DriverSamsungLegacy:
		return tv.NewSamsungLegacyController(tv.SamsungLegacyConfig{
			Host:    cfg.TVIP,
			Port:    cfg.TVPort,
			AppName: cfg.TVAppName,
			MAC:     cfg.TVMAC,
		})
	case config.DriverMock:
		return tv.NewMockController(), nil
	default:
		return nil, fmt.Errorf("unknown TV driver: %s", cfg.TVDriver)
	}
}
