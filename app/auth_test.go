package main

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

func testKeyPair(t *testing.T) (*rsa.PrivateKey, *rsa.PublicKey, []byte) {
	t.Helper()
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	pubDER, err := x509.MarshalPKIXPublicKey(&priv.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	pubPEM := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pubDER})
	return priv, &priv.PublicKey, pubPEM
}

func TestVerifyTokenValid(t *testing.T) {
	priv, pub, _ := testKeyPair(t)
	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.RegisteredClaims{
		Issuer:    "faceoff-auth",
		Subject:   "alice",
		ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
	})
	signed, err := tok.SignedString(priv)
	if err != nil {
		t.Fatal(err)
	}
	sub, err := verifyToken(signed, pub)
	if err != nil || sub != "alice" {
		t.Fatalf("expected alice, got sub=%q err=%v", sub, err)
	}
}

func TestVerifyTokenRejectsWrongIssuer(t *testing.T) {
	priv, pub, _ := testKeyPair(t)
	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.RegisteredClaims{
		Issuer:    "other-service",
		Subject:   "alice",
		ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
	})
	signed, err := tok.SignedString(priv)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := verifyToken(signed, pub); err == nil {
		t.Fatal("expected wrong issuer to be rejected")
	}
}

func TestVerifyTokenRejectsExpired(t *testing.T) {
	priv, pub, _ := testKeyPair(t)
	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.RegisteredClaims{
		Subject:   "alice",
		ExpiresAt: jwt.NewNumericDate(time.Now().Add(-time.Minute)),
	})
	signed, _ := tok.SignedString(priv)
	if _, err := verifyToken(signed, pub); err == nil {
		t.Fatal("expected expired token to be rejected")
	}
}

func TestVerifyTokenRejectsMissingExp(t *testing.T) {
	priv, pub, _ := testKeyPair(t)
	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.RegisteredClaims{
		Subject: "alice",
	})
	signed, _ := tok.SignedString(priv)
	if _, err := verifyToken(signed, pub); err == nil {
		t.Fatal("expected token without exp to be rejected")
	}
}

func TestVerifyTokenRejectsWrongKey(t *testing.T) {
	_, pub, _ := testKeyPair(t)
	attackerPriv, _, _ := testKeyPair(t)
	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.RegisteredClaims{
		Subject:   "alice",
		ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
	})
	signed, _ := tok.SignedString(attackerPriv)
	if _, err := verifyToken(signed, pub); err == nil {
		t.Fatal("expected forged token signed with wrong key to be rejected")
	}
}

func TestVerifyTokenRejectsAlgNone(t *testing.T) {
	_, pub, _ := testKeyPair(t)
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none","typ":"JWT"}`))
	payload := base64.RawURLEncoding.EncodeToString([]byte(`{"sub":"alice","exp":9999999999}`))
	unsigned := header + "." + payload + "."
	if _, err := verifyToken(unsigned, pub); err == nil {
		t.Fatal("expected alg=none token to be rejected")
	}
}

func TestVerifyTokenRejectsHS256(t *testing.T) {
	_, pub, pubPEM := testKeyPair(t)
	tok := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.RegisteredClaims{
		Subject:   "alice",
		ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
	})
	// Key-confusion attack: sign with HS256 using the public key bytes as the HMAC secret.
	signed, err := tok.SignedString(pubPEM)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := verifyToken(signed, pub); err == nil {
		t.Fatal("expected HS256 token to be rejected")
	}
}
