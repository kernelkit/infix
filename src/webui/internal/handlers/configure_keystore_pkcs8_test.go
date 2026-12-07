package handlers

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"testing"
)

func TestTraditionalPrivateKey(t *testing.T) {
	rk, _ := rsa.GenerateKey(rand.Reader, 1024)
	ek, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	_, edk, _ := ed25519.GenerateKey(rand.Reader)

	for _, c := range []struct {
		key  any
		want string
	}{
		{rk, "RSA PRIVATE KEY"},
		{ek, "EC PRIVATE KEY"},
		{edk, ""},
	} {
		der, _ := x509.MarshalPKCS8PrivateKey(c.key)
		got, err := traditionalPrivateKey(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
		if c.want == "" {
			if err == nil {
				t.Errorf("%T: no error", c.key)
			}
			continue
		}
		if err != nil || got.Type != c.want {
			t.Fatalf("%T: got %v, %v", c.key, got, err)
		}
		if derivePublicKeyFromDER(got.Bytes, got.Type) == "" {
			t.Errorf("%T: converted key does not parse", c.key)
		}
	}
}
