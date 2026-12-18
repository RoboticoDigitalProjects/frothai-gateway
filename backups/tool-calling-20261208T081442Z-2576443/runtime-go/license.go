package main

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"time"
)

type licenseClaims struct {
	Version   int       `json:"version"`
	Product   string    `json:"product"`
	ID        string    `json:"license_id"`
	Customer  string    `json:"customer"`
	IssuedAt  time.Time `json:"issued_at"`
	NotBefore time.Time `json:"not_before"`
	ExpiresAt time.Time `json:"expires_at"`
}
type licenseEnvelope struct {
	Payload   string `json:"payload"`
	Signature string `json:"signature"`
}

func verifyLicense(document, public []byte, now time.Time) (licenseClaims, error) {
	var c licenseClaims
	var e licenseEnvelope
	if json.Unmarshal(document, &e) != nil {
		return c, errors.New("invalid license JSON")
	}
	key, err := base64.StdEncoding.DecodeString(string(public))
	if err != nil || len(key) != ed25519.PublicKeySize {
		return c, errors.New("invalid licensing public key")
	}
	payload, err := base64.StdEncoding.DecodeString(e.Payload)
	if err != nil {
		return c, errors.New("invalid license payload")
	}
	sig, err := base64.StdEncoding.DecodeString(e.Signature)
	if err != nil || !ed25519.Verify(key, payload, sig) {
		return c, errors.New("license signature verification failed")
	}
	if json.Unmarshal(payload, &c) != nil || c.Version != 1 || c.Product != "FrothAI Gateway" || c.ID == "" || c.Customer == "" {
		return c, errors.New("invalid license claims")
	}
	if c.IssuedAt.IsZero() || c.NotBefore.IsZero() || !c.ExpiresAt.After(c.NotBefore) || c.ExpiresAt.After(c.NotBefore.AddDate(1, 0, 0)) || c.IssuedAt.After(now.Add(5*time.Minute)) {
		return c, errors.New("invalid license term")
	}
	if now.Before(c.NotBefore) {
		return c, errors.New("license is not active yet")
	}
	if !now.Before(c.ExpiresAt) {
		return c, errors.New("license expired; contact your license issuer for renewal")
	}
	return c, nil
}
func deploymentLicense() (licenseClaims, error) {
	if os.Getenv("LICENSE_REQUIRED") != "true" {
		return licenseClaims{}, nil
	}
	doc, err := os.ReadFile(os.Getenv("LICENSE_FILE"))
	if err != nil {
		return licenseClaims{}, errors.New("license file unavailable")
	}
	pub, err := os.ReadFile(os.Getenv("LICENSE_PUBLIC_KEY_FILE"))
	if err != nil {
		return licenseClaims{}, errors.New("licensing public key unavailable")
	}
	return verifyLicense(doc, pub, time.Now().UTC())
}
