package main

import (
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

func parsePublicKeyPEM(pemBytes []byte) (*rsa.PublicKey, error) {
	block, _ := pem.Decode(pemBytes)
	if block == nil {
		return nil, errors.New("invalid PEM block")
	}
	parsed, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, err
	}
	pub, ok := parsed.(*rsa.PublicKey)
	if !ok {
		return nil, errors.New("not an RSA public key")
	}
	return pub, nil
}

// fetchPublicKey fetches the auth server's RSA public key once at startup.
func fetchPublicKey(url string) (*rsa.PublicKey, error) {
	client := &http.Client{Timeout: 3 * time.Second}
	var lastErr error
	for i := 0; i < 30; i++ {
		resp, err := client.Get(url)
		if err == nil {
			body, readErr := io.ReadAll(resp.Body)
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK && readErr == nil {
				pub, parseErr := parsePublicKeyPEM(body)
				if parseErr == nil {
					return pub, nil
				}
				lastErr = parseErr
			} else {
				lastErr = fmt.Errorf("status %d", resp.StatusCode)
			}
		} else {
			lastErr = err
		}
		log.Printf("waiting for auth public key (%s): %v", url, lastErr)
		time.Sleep(time.Second)
	}
	return nil, lastErr
}

// verifyToken checks an RS256 JWT using only the cached public key and returns the username.
// Rejects alg=none, HS256, forged signatures, missing exp, and expired tokens.
func verifyToken(tokenStr string, pub *rsa.PublicKey) (string, error) {
	claims, err := verifyTokenClaims(tokenStr, pub)
	if err != nil {
		return "", err
	}
	return claims.Subject, nil
}

// verifyTokenClaims does the same checks as verifyToken, but returns the verified claims,
// so the caller also gets the expiry time (claims.ExpiresAt, never nil after this succeeds).
func verifyTokenClaims(tokenStr string, pub *rsa.PublicKey) (*jwt.RegisteredClaims, error) {
	if pub == nil {
		return nil, errors.New("missing public key")
	}
	claims := &jwt.RegisteredClaims{}
	tok, err := jwt.ParseWithClaims(
		tokenStr,
		claims,
		func(t *jwt.Token) (any, error) {
			if t.Method.Alg() != jwt.SigningMethodRS256.Alg() {
				return nil, fmt.Errorf("unexpected signing method: %v", t.Header["alg"])
			}
			return pub, nil
		},
		jwt.WithValidMethods([]string{"RS256"}),
		jwt.WithIssuer("faceoff-auth"),
		jwt.WithExpirationRequired(),
	)
	if err != nil || !tok.Valid {
		return nil, errors.New("invalid token")
	}
	if claims.Subject == "" {
		return nil, errors.New("missing subject")
	}
	if claims.ExpiresAt == nil { // WithExpirationRequired already ensures this; checked again to be safe
		return nil, errors.New("missing exp")
	}
	return claims, nil
}
