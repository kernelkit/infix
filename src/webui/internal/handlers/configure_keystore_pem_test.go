// SPDX-License-Identifier: MIT

package handlers

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"math/big"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"infix/webui/internal/testutil"
)

func TestStoredKeysKeepTheirPEMLabel(t *testing.T) {
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "infix.local"},
		NotBefore:    time.Now(),
		NotAfter:     time.Now().Add(time.Hour),
	}
	cert, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &rsaKey.PublicKey, rsaKey)
	if err != nil {
		t.Fatal(err)
	}
	pkcs8, _ := x509.MarshalPKCS8PrivateKey(rsaKey)
	spki, _ := x509.MarshalPKIXPublicKey(&rsaKey.PublicKey)
	ecKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	sec1, _ := x509.MarshalECPrivateKey(ecKey)

	for _, tc := range []struct {
		der    []byte
		format string
		want   string
	}{
		{cert, "infix-crypto-types:x509-public-key-format", "CERTIFICATE"},
		{spki, "ietf-crypto-types:subject-public-key-info-format", "PUBLIC KEY"},
		{pkcs8, "ietf-crypto-types:rsa-private-key-format", "PRIVATE KEY"},
		{x509.MarshalPKCS1PrivateKey(rsaKey), "ietf-crypto-types:rsa-private-key-format", "RSA PRIVATE KEY"},
		{sec1, "ietf-crypto-types:ec-private-key-format", "EC PRIVATE KEY"},
	} {
		got := keyToPEM(base64.StdEncoding.EncodeToString(tc.der), tc.format)
		if !strings.HasPrefix(got, "-----BEGIN "+tc.want+"-----") {
			t.Errorf("%s: got %q", tc.want, strings.SplitN(got, "\n", 2)[0])
		}
	}
}

func TestCertificateSavesAsX509Format(t *testing.T) {
	body := map[string]any{}
	pemText := "-----BEGIN CERTIFICATE-----\nMAA=\n-----END CERTIFICATE-----\n"
	if err := applyPublicKey(body, pemText); err != nil {
		t.Fatal(err)
	}
	if got := body["public-key-format"]; got != "infix-crypto-types:x509-public-key-format" {
		t.Errorf("format %v", got)
	}
}

func TestUnchangedKeySaveWritesNothing(t *testing.T) {
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	pkcs8, _ := x509.MarshalPKCS8PrivateKey(rsaKey)
	pub := x509.MarshalPKCS1PublicKey(&rsaKey.PublicKey)
	priv64, pub64 := base64.StdEncoding.EncodeToString(pkcs8), base64.StdEncoding.EncodeToString(pub)

	rc := testutil.NewMockFetcher()
	rc.SetResponse(keystorePath, map[string]any{"ietf-keystore:keystore": map[string]any{
		"asymmetric-keys": map[string]any{"asymmetric-key": []map[string]any{{
			"name":                  "genkey",
			"private-key-format":    "infix-crypto-types:rsa-private-key-format",
			"cleartext-private-key": priv64,
			"public-key-format":     "infix-crypto-types:ssh-public-key-format",
			"public-key":            pub64,
		}}},
	}})
	h := &ConfigureKeystoreHandler{RC: rc}

	form := url.Values{
		"private_key": {keyToPEM(priv64, "infix-crypto-types:rsa-private-key-format")},
		"public_key":  {keyToPEM(pub64, "infix-crypto-types:ssh-public-key-format")},
	}
	req := httptest.NewRequest("POST", "/configure/keystore/asymmetric/genkey", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetPathValue("name", "genkey")
	w := httptest.NewRecorder()
	h.UpdateAsymKey(w, req)
	if got := w.Header().Get("HX-Trigger"); !strings.Contains(got, "No changes") {
		t.Errorf("unchanged save: %d %q", w.Code, got)
	}
}

func TestUnchangedCertificateSaveWritesNothing(t *testing.T) {
	der64 := base64.StdEncoding.EncodeToString([]byte("not really a certificate"))
	rc := testutil.NewMockFetcher()
	rc.SetResponse(keystorePath, map[string]any{"ietf-keystore:keystore": map[string]any{
		"asymmetric-keys": map[string]any{"asymmetric-key": []map[string]any{{
			"name": "gencert",
			"certificates": map[string]any{"certificate": []map[string]any{{
				"name": "self-signed", "cert-data": der64,
			}}},
		}}},
	}})
	h := &ConfigureKeystoreHandler{RC: rc}

	for _, tc := range []struct{ pem, want string }{
		{derBase64ToPEM(der64, "CERTIFICATE"), "No changes"},
		{"-----BEGIN CERTIFICATE-----\nMAA=\n-----END CERTIFICATE-----\n", "Certificate updated"},
	} {
		form := url.Values{"cert_data": {tc.pem}}
		req := httptest.NewRequest("POST", "/configure/keystore/asymmetric/gencert/certs/self-signed", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.SetPathValue("name", "gencert")
		req.SetPathValue("certname", "self-signed")
		w := httptest.NewRecorder()
		h.UpdateCert(w, req)
		if got := w.Header().Get("HX-Trigger"); !strings.Contains(got, tc.want) {
			t.Errorf("want %q: %d %q", tc.want, w.Code, got)
		}
	}
}
