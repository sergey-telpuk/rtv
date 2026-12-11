package tv

import "context"

// Key represents a remote control key code supported by Samsung TVs.
type Key string

const (
	KeyPower   Key = "KEY_POWER"
	KeyVolUp   Key = "KEY_VOLUP"
	KeyVolDown Key = "KEY_VOLDOWN"
	KeyMute    Key = "KEY_MUTE"
	KeyChUp    Key = "KEY_CHUP"
	KeyChDown  Key = "KEY_CHDOWN"
	KeySource  Key = "KEY_SOURCE"
	KeyUp      Key = "KEY_UP"
	KeyDown    Key = "KEY_DOWN"
	KeyLeft    Key = "KEY_LEFT"
	KeyRight   Key = "KEY_RIGHT"
	KeyEnter   Key = "KEY_ENTER"
	KeyReturn  Key = "KEY_RETURN"
	KeyHome    Key = "KEY_HOME"
	KeyMenu    Key = "KEY_MENU"
)

var keyLabels = map[Key]string{
	KeyPower:   "Power",
	KeyVolUp:   "Volume +",
	KeyVolDown: "Volume -",
	KeyMute:    "Mute",
	KeyChUp:    "Channel +",
	KeyChDown:  "Channel -",
	KeySource:  "Source",
	KeyUp:      "Up",
	KeyDown:    "Down",
	KeyLeft:    "Left",
	KeyRight:   "Right",
	KeyEnter:   "OK",
	KeyReturn:  "Back",
	KeyHome:    "Home",
	KeyMenu:    "Menu",
}

// ValidKey reports whether k is a supported remote control key.
func ValidKey(k Key) bool {
	_, ok := keyLabels[k]
	return ok
}

// KeyLabel returns a human-readable label for the key.
func KeyLabel(k Key) string {
	if label, ok := keyLabels[k]; ok {
		return label
	}
	return string(k)
}

// Controller abstracts sending remote control commands to a TV.
type Controller interface {
	SendKey(ctx context.Context, key Key) error
	Name() string
	Close() error
}
