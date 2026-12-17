package telegram

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
)

const testBotToken = "123456:TEST_TOKEN_FOR_UNIT_TESTS"

func signLoginFields(fields map[string]string) string {
	keys := make([]string, 0, len(fields))
	for k, v := range fields {
		if k == "hash" || v == "" {
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	lines := make([]string, 0, len(keys))
	for _, k := range keys {
		lines = append(lines, k+"="+fields[k])
	}
	secret := sha256.Sum256([]byte(testBotToken))
	mac := hmac.New(sha256.New, secret[:])
	mac.Write([]byte(strings.Join(lines, "\n")))
	return hex.EncodeToString(mac.Sum(nil))
}

func TestVerifyLoginWidget(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	fields := map[string]string{
		"id":         "424242",
		"first_name": "Adonis",
		"username":   "adonis",
		"auth_date":  strconv.FormatInt(now.Unix()-30, 10),
	}
	fields["hash"] = signLoginFields(fields)

	if err := VerifyLoginWidget(testBotToken, fields, now, time.Hour); err != nil {
		t.Fatalf("payload válido rechazado: %v", err)
	}

	tampered := map[string]string{}
	for k, v := range fields {
		tampered[k] = v
	}
	tampered["id"] = "1"
	if err := VerifyLoginWidget(testBotToken, tampered, now, time.Hour); err == nil {
		t.Fatal("se esperaba error con payload alterado")
	}

	expired := map[string]string{
		"id":         "424242",
		"first_name": "Adonis",
		"auth_date":  strconv.FormatInt(now.Add(-2*time.Hour).Unix(), 10),
	}
	expired["hash"] = signLoginFields(expired)
	if err := VerifyLoginWidget(testBotToken, expired, now, time.Hour); err == nil {
		t.Fatal("se esperaba error con auth_date expirado")
	}
}

func signInitData(values url.Values) string {
	keys := make([]string, 0, len(values))
	for k := range values {
		if k == "hash" {
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	lines := make([]string, 0, len(keys))
	for _, k := range keys {
		lines = append(lines, k+"="+values.Get(k))
	}
	secretMac := hmac.New(sha256.New, []byte("WebAppData"))
	secretMac.Write([]byte(testBotToken))
	mac := hmac.New(sha256.New, secretMac.Sum(nil))
	mac.Write([]byte(strings.Join(lines, "\n")))
	return hex.EncodeToString(mac.Sum(nil))
}

func TestVerifyWebAppInitData(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	userJSON, _ := json.Marshal(map[string]any{"id": 777, "first_name": "Ana", "username": "ana"})
	values := url.Values{
		"auth_date": {strconv.FormatInt(now.Unix()-10, 10)},
		"query_id":  {"AAF"},
		"user":      {string(userJSON)},
		"signature": {"firma-de-terceros"},
	}
	values.Set("hash", signInitData(values))
	initData := values.Encode()

	user, err := VerifyWebAppInitData(testBotToken, initData, now, time.Hour)
	if err != nil {
		t.Fatalf("initData válido rechazado: %v", err)
	}
	if user.ID != 777 || user.FirstName != "Ana" || user.Username != "ana" {
		t.Fatalf("usuario inesperado: %+v", user)
	}

	values.Set("user", `{"id":1,"first_name":"Mallory"}`)
	if _, err := VerifyWebAppInitData(testBotToken, values.Encode(), now, time.Hour); err == nil {
		t.Fatal("se esperaba error con initData alterado")
	}

	if _, err := VerifyWebAppInitData(testBotToken, initData, now.Add(2*time.Hour), time.Hour); err == nil {
		t.Fatal("se esperaba error con initData expirado")
	}
}
