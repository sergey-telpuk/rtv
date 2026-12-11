package tv

import "errors"

// ErrPowerOnUnavailable explains why Power cannot wake a pre-Tizen Samsung TV.
var ErrPowerOnUnavailable = errors.New("This TV can't be turned on over the network. The TV looks switched off: use its own remote to turn it on")

// OrsayKeyCode maps a logical remote key to the key name 2010–2015 Samsung TVs (legacy port 55000
// and the encrypted 8000 channel) understand; other keys keep their standard KEY_* name.
func OrsayKeyCode(key Key) string {
	switch key {
	case KeyPower:
		// These TVs cannot be powered on over the network; KEY_POWEROFF switches them off reliably.
		return "KEY_POWEROFF"
	case KeyHome:
		// H-series TVs open Smart Hub on KEY_CONTENTS.
		return "KEY_CONTENTS"
	default:
		return string(key)
	}
}

// orsayConnectError turns a failed connection into a plain message when the user pressed Power on a
// TV that is off: the key cannot reach it and the TV cannot be woken without Wake-on-LAN.
func orsayConnectError(key Key, err error) error {
	if key != KeyPower || errors.Is(err, ErrPINRequired) || errors.Is(err, ErrSessionExpired) {
		return err
	}
	return ErrPowerOnUnavailable
}
