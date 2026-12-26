package auth

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

const appURL = "https://snip.test"

func TestIssuerOf(t *testing.T) {
	key := func(prefix, host string) string {
		return prefix + base64.StdEncoding.EncodeToString([]byte(host))
	}
	for in, want := range map[string]string{
		key("pk_test_", "happy-cat-1.clerk.accounts.dev$"): "https://happy-cat-1.clerk.accounts.dev",
		key("pk_live_", "clerk.example.com$"):              "https://clerk.example.com",
	} {
		if got, err := issuerOf(in); err != nil || got != want {
			t.Errorf("issuerOf(%q) = %q, %v, want %q", in, got, err, want)
		}
	}
	for _, in := range []string{
		"", "pk_test_", "pk_test_!!!",
		key("sk_test_", "clerk.example.com$"),
		key("pk_test_", "no-terminator.example.com"),
		key("pk_test_", "evil.example.com/path$"),
	} {
		if got, err := issuerOf(in); err == nil {
			t.Errorf("issuerOf(%q) = %q, want an error", in, got)
		}
	}
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func newKey(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func sign(t *testing.T, k *rsa.PrivateKey, claims map[string]any) string {
	t.Helper()
	payload, err := json.Marshal(claims)
	if err != nil {
		t.Fatal(err)
	}
	input := b64([]byte(`{"alg":"RS256","typ":"JWT","kid":"k1"}`)) + "." + b64(payload)
	sum := sha256.Sum256([]byte(input))
	sig, err := rsa.SignPKCS1v15(rand.Reader, k, crypto.SHA256, sum[:])
	if err != nil {
		t.Fatal(err)
	}
	return input + "." + b64(sig)
}

func TestUserID(t *testing.T) {
	key := newKey(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/.well-known/jwks.json" {
			http.NotFound(w, r)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{
			"kty": "RSA", "use": "sig", "alg": "RS256", "kid": "k1",
			"n": b64(key.N.Bytes()),
			"e": b64(big.NewInt(int64(key.E)).Bytes()),
		}}})
	}))
	defer srv.Close()

	c, err := newClerk(context.Background(), srv.URL, appURL)
	if err != nil {
		t.Fatal(err)
	}

	// with returns a valid claim set with some claims replaced; nil drops one.
	with := func(changes map[string]any) map[string]any {
		claims := map[string]any{
			"iss": srv.URL, "sub": "user_1", "azp": appURL, "sts": "active",
			"iat": time.Now().Unix(),
			"nbf": time.Now().Add(-10 * time.Second).Unix(),
			"exp": time.Now().Add(time.Minute).Unix(),
		}
		for k, v := range changes {
			if v == nil {
				delete(claims, k)
			} else {
				claims[k] = v
			}
		}
		return claims
	}

	for name, changes := range map[string]map[string]any{
		"plain":       nil,
		"without azp": {"azp": nil},
		"without sts": {"sts": nil},
	} {
		if id, err := c.UserID(context.Background(), sign(t, key, with(changes))); err != nil || id != "user_1" {
			t.Errorf("%s: got %q, %v, want user_1", name, id, err)
		}
	}

	unsigned := b64([]byte(`{"alg":"none"}`)) + "." + b64([]byte(`{"iss":"`+srv.URL+`","sub":"user_1"}`)) + "."
	for name, token := range map[string]string{
		"garbage":         "nope",
		"unsigned":        unsigned,
		"foreign key":     sign(t, newKey(t), with(nil)),
		"expired":         sign(t, key, with(map[string]any{"exp": time.Now().Add(-time.Minute).Unix()})),
		"other issuer":    sign(t, key, with(map[string]any{"iss": "https://other.example.com"})),
		"other site":      sign(t, key, with(map[string]any{"azp": "https://evil.example.com"})),
		"local dev site":  sign(t, key, with(map[string]any{"azp": "http://localhost:3000"})),
		"pending session": sign(t, key, with(map[string]any{"sts": "pending"})),
		"no subject":      sign(t, key, with(map[string]any{"sub": nil})),
	} {
		if id, err := c.UserID(context.Background(), token); err == nil {
			t.Errorf("%s: accepted as %q", name, id)
		}
	}
}
