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
	KeyPlay    Key = "KEY_PLAY"
	KeyPause   Key = "KEY_PAUSE"
	KeyRewind  Key = "KEY_REWIND"
	KeyFF      Key = "KEY_FF"
	KeyExit    Key = "KEY_EXIT"
	KeyPMode   Key = "KEY_PMODE"
	KeySMode   Key = "KEY_SMODE"
	KeyInfo    Key = "KEY_INFO"
	Key0       Key = "KEY_0"
	Key1       Key = "KEY_1"
	Key2       Key = "KEY_2"
	Key3       Key = "KEY_3"
	Key4       Key = "KEY_4"
	Key5       Key = "KEY_5"
	Key6       Key = "KEY_6"
	Key7       Key = "KEY_7"
	Key8       Key = "KEY_8"
	Key9       Key = "KEY_9"
)

// KeyContents opens the apps bar (Smart Hub) on 2010–2015 TVs; Tizen TVs receive KEY_HOME for it.
const KeyContents Key = "KEY_CONTENTS"

// Alternative Smart Hub keys: the TV gives no feedback, so the user picks the one that works.
const (
	KeySmartHub Key = "KEY_SMARTHUB"
	KeyWLink    Key = "KEY_W_LINK"
)

// DigitValue returns the numeric value of a number pad key.
func DigitValue(k Key) (int, bool) {
	s := string(k)
	if len(s) == len("KEY_0") && s[:4] == "KEY_" && s[4] >= '0' && s[4] <= '9' {
		return int(s[4] - '0'), true
	}
	return 0, false
}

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
	KeyPlay:    "Play",
	KeyPause:   "Pause",
	KeyRewind:  "Rewind",
	KeyFF:      "Fast-forward",
	KeyExit:    "Exit",
	KeyPMode:   "Picture mode",
	KeySMode:   "Sound mode",
	KeyInfo:    "Info",
	Key0:       "0",
	Key1:       "1",
	Key2:       "2",
	Key3:       "3",
	Key4:       "4",
	Key5:       "5",
	Key6:       "6",
	Key7:       "7",
	Key8:       "8",
	Key9:       "9",

	KeyContents: "Smart Hub",
	KeySmartHub: "Smart Hub",
	KeyWLink:    "Smart Hub",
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
