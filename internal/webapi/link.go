package webapi

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// LinkTokenTTL is how long a web remote link sent by the bot's /web command stays valid.
const LinkTokenTTL = 30 * 24 * time.Hour

// Web remote links let a browser on the home network use the API without Telegram initData,
// which only exists inside a Mini App (and Mini Apps require https). Format: "<userID>.<expiresUnix>.<hexHMAC>".

func linkKey(botToken string) []byte {
	mac := hmac.New(sha256.New, []byte("rtv-web-link"))
	mac.Write([]byte(botToken))
	return mac.Sum(nil)
}

func linkSignature(botToken, payload string) string {
	mac := hmac.New(sha256.New, linkKey(botToken))
	mac.Write([]byte(payload))
	return hex.EncodeToString(mac.Sum(nil))
}

// NewLinkToken signs a web remote access token for userID.
func NewLinkToken(botToken string, userID int64, expires time.Time) string {
	payload := fmt.Sprintf("%d.%d", userID, expires.Unix())
	return payload + "." + linkSignature(botToken, payload)
}

// ValidateLinkToken checks the signature and expiry and returns the Telegram user ID.
func ValidateLinkToken(botToken, token string, now time.Time) (int64, error) {
	parts := strings.Split(strings.TrimSpace(token), ".")
	if len(parts) != 3 {
		return 0, errors.New("malformed link token")
	}
	payload := parts[0] + "." + parts[1]
	if !hmac.Equal([]byte(linkSignature(botToken, payload)), []byte(strings.ToLower(parts[2]))) {
		return 0, errors.New("invalid link token signature")
	}
	userID, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || userID <= 0 {
		return 0, errors.New("invalid user in link token")
	}
	exp, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil {
		return 0, errors.New("invalid expiry in link token")
	}
	if now.Unix() > exp {
		return 0, errLinkExpired
	}
	return userID, nil
}

var errLinkExpired = errors.New("link token expired")
