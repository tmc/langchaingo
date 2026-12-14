package googleauth

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"golang.org/x/oauth2/google"
)

func serviceAccountKeyJSON(t *testing.T) []byte {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
	b, err := json.Marshal(map[string]string{
		"type":         "service_account",
		"project_id":   "test-project",
		"private_key":  string(keyPEM),
		"client_email": "sa@test-project.iam.gserviceaccount.com",
		"token_uri":    "https://oauth2.googleapis.com/token",
	})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestServiceAccountTokenSourceFromJSON_AcceptsServiceAccount(t *testing.T) {
	ts, err := ServiceAccountTokenSourceFromJSON(context.Background(), serviceAccountKeyJSON(t))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if ts == nil {
		t.Fatal("expected a token source, got nil")
	}
}

// TestServiceAccountTokenSourceFromJSON_RejectsNonServiceAccount verifies that
// only service account keys are accepted and every other credential type is
// rejected.
func TestServiceAccountTokenSourceFromJSON_RejectsNonServiceAccount(t *testing.T) {
	cases := map[string]string{
		"external_account": `{
			"type": "external_account",
			"audience": "//iam.googleapis.com/projects/1/locations/global/workloadIdentityPools/p/providers/pr",
			"subject_token_type": "urn:ietf:params:oauth:token-type:jwt",
			"token_url": "https://sts.example.com/token",
			"credential_source": {"file": "/path/to/credential"}
		}`,
		"authorized_user": `{
			"type": "authorized_user",
			"client_id": "id",
			"client_secret": "secret",
			"refresh_token": "token"
		}`,
		"impersonated_service_account": `{
			"type": "impersonated_service_account",
			"service_account_impersonation_url": "https://example.com/impersonate",
			"source_credentials": {"type": "authorized_user"}
		}`,
	}
	for name, blob := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := ServiceAccountTokenSourceFromJSON(context.Background(), []byte(blob)); err == nil {
				t.Fatalf("expected %s credentials to be rejected, got nil error", name)
			}
		})
	}
}

func TestServiceAccountTokenSourceFromJSON_RejectsMalformed(t *testing.T) {
	if _, err := ServiceAccountTokenSourceFromJSON(context.Background(), []byte("not json")); err == nil {
		t.Fatal("expected error for malformed JSON")
	}
}

// TestServiceAccountTokenSourceFromJSON_DoesNotContactExternalAccountURLs
// confirms the helper refuses an external_account document, so the caller never
// receives a token source that would fetch the document's URLs.
//
// The fetch in the external account flow is lazy: it happens when the token
// source is used, not when the credentials are parsed. A test that only checked
// "no request was made" could therefore pass for the wrong reason, because
// nothing ever drove a fetch. The positive control closes that gap: it shows
// the same document, parsed by the unrestricted Google loader and then used,
// does reach the configured URL. The restricted helper returns an error
// instead, so there is no token source to use and the URL stays unreachable.
func TestServiceAccountTokenSourceFromJSON_DoesNotContactExternalAccountURLs(t *testing.T) {
	countingServer := func(t *testing.T) (string, *atomic.Int32) {
		t.Helper()
		var requests atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			requests.Add(1)
			w.WriteHeader(http.StatusInternalServerError)
		}))
		t.Cleanup(srv.Close)
		return srv.URL, &requests
	}

	externalAccountJSON := func(t *testing.T, base string) []byte {
		t.Helper()
		blob, err := json.Marshal(map[string]any{
			"type":               "external_account",
			"audience":           "//iam.googleapis.com/projects/0/locations/global/workloadIdentityPools/x/providers/x",
			"subject_token_type": "urn:ietf:params:oauth:token-type:jwt",
			"token_url":          base + "/token",
			"credential_source": map[string]any{
				"url":    base + "/source",
				"format": map[string]string{"type": "text"},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		return blob
	}

	// Positive control: prove the canary can fire. The unrestricted loader
	// accepts the document and, when the token source is used, fetches the
	// credential_source URL. The 500 the server returns fails Token(), but the
	// request still counts.
	t.Run("unrestricted loader reaches the URL when used", func(t *testing.T) {
		base, requests := countingServer(t)
		creds, err := google.CredentialsFromJSON(context.Background(), externalAccountJSON(t, base), CloudPlatformScope)
		if err != nil {
			t.Fatalf("unrestricted loader rejected the document at parse time: %v", err)
		}
		if _, err := creds.TokenSource.Token(); err == nil {
			t.Fatal("expected the stub server's 500 to fail the token fetch")
		}
		if requests.Load() == 0 {
			t.Fatal("positive control made no request: the test cannot detect a contact, so the assertion below would be meaningless")
		}
	})

	// The helper rejects the same document before returning a token source, so
	// the caller is left with nothing that could reach the URL.
	t.Run("restricted helper refuses before any contact", func(t *testing.T) {
		base, requests := countingServer(t)
		ts, err := ServiceAccountTokenSourceFromJSON(context.Background(), externalAccountJSON(t, base))
		if err == nil {
			t.Fatal("expected external_account credentials to be rejected")
		}
		if ts != nil {
			t.Fatal("expected a nil token source on rejection")
		}
		if n := requests.Load(); n != 0 {
			t.Fatalf("external_account credentials reached a URL: %d request(s)", n)
		}
	})
}
