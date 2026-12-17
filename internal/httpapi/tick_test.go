package httpapi_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/recordapp/recordapp-api/internal/config"
	"github.com/recordapp/recordapp-api/internal/httpapi"
)

const (
	tickTestCurrentKey = "qstash-current-key"
	tickTestNextKey    = "qstash-next-key"
	tickTestPublicURL  = "https://recordapp-api.onrender.com"
	tickTestEndpoint   = tickTestPublicURL + "/internal/tick"
)

func qstashToken(t *testing.T, key string, claims map[string]any) string {
	t.Helper()
	headerJSON, _ := json.Marshal(map[string]any{"alg": "HS256", "typ": "JWT"})
	payloadJSON, err := json.Marshal(claims)
	if err != nil {
		t.Fatal(err)
	}
	signingInput := base64.RawURLEncoding.EncodeToString(headerJSON) + "." + base64.RawURLEncoding.EncodeToString(payloadJSON)
	mac := hmac.New(sha256.New, []byte(key))
	_, _ = mac.Write([]byte(signingInput))
	return signingInput + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func qstashClaims(now time.Time, subject, body string) map[string]any {
	sum := sha256.Sum256([]byte(body))
	return map[string]any{
		"iss":  "Upstash",
		"sub":  subject,
		"exp":  now.Add(2 * time.Minute).Unix(),
		"nbf":  now.Add(-5 * time.Second).Unix(),
		"iat":  now.Unix(),
		"jti":  "jwt_test",
		"body": base64.URLEncoding.EncodeToString(sum[:]),
	}
}

func (a *apiTest) postTick(body, signature string) (int, []byte) {
	a.t.Helper()
	req, err := http.NewRequest(http.MethodPost, a.server.URL+"/internal/tick", strings.NewReader(body))
	if err != nil {
		a.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if signature != "" {
		req.Header.Set("Upstash-Signature", signature)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		a.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, raw
}

func TestQStashTickEndpoint(t *testing.T) {
	calls := 0
	processed := 3
	var tickErr error
	tick := func(context.Context) (int, error) {
		calls++
		return processed, tickErr
	}
	env := newAPITestWith(t, func(c *config.Config) {
		c.QStashCurrentSignKey = tickTestCurrentKey
		c.QStashNextSignKey = tickTestNextKey
		c.PublicAPIURL = tickTestPublicURL
	}, tick)

	now := time.Now()
	validToken := func(key string) string {
		return qstashToken(t, key, qstashClaims(now, tickTestEndpoint, `{}`))
	}

	t.Run("firma válida con clave actual", func(t *testing.T) {
		status, raw := env.postTick(`{}`, validToken(tickTestCurrentKey))
		if status != http.StatusOK {
			t.Fatalf("status %d: %s", status, raw)
		}
		res := decode[struct {
			OK        bool `json:"ok"`
			Processed int  `json:"processed"`
		}](t, raw)
		if !res.OK || res.Processed != 3 {
			t.Fatalf("respuesta inesperada: %s", raw)
		}
		if calls != 1 {
			t.Fatalf("el tick debe ejecutarse una vez, calls=%d", calls)
		}
	})

	t.Run("firma válida con clave siguiente", func(t *testing.T) {
		status, raw := env.postTick(`{}`, validToken(tickTestNextKey))
		if status != http.StatusOK {
			t.Fatalf("rotación de clave rechazada: %d %s", status, raw)
		}
		if calls != 2 {
			t.Fatalf("calls=%d, se esperaba 2", calls)
		}
	})

	rejected := []struct {
		name      string
		body      string
		signature string
	}{
		{name: "sin cabecera", body: `{}`},
		{name: "cuerpo alterado", body: `{"alterado":true}`, signature: validToken(tickTestCurrentKey)},
		{name: "clave desconocida", body: `{}`, signature: qstashToken(t, "otra-clave", qstashClaims(now, tickTestEndpoint, `{}`))},
		{name: "firma de otro destino", body: `{}`, signature: qstashToken(t, tickTestCurrentKey, qstashClaims(now, "https://otro.example.com/internal/tick", `{}`))},
		{
			name: "token expirado",
			body: `{}`,
			signature: qstashToken(t, tickTestCurrentKey, func() map[string]any {
				claims := qstashClaims(now, tickTestEndpoint, `{}`)
				claims["exp"] = now.Add(-time.Minute).Unix()
				return claims
			}()),
		},
		{
			name: "emisor incorrecto",
			body: `{}`,
			signature: qstashToken(t, tickTestCurrentKey, func() map[string]any {
				claims := qstashClaims(now, tickTestEndpoint, `{}`)
				claims["iss"] = "Otro"
				return claims
			}()),
		},
	}
	for _, tc := range rejected {
		t.Run(tc.name, func(t *testing.T) {
			before := calls
			status, raw := env.postTick(tc.body, tc.signature)
			if status != http.StatusUnauthorized {
				t.Fatalf("se esperaba 401, got %d: %s", status, raw)
			}
			if calls != before {
				t.Fatal("el scheduler no debe ejecutarse con una firma inválida")
			}
		})
	}

	t.Run("error del scheduler devuelve 500 para que QStash reintente", func(t *testing.T) {
		tickErr = errors.New("base de datos caída")
		defer func() { tickErr = nil }()
		status, raw := env.postTick(`{}`, validToken(tickTestCurrentKey))
		if status != http.StatusInternalServerError {
			t.Fatalf("se esperaba 500, got %d: %s", status, raw)
		}
	})
}

func TestQStashTickNotConfigured(t *testing.T) {
	t.Run("sin claves de firma", func(t *testing.T) {
		called := false
		env := newAPITestWith(t, nil, func(context.Context) (int, error) {
			called = true
			return 0, nil
		})
		status, _ := env.postTick(`{}`, "cualquier.firma.invalida")
		if status != http.StatusServiceUnavailable {
			t.Fatalf("se esperaba 503, got %d", status)
		}
		if called {
			t.Fatal("el scheduler no debe ejecutarse si el tick no está configurado")
		}
	})

	t.Run("configurado pero sin scheduler", func(t *testing.T) {
		env := newAPITestWith(t, func(c *config.Config) {
			c.QStashCurrentSignKey = tickTestCurrentKey
			c.PublicAPIURL = tickTestPublicURL
		}, nil)
		now := time.Now()
		token := qstashToken(t, tickTestCurrentKey, qstashClaims(now, tickTestEndpoint, `{}`))
		status, _ := env.postTick(`{}`, token)
		if status != http.StatusServiceUnavailable {
			t.Fatalf("se esperaba 503, got %d", status)
		}
	})
}

var _ httpapi.TickFunc = func(context.Context) (int, error) { return 0, nil }
