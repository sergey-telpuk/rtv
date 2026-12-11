package tv

import (
	"context"
	"errors"
	"strings"
)

// ErrTextUnsupported is returned when the selected TV cannot receive typed text from the phone.
var ErrTextUnsupported = errors.New("This TV doesn't accept text from the phone")

// MaxTextRunes caps one text packet; TV search boxes are short.
const MaxTextRunes = 500

// TextSupport tells the UI how far typed text can be trusted to reach the TV.
type TextSupport string

const (
	// TextSupported is a documented protocol feature (open-source implementations send it).
	TextSupported TextSupport = "supported"
	// TextExperimental is sent on a best-effort basis: no public reference describes it for this TV.
	TextExperimental TextSupport = "experimental"
	// TextUnsupported means the driver has no way to deliver text.
	TextUnsupported TextSupport = "unsupported"
)

// Capabilities describes what the selected TV driver can do beyond plain key presses.
type Capabilities struct {
	Text TextSupport `json:"text"`
	// PowerOffOnly is set for TVs that cannot be switched on over the network, so Power can only turn them off.
	PowerOffOnly bool `json:"powerOffOnly"`
}

// TextSender is implemented by drivers that can type into the TV's focused text field.
// commit finishes the entry (Tizen SendInputEnd); drivers without such a step ignore it.
type TextSender interface {
	SendText(ctx context.Context, text string, commit bool) error
}

// CapabilityReporter is implemented by drivers and wrappers that know their Capabilities.
type CapabilityReporter interface {
	Capabilities() Capabilities
}

// SendText types text into the TV's focused input field when the driver supports it.
func SendText(ctx context.Context, c Controller, text string, commit bool) error {
	ts, ok := c.(TextSender)
	if !ok {
		return ErrTextUnsupported
	}
	return ts.SendText(ctx, text, commit)
}

// CapabilitiesOf returns the capabilities reported by c, or none when it reports nothing.
func CapabilitiesOf(c Controller) Capabilities {
	if r, ok := c.(CapabilityReporter); ok {
		return r.Capabilities()
	}
	return Capabilities{Text: TextUnsupported}
}

// ValidText reports whether text is acceptable for SendText.
func ValidText(text string) bool {
	return len([]rune(text)) <= MaxTextRunes && !strings.ContainsRune(text, 0)
}
