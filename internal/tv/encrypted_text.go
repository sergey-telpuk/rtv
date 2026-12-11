package tv

import (
	"context"
	"encoding/base64"
	"fmt"

	"github.com/sergey-telpuk/rtv/internal/tv/smartcrypto"
)

// Capabilities reports what a 2014–2015 H/J TV can do. Text is experimental: no open-source
// implementation of the encrypted channel documents a text API, so the RemoteControl plugin call
// used here is a guess modelled on the Tizen SendInputString. These TVs cannot be powered on
// over the network, so Power only turns them off.
func (s *SamsungEncryptedController) Capabilities() Capabilities {
	return Capabilities{Text: TextExperimental, PowerOffOnly: true}
}

// SendText tries to type text into the TV's focused input field over the encrypted channel.
func (s *SamsungEncryptedController) SendText(ctx context.Context, text string, commit bool) error {
	if !ValidText(text) {
		return fmt.Errorf("text must be at most %d characters", MaxTextRunes)
	}
	b64 := base64.StdEncoding.EncodeToString([]byte(text))

	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.connectSocketLocked(ctx); err != nil {
		return err
	}
	apis := []struct{ api, data string }{{"SendInputString", b64}}
	if commit {
		apis = append(apis, struct{ api, data string }{"SendInputEnd", ""})
	}
	for _, c := range apis {
		frame, err := smartcrypto.FormatCommand(s.ctxKey, s.sessionID, smartcrypto.TextCommandJSON(s.cfg.AppID, c.api, c.data))
		if err != nil {
			return fmt.Errorf("encrypt text command: %w", err)
		}
		if err := s.writeText(ctx, s.conn, frame); err != nil {
			s.closeConnLocked()
			if connErr := s.connectSocketLocked(ctx); connErr != nil {
				return connErr
			}
			if retryErr := s.writeText(ctx, s.conn, frame); retryErr != nil {
				s.closeConnLocked()
				return fmt.Errorf("send encrypted text: %w", retryErr)
			}
		}
	}
	return nil
}
