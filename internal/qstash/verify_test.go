package qstash

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

const (
	testCurrentKey = "current-signing-key"
	testNextKey    = "next-signing-key"
	testURL        = "https://recordapp-api.onrender.com/internal/tick"
)

func bodyHash(body []byte, padded bool) string {
	sum := sha256.Sum256(body)
	if padded {
		return base64.URLEncoding.EncodeToString(sum[:])
	}
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func signJWT(t *testing.T, key string, header map[string]any, claims map[string]any) string {
	t.Helper()
	headerJSON, err := json.Marshal(header)
	if err != nil {
		t.Fatal(err)
	}
	payloadJSON, err := json.Marshal(claims)
	if err != nil {
		t.Fatal(err)
	}
	signingInput := base64.RawURLEncoding.EncodeToString(headerJSON) + "." + base64.RawURLEncoding.EncodeToString(payloadJSON)
	mac := hmac.New(sha256.New, []byte(key))
	_, _ = mac.Write([]byte(signingInput))
	return signingInput + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func validClaims(now time.Time, body []byte) map[string]any {
	return map[string]any{
		"iss":  "Upstash",
		"sub":  testURL,
		"exp":  now.Add(5 * time.Minute).Unix(),
		"nbf":  now.Add(-5 * time.Second).Unix(),
		"iat":  now.Unix(),
		"jti":  "jwt_test",
		"body": bodyHash(body, true),
	}
}

func testHeader() map[string]any {
	return map[string]any{"alg": "HS256", "typ": "JWT"}
}

func testVerifier(now time.Time) *Verifier {
	v := NewVerifier(testCurrentKey, testNextKey)
	v.now = func() time.Time { return now }
	return v
}

func TestVerifyAcceptsCurrentAndNextKey(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	body := []byte(`{}`)
	verifier := testVerifier(now)

	for _, key := range []string{testCurrentKey, testNextKey} {
		token := signJWT(t, key, testHeader(), validClaims(now, body))
		if err := verifier.Verify(token, body, testURL); err != nil {
			t.Fatalf("token firmado con %q rechazado: %v", key, err)
		}
	}

	// También se acepta el hash del cuerpo sin padding.
	claims := validClaims(now, body)
	claims["body"] = bodyHash(body, false)
	if err := verifier.Verify(signJWT(t, testCurrentKey, testHeader(), claims), body, testURL); err != nil {
		t.Fatalf("hash sin padding rechazado: %v", err)
	}

	// Tolerancia de reloj: exp vencido por 2 s sigue siendo válido.
	claims = validClaims(now, body)
	claims["exp"] = now.Add(-2 * time.Second).Unix()
	if err := verifier.Verify(signJWT(t, testCurrentKey, testHeader(), claims), body, testURL); err != nil {
		t.Fatalf("tolerancia de expiración rechazada: %v", err)
	}
}

func TestVerifyRejectsInvalidRequests(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	body := []byte(`{}`)
	verifier := testVerifier(now)

	cases := []struct {
		name  string
		token func() string
		body  []byte
		url   string
	}{
		{
			name:  "cabecera vacía",
			token: func() string { return "" },
			body:  body,
			url:   testURL,
		},
		{
			name:  "jwt malformado",
			token: func() string { return "no-es-un-jwt" },
			body:  body,
			url:   testURL,
		},
		{
			name: "clave desconocida",
			token: func() string {
				return signJWT(t, "otra-clave", testHeader(), validClaims(now, body))
			},
			body: body,
			url:  testURL,
		},
		{
			name: "cuerpo alterado",
			token: func() string {
				return signJWT(t, testCurrentKey, testHeader(), validClaims(now, body))
			},
			body: []byte(`{"tampered":true}`),
			url:  testURL,
		},
		{
			name: "algoritmo none",
			token: func() string {
				header := map[string]any{"alg": "none", "typ": "JWT"}
				jwt := signJWT(t, testCurrentKey, header, validClaims(now, body))
				// Aunque la firma sea válida con HS256, el header declara "none".
				return jwt
			},
			body: body,
			url:  testURL,
		},
		{
			name: "emisor incorrecto",
			token: func() string {
				claims := validClaims(now, body)
				claims["iss"] = "Otro"
				return signJWT(t, testCurrentKey, testHeader(), claims)
			},
			body: body,
			url:  testURL,
		},
		{
			name: "destino incorrecto",
			token: func() string {
				claims := validClaims(now, body)
				claims["sub"] = "https://otro.example.com/internal/tick"
				return signJWT(t, testCurrentKey, testHeader(), claims)
			},
			body: body,
			url:  testURL,
		},
		{
			name: "url esperada distinta",
			token: func() string {
				return signJWT(t, testCurrentKey, testHeader(), validClaims(now, body))
			},
			body: body,
			url:  "https://recordapp-api.onrender.com/otra",
		},
		{
			name: "expirado",
			token: func() string {
				claims := validClaims(now, body)
				claims["exp"] = now.Add(-10 * time.Second).Unix()
				return signJWT(t, testCurrentKey, testHeader(), claims)
			},
			body: body,
			url:  testURL,
		},
		{
			name: "aún no válido",
			token: func() string {
				claims := validClaims(now, body)
				claims["nbf"] = now.Add(30 * time.Second).Unix()
				return signJWT(t, testCurrentKey, testHeader(), claims)
			},
			body: body,
			url:  testURL,
		},
		{
			name: "sin vigencia",
			token: func() string {
				claims := validClaims(now, body)
				delete(claims, "exp")
				return signJWT(t, testCurrentKey, testHeader(), claims)
			},
			body: body,
			url:  testURL,
		},
		{
			name: "hash de cuerpo inválido",
			token: func() string {
				claims := validClaims(now, body)
				claims["body"] = "no-es-base64!"
				return signJWT(t, testCurrentKey, testHeader(), claims)
			},
			body: body,
			url:  testURL,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := verifier.Verify(tc.token(), tc.body, tc.url)
			if !errors.Is(err, ErrInvalidSignature) {
				t.Fatalf("se esperaba ErrInvalidSignature, got %v", err)
			}
		})
	}
}

func TestVerifierNotConfigured(t *testing.T) {
	verifier := NewVerifier("", "")
	if verifier.Configured() {
		t.Fatal("no debe estar configurado sin clave actual")
	}
	if err := verifier.Verify("a.b.c", nil, testURL); !errors.Is(err, ErrInvalidSignature) {
		t.Fatalf("se esperaba ErrInvalidSignature, got %v", err)
	}
}
