package tv

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"time"
)

// legacyTextFrame is the datagram type of a text packet; key packets use 0x00.
const legacyTextFrame = 0x01

// buildLegacyTextPacket frames text for the port 55000 remote channel:
//
//	0x01 | len(app) LE16 | app | len(payload) LE16 | 0x01 0x00 | len(b64) LE16 | b64(UTF-8 text)
//
// as sent by the SamyGO remote CLI (eText) and the FHEM SamsungAV "0_text_line" command.
func buildLegacyTextPacket(text string) []byte {
	var payload bytes.Buffer
	payload.Write([]byte{0x01, 0x00})
	writeLengthPrefixed(&payload, base64.StdEncoding.EncodeToString([]byte(text)))

	var frame bytes.Buffer
	frame.WriteByte(legacyTextFrame)
	writeLengthPrefixed(&frame, defaultLegacyKeyApp)
	_ = binary.Write(&frame, binary.LittleEndian, uint16(payload.Len()))
	frame.Write(payload.Bytes())
	return frame.Bytes()
}

// Capabilities reports what a port 55000 TV can do. These 2010–2015 TVs cannot be powered on over
// the network, so Power only turns them off.
func (l *SamsungLegacyController) Capabilities() Capabilities {
	return Capabilities{Text: TextSupported, PowerOffOnly: true}
}

// SendText types text into the TV's focused input field (for example a YouTube search box).
// The TV sends no reply to a text packet.
func (l *SamsungLegacyController) SendText(ctx context.Context, text string, commit bool) error {
	if !ValidText(text) {
		return fmt.Errorf("text must be at most %d characters", MaxTextRunes)
	}
	packet := buildLegacyTextPacket(text)

	l.mu.Lock()
	defer l.mu.Unlock()

	if err := l.ensureConnLocked(ctx); err != nil {
		return err
	}
	if err := l.writePacketLocked(ctx, packet); err != nil {
		l.closeConnLocked()
		if connErr := l.ensureConnLocked(ctx); connErr != nil {
			return connErr
		}
		if retryErr := l.writePacketLocked(ctx, packet); retryErr != nil {
			l.closeConnLocked()
			return fmt.Errorf("write legacy text packet: %w", retryErr)
		}
	}
	return nil
}

func (l *SamsungLegacyController) writePacketLocked(ctx context.Context, packet []byte) error {
	deadline := time.Now().Add(l.cfg.Timeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	_ = l.conn.SetWriteDeadline(deadline)
	defer func() { _ = l.conn.SetWriteDeadline(time.Time{}) }()
	_, err := l.conn.Write(packet)
	return err
}
