package api

import (
	"net/url"
	"testing"
)

func TestTwoFactorRedirectURLContainsChallengeWithoutSessionCredentials(t *testing.T) {
	redirect, err := twoFactorRedirectURL("https://frontend.example/callback?source=oauth2", "challenge-token", 300)
	if err != nil {
		t.Fatalf("twoFactorRedirectURL() error = %v", err)
	}
	parsed, err := url.Parse(redirect)
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	query := parsed.Query()
	if query.Get("source") != "oauth2" || query.Get("two_factor_required") != "true" ||
		query.Get("two_factor_challenge_token") != "challenge-token" ||
		query.Get("two_factor_challenge_expires_in") != "300" {
		t.Fatalf("redirect query = %v, want preserved source and TOTP challenge", query)
	}
	if query.Has("access_token") || query.Has("session_uuid") {
		t.Fatalf("redirect query leaked session credentials: %v", query)
	}
}
