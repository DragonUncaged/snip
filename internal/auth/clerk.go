// Package auth verifies Clerk session tokens. It needs only the publishable
// key: that names the Clerk instance, whose public signing keys are served
// over plain HTTPS, so the server never holds a Clerk secret.
package auth

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/coreos/go-oidc/v3/oidc"
)

// Clerk checks the short-lived JWTs that Clerk's browser SDK attaches to API
// calls.
type Clerk struct {
	verifier *oidc.IDTokenVerifier
	origins  map[string]bool
}

// NewClerk builds a verifier for the instance behind publishableKey. baseURL
// is this app's public origin; tokens minted for any other site are refused.
func NewClerk(ctx context.Context, publishableKey, baseURL string) (*Clerk, error) {
	issuer, err := issuerOf(publishableKey)
	if err != nil {
		return nil, err
	}
	return newClerk(ctx, issuer, baseURL)
}

func newClerk(ctx context.Context, issuer, baseURL string) (*Clerk, error) {
	base, err := url.Parse(baseURL)
	if err != nil || base.Host == "" {
		return nil, fmt.Errorf("base URL %q is not an absolute URL", baseURL)
	}
	origins := map[string]bool{base.Scheme + "://" + base.Host: true}
	if base.Hostname() == "localhost" {
		// `next dev` serves the UI from its own port.
		origins["http://localhost:3000"] = true
	}
	// The key set is fetched on first use, cached, and refetched when a token
	// names a key it does not know, which covers Clerk rotating its keys.
	keys := oidc.NewRemoteKeySet(ctx, issuer+"/.well-known/jwks.json")
	return &Clerk{
		// Clerk session tokens carry no audience; azp plays that part below.
		verifier: oidc.NewVerifier(issuer, keys, &oidc.Config{SkipClientIDCheck: true}),
		origins:  origins,
	}, nil
}

// UserID returns the Clerk user a session token belongs to. Signature,
// algorithm, issuer, expiry and not-before are checked by the verifier.
func (c *Clerk) UserID(ctx context.Context, token string) (string, error) {
	t, err := c.verifier.Verify(ctx, token)
	if err != nil {
		return "", err
	}
	var claims struct {
		AuthorizedParty string `json:"azp"`
		Status          string `json:"sts"`
	}
	if err := t.Claims(&claims); err != nil {
		return "", err
	}
	// Clerk leaves azp out when the browser sent no Origin header.
	if claims.AuthorizedParty != "" && !c.origins[claims.AuthorizedParty] {
		return "", fmt.Errorf("token was issued to %q", claims.AuthorizedParty)
	}
	if claims.Status == "pending" {
		return "", errors.New("sign-in is not finished")
	}
	if t.Subject == "" {
		return "", errors.New("token has no subject")
	}
	return t.Subject, nil
}

// issuerOf reads the instance's Frontend API URL out of a publishable key,
// which is "pk_test_" or "pk_live_" followed by base64("<host>$").
func issuerOf(key string) (string, error) {
	bad := errors.New("not a Clerk publishable key (expected pk_test_... or pk_live_...)")
	encoded, ok := strings.CutPrefix(key, "pk_test_")
	if !ok {
		if encoded, ok = strings.CutPrefix(key, "pk_live_"); !ok {
			return "", bad
		}
	}
	raw, err := base64.RawStdEncoding.DecodeString(strings.TrimRight(encoded, "="))
	if err != nil {
		return "", bad
	}
	host, ok := strings.CutSuffix(string(raw), "$")
	if !ok || host == "" || strings.ContainsAny(host, "/?#@ ") {
		return "", bad
	}
	return "https://" + host, nil
}
