package telegram

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

var ErrInvalidAuth = errors.New("datos de autenticación de Telegram inválidos")

type WebAppUser struct {
	ID        int64  `json:"id"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
	Username  string `json:"username"`
}

func checkAuthDate(raw string, now time.Time, maxAge time.Duration) error {
	unix, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if err != nil {
		return ErrInvalidAuth
	}
	authDate := time.Unix(unix, 0)
	if authDate.After(now.Add(60 * time.Second)) {
		return ErrInvalidAuth
	}
	if maxAge > 0 && now.Sub(authDate) > maxAge {
		return ErrInvalidAuth
	}
	return nil
}

// VerifyLoginWidget validates the payload returned by Telegram Login Widget.
// fields must contain the fields received by the widget (including auth_date
// and hash), with no extra fields added by the browser.
func VerifyLoginWidget(botToken string, fields map[string]string, now time.Time, maxAge time.Duration) error {
	if botToken == "" {
		return ErrInvalidAuth
	}
	receivedHash := strings.ToLower(strings.TrimSpace(fields["hash"]))
	if receivedHash == "" {
		return ErrInvalidAuth
	}
	if _, ok := fields["id"]; !ok {
		return ErrInvalidAuth
	}
	if err := checkAuthDate(fields["auth_date"], now, maxAge); err != nil {
		return err
	}

	keys := make([]string, 0, len(fields))
	for key, value := range fields {
		if key == "hash" || value == "" {
			continue
		}
		keys = append(keys, key)
	}
	sort.Strings(keys)
	lines := make([]string, 0, len(keys))
	for _, key := range keys {
		lines = append(lines, key+"="+fields[key])
	}
	dataCheckString := strings.Join(lines, "\n")

	secret := sha256.Sum256([]byte(botToken))
	mac := hmac.New(sha256.New, secret[:])
	_, _ = mac.Write([]byte(dataCheckString))
	expected := hex.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(expected), []byte(receivedHash)) {
		return ErrInvalidAuth
	}
	return nil
}

// VerifyWebAppInitData validates initData received from a Telegram Mini App and
// returns the authenticated Telegram user.
func VerifyWebAppInitData(botToken, initData string, now time.Time, maxAge time.Duration) (*WebAppUser, error) {
	if botToken == "" || strings.TrimSpace(initData) == "" {
		return nil, ErrInvalidAuth
	}
	values, err := url.ParseQuery(initData)
	if err != nil {
		return nil, ErrInvalidAuth
	}
	receivedHash := strings.ToLower(strings.TrimSpace(values.Get("hash")))
	if receivedHash == "" {
		return nil, ErrInvalidAuth
	}
	if err := checkAuthDate(values.Get("auth_date"), now, maxAge); err != nil {
		return nil, err
	}

	keys := make([]string, 0, len(values))
	for key := range values {
		// For bot-token validation every received field except hash is included.
		// The optional "signature" field belongs to the third-party Ed25519 flow.
		if key == "hash" {
			continue
		}
		keys = append(keys, key)
	}
	sort.Strings(keys)
	lines := make([]string, 0, len(keys))
	for _, key := range keys {
		lines = append(lines, key+"="+values.Get(key))
	}
	dataCheckString := strings.Join(lines, "\n")

	secretMac := hmac.New(sha256.New, []byte("WebAppData"))
	_, _ = secretMac.Write([]byte(botToken))
	secretKey := secretMac.Sum(nil)

	mac := hmac.New(sha256.New, secretKey)
	_, _ = mac.Write([]byte(dataCheckString))
	expected := hex.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(expected), []byte(receivedHash)) {
		return nil, ErrInvalidAuth
	}

	var user WebAppUser
	if err := json.Unmarshal([]byte(values.Get("user")), &user); err != nil || user.ID == 0 {
		return nil, ErrInvalidAuth
	}
	return &user, nil
}
