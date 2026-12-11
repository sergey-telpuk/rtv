package tv

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// App identifies a TV application that can be launched remotely.
type App struct {
	// ID is the Samsung Tizen application ID.
	ID string
	// Name is a human-readable application name.
	Name string
	// DIAL is the DIAL application name used by the 2010–2015 Samsung drivers; empty when not launchable that way.
	DIAL string
}

// AppYouTube is the YouTube app on Samsung Tizen TVs.
var AppYouTube = App{ID: "111299001912", Name: "YouTube", DIAL: "YouTube"}

var appsBySlug = map[string]App{
	"youtube": AppYouTube,
}

// AppBySlug looks up a launchable app by its short name (e.g. "youtube").
func AppBySlug(slug string) (App, bool) {
	slug = strings.TrimSpace(slug)
	if name, ok := strings.CutPrefix(slug, "dial/"); ok {
		for _, c := range DIALCatalog {
			for _, n := range c.Names {
				if n == name {
					return App{Name: c.Label, DIAL: n}, true
				}
			}
		}
		return App{}, false
	}
	app, ok := appsBySlug[strings.ToLower(slug)]
	return app, ok
}

// ErrAppLaunchUnsupported is returned when the TV or app cannot be launched remotely.
var ErrAppLaunchUnsupported = errors.New("This TV can't open that app from the remote")

// LaunchOptions carries optional parameters for an app launch.
type LaunchOptions struct {
	// VideoID asks a video app (YouTube) to play this video right away.
	VideoID string
	// Title is a display hint for the video, used by emulated TVs.
	Title string
}

// AppLauncher is implemented by controllers that can launch TV apps.
type AppLauncher interface {
	LaunchApp(ctx context.Context, app App, opts LaunchOptions) error
}

// LaunchApp launches app on controllers that support it.
func LaunchApp(ctx context.Context, c Controller, app App, opts LaunchOptions) error {
	if opts.VideoID != "" && !ValidYouTubeID(opts.VideoID) {
		return fmt.Errorf("invalid video ID %q", opts.VideoID)
	}
	l, ok := c.(AppLauncher)
	if !ok {
		return ErrAppLaunchUnsupported
	}
	return l.LaunchApp(ctx, app, opts)
}

var youTubeIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{11}$`)

// ValidYouTubeID reports whether id looks like a YouTube video ID.
func ValidYouTubeID(id string) bool {
	return youTubeIDPattern.MatchString(id)
}

// deepLink returns the Tizen "metaTag" for the launch; YouTube expects "v=<videoID>".
func (o LaunchOptions) deepLink() string {
	if o.VideoID == "" {
		return ""
	}
	return "v=" + o.VideoID
}
