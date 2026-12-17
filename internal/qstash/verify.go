// Package qstash verifies the Upstash-Signature JWT that QStash attaches to
// every delivered request. Verification uses only the standard library.
package qstash

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	issuer     = "Upstash"
	algorithm  = "HS256"
	defaultTol = 5 * time.Second
)

var ErrInvalidSignature = errors.New("firma de QStash inválida")

// Verifier checks QStash signatures against the current signing key and,
// during key rotation, the next signing key.
type Verifier struct {
	currentKey []byte
	nextKey    []byte
	tolerance  time.Duration
	now        func() time.Time
}

func NewVerifier(currentKey, nextKey string) *Verifier {
	return &Verifier{
		currentKey: []byte(strings.TrimSpace(currentKey)),
		nextKey:    []byte(strings.TrimSpace(nextKey)),
		tolerance:  defaultTol,
		now:        time.Now,
	}
}

func (v *Verifier) Configured() bool {
	return v != nil && len(v.currentKey) > 0
}

type tokenHeader struct {
	Alg string `json:"alg"`
	Typ string `json:"typ"`
}

type tokenClaims struct {
	Iss  string `json:"iss"`
	Sub  string `json:"sub"`
	Exp  int64  `json:"exp"`
	Nbf  int64  `json:"nbf"`
	Iat  int64  `json:"iat"`
	Jti  string `json:"jti"`
	Body string `json:"body"`
}

// Verify checks the signature of rawBody for the expectedURL endpoint.
// expectedURL must be the exact public URL configured as the QStash
// destination, for example https://api.example.com/internal/tick.
func (v *Verifier) Verify(signatureHeader string, rawBody []byte, expectedURL string) error {
	if !v.Configured() {
		return fmt.Errorf("%w: verificador no configurado", ErrInvalidSignature)
	}
	token := strings.TrimSpace(signatureHeader)
	if token == "" {
		return fmt.Errorf("%w: cabecera Upstash-Signature ausente", ErrInvalidSignature)
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 || parts[0] == "" || parts[1] == "" || parts[2] == "" {
		return fmt.Errorf("%w: JWT malformado", ErrInvalidSignature)
	}

	headerJSON, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return fmt.Errorf("%w: cabecera JWT inválida", ErrInvalidSignature)
	}
	var header tokenHeader
	if err := json.Unmarshal(headerJSON, &header); err != nil {
		return fmt.Errorf("%w: cabecera JWT inválida", ErrInvalidSignature)
	}
	if header.Alg != algorithm {
		return fmt.Errorf("%w: algoritmo no permitido", ErrInvalidSignature)
	}

	signature, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return fmt.Errorf("%w: firma mal codificada", ErrInvalidSignature)
	}
	signingInput := parts[0] + "." + parts[1]
	if !validMAC(v.currentKey, signingInput, signature) && (len(v.nextKey) == 0 || !validMAC(v.nextKey, signingInput, signature)) {
		return fmt.Errorf("%w: la firma no coincide con ninguna clave", ErrInvalidSignature)
	}

	payloadJSON, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return fmt.Errorf("%w: payload JWT inválido", ErrInvalidSignature)
	}
	var claims tokenClaims
	if err := json.Unmarshal(payloadJSON, &claims); err != nil {
		return fmt.Errorf("%w: payload JWT inválido", ErrInvalidSignature)
	}

	if claims.Iss != issuer {
		return fmt.Errorf("%w: emisor inesperado", ErrInvalidSignature)
	}
	if expectedURL == "" || claims.Sub != expectedURL {
		return fmt.Errorf("%w: destino inesperado", ErrInvalidSignature)
	}
	if claims.Exp == 0 || claims.Nbf == 0 {
		return fmt.Errorf("%w: token sin vigencia", ErrInvalidSignature)
	}
	now := v.now().Unix()
	tolerance := int64(v.tolerance / time.Second)
	if now > claims.Exp+tolerance {
		return fmt.Errorf("%w: token expirado", ErrInvalidSignature)
	}
	if now+tolerance < claims.Nbf {
		return fmt.Errorf("%w: token aún no válido", ErrInvalidSignature)
	}

	expectedBodyHash, err := decodeBodyHash(claims.Body)
	if err != nil {
		return fmt.Errorf("%w: hash del cuerpo inválido", ErrInvalidSignature)
	}
	actualBodyHash := sha256.Sum256(rawBody)
	if !hmac.Equal(expectedBodyHash, actualBodyHash[:]) {
		return fmt.Errorf("%w: el cuerpo no coincide", ErrInvalidSignature)
	}
	return nil
}

func validMAC(key []byte, signingInput string, signature []byte) bool {
	if len(key) == 0 {
		return false
	}
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte(signingInput))
	return hmac.Equal(mac.Sum(nil), signature)
}

// QStash encodes the body hash using URL-safe base64 (RFC 4648 §5). Some
// clients omit the optional padding, so both forms are accepted.
func decodeBodyHash(value string) ([]byte, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil, errors.New("hash vacío")
	}
	if decoded, err := base64.URLEncoding.DecodeString(value); err == nil {
		return decoded, nil
	}
	return base64.RawURLEncoding.DecodeString(value)
}
