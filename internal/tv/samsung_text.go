package tv

import (
	"context"
	"encoding/base64"
	"fmt"
)

// Capabilities reports what a Tizen TV can do. Power can switch the TV on again (Wake-on-LAN or
// KEY_POWER on a TV in standby).
func (s *SamsungController) Capabilities() Capabilities {
	return Capabilities{Text: TextSupported}
}

// tizenKeyCode maps logical keys that Tizen names differently: the apps bar opens on KEY_HOME.
func tizenKeyCode(key Key) string {
	if key == KeyContents {
		return string(KeyHome)
	}
	return string(key)
}

type samsungTextParams struct {
	Cmd          string `json:"Cmd,omitempty"`
	DataOfCmd    string `json:"DataOfCmd,omitempty"`
	TypeOfRemote string `json:"TypeOfRemote"`
}

type samsungTextCommand struct {
	Method string            `json:"method"`
	Params samsungTextParams `json:"params"`
}

// SendText types text into the TV's focused input field with ms.remote.control SendInputString
// (base64 UTF-8 text); commit then sends SendInputEnd to apply it.
func (s *SamsungController) SendText(ctx context.Context, text string, commit bool) error {
	if !ValidText(text) {
		return fmt.Errorf("text must be at most %d characters", MaxTextRunes)
	}
	cmds := []samsungTextCommand{{
		Method: "ms.remote.control",
		Params: samsungTextParams{
			Cmd:          base64.StdEncoding.EncodeToString([]byte(text)),
			DataOfCmd:    "base64",
			TypeOfRemote: "SendInputString",
		},
	}}
	if commit {
		cmds = append(cmds, samsungTextCommand{
			Method: "ms.remote.control",
			Params: samsungTextParams{TypeOfRemote: "SendInputEnd"},
		})
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.connectLocked(ctx); err != nil {
		return err
	}
	for _, cmd := range cmds {
		if err := s.writeJSONLocked(ctx, cmd); err != nil {
			s.closeConnLocked()
			if connErr := s.connectLocked(ctx); connErr != nil {
				return connErr
			}
			if retryErr := s.writeJSONLocked(ctx, cmd); retryErr != nil {
				s.closeConnLocked()
				return fmt.Errorf("send text: %w", retryErr)
			}
		}
	}
	return nil
}
