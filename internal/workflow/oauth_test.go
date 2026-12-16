package workflow

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

// tokenBodyOfSize returns a well-formed token response JSON document of
// exactly n bytes, padded with an extra field, so that only its size can make
// fetchToken reject it.
func tokenBodyOfSize(t *testing.T, n int) []byte {
	t.Helper()
	const prefix = `{"access_token":"tok","token_type":"Bearer","expires_in":3600,"pad":"`
	const suffix = `"}`
	padLen := n - len(prefix) - len(suffix)
	if padLen < 0 {
		t.Fatalf("size %d is too small for a token body", n)
	}
	return []byte(prefix + strings.Repeat("a", padLen) + suffix)
}

func serveTokenBody(t *testing.T, status int, body []byte) OAuthConfig {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write(body)
	}))
	t.Cleanup(srv.Close)
	return OAuthConfig{TokenURL: srv.URL, ClientID: "c", ClientSecret: "s"}
}

// TestOAuthTokenResponseBounded proves the token endpoint response is read
// through a size cap on both the success and the error path, and that an
// oversized body yields a clear error instead of being parsed or quoted.
func TestOAuthTokenResponseBounded(t *testing.T) {
	limit := strconv.Itoa(maxTokenResponseBytes)

	t.Run("oversized success body is rejected", func(t *testing.T) {
		config := serveTokenBody(t, http.StatusOK, tokenBodyOfSize(t, maxTokenResponseBytes+1))
		token, err := NewOAuthTokenManager().GetToken(config)
		if err == nil {
			t.Fatalf("expected an error for a body over %d bytes, got token of len %d", maxTokenResponseBytes, len(token))
		}
		if !strings.Contains(err.Error(), "larger than "+limit+" bytes") {
			t.Errorf("error does not name the size cap: %v", err)
		}
	})

	t.Run("oversized error body is rejected", func(t *testing.T) {
		config := serveTokenBody(t, http.StatusBadRequest, []byte(strings.Repeat("e", 2*maxTokenResponseBytes)))
		_, err := NewOAuthTokenManager().GetToken(config)
		if err == nil {
			t.Fatal("expected an error for a 400 response")
		}
		if !strings.Contains(err.Error(), "400") || !strings.Contains(err.Error(), "larger than "+limit+" bytes") {
			t.Errorf("error does not name the status and size cap: %v", err)
		}
		if len(err.Error()) > 1024 {
			t.Errorf("error quotes the oversized body: len=%d", len(err.Error()))
		}
	})

	t.Run("body of exactly the cap is accepted", func(t *testing.T) {
		config := serveTokenBody(t, http.StatusOK, tokenBodyOfSize(t, maxTokenResponseBytes))
		token, err := NewOAuthTokenManager().GetToken(config)
		if err != nil {
			t.Fatalf("body of exactly %d bytes rejected: %v", maxTokenResponseBytes, err)
		}
		if token != "tok" {
			t.Errorf("token = %q, want %q", token, "tok")
		}
	})

	t.Run("long error body is quoted only up to maxErrorBodyBytes", func(t *testing.T) {
		config := serveTokenBody(t, http.StatusBadRequest, []byte(strings.Repeat("e", maxErrorBodyBytes+100)))
		_, err := NewOAuthTokenManager().GetToken(config)
		if err == nil {
			t.Fatal("expected an error for a 400 response")
		}
		if !strings.HasSuffix(err.Error(), "...(truncated)") {
			t.Errorf("long error body not marked truncated: %.80q", err.Error())
		}
		if strings.Count(err.Error(), "e") > maxErrorBodyBytes+10 {
			t.Errorf("error quotes more than %d bytes of the body: len=%d", maxErrorBodyBytes, len(err.Error()))
		}
	})
}
