package webapi

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// WebAppUser is the subset of the Telegram Mini App user object used for authorization.
type WebAppUser struct {
	ID        int64  `json:"id"`
	FirstName string `json:"first_name,omitempty"`
	Username  string `json:"username,omitempty"`
}

var (
	errInitDataMissingHash = errors.New("init data has no hash")
	errInitDataBadHash     = errors.New("init data signature mismatch")
	errInitDataExpired     = errors.New("init data expired")
	errInitDataNoUser      = errors.New("init data has no user")
)

// ValidateInitData verifies Telegram Mini App initData as described in
// https://core.telegram.org/bots/webapps#validating-data-received-via-the-mini-app
// and returns the authenticated user. maxAge <= 0 disables the auth_date check.
func ValidateInitData(initData, botToken string, maxAge time.Duration, now time.Time) (*WebAppUser, error) {
	values, err := url.ParseQuery(initData)
	if err != nil {
		return nil, fmt.Errorf("parse init data: %w", err)
	}

	hash := values.Get("hash")
	if hash == "" {
		return nil, errInitDataMissingHash
	}

	pairs := make([]string, 0, len(values))
	for k, v := range values {
		if k == "hash" || len(v) == 0 {
			continue
		}
		pairs = append(pairs, k+"="+v[0])
	}
	sort.Strings(pairs)
	dataCheckString := strings.Join(pairs, "\n")

	secret := hmacSHA256([]byte("WebAppData"), []byte(botToken))
	expected := hmacSHA256(secret, []byte(dataCheckString))

	got, err := hex.DecodeString(hash)
	if err != nil || !hmac.Equal(got, expected) {
		return nil, errInitDataBadHash
	}

	if maxAge > 0 {
		authDate, err := strconv.ParseInt(values.Get("auth_date"), 10, 64)
		if err != nil {
			return nil, fmt.Errorf("invalid auth_date: %w", err)
		}
		if now.Sub(time.Unix(authDate, 0)) > maxAge {
			return nil, errInitDataExpired
		}
	}

	rawUser := values.Get("user")
	if rawUser == "" {
		return nil, errInitDataNoUser
	}
	var user WebAppUser
	if err := json.Unmarshal([]byte(rawUser), &user); err != nil {
		return nil, fmt.Errorf("decode init data user: %w", err)
	}
	if user.ID == 0 {
		return nil, errInitDataNoUser
	}
	return &user, nil
}

func hmacSHA256(key, msg []byte) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write(msg)
	return mac.Sum(nil)
}
