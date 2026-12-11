package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"github.com/sergey-telpuk/rtv/internal/bot"
	"github.com/sergey-telpuk/rtv/internal/config"
	"github.com/sergey-telpuk/rtv/internal/telegram"
	"github.com/sergey-telpuk/rtv/internal/tv"
)

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{
		Level: slog.LevelInfo,
	}))

	cfg, err := config.LoadFromEnv()
	if err != nil {
		logger.Error("invalid configuration", "error", err)
		os.Exit(1)
	}

	controller, err := newController(cfg)
	if err != nil {
		logger.Error("failed to initialize TV controller", "error", err)
		os.Exit(1)
	}
	defer func() {
		if closeErr := controller.Close(); closeErr != nil {
			logger.Error("failed to close TV controller", "error", closeErr)
		}
	}()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	tgClient := telegram.NewClient(cfg.TelegramToken)
	tgBot := bot.New(tgClient, controller, cfg.AllowedUserIDs, logger)

	if err := tgBot.Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
		logger.Error("bot stopped with error", "error", err)
		os.Exit(1)
	}

	logger.Info("bot stopped gracefully")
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
