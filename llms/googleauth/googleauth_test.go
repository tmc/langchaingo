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
// confirms a rejected external_account document is refused before any of its
// URLs are contacted: the credential type is checked before the credential is
// constructed, so neither token_url nor credential_source is fetched.
func TestServiceAccountTokenSourceFromJSON_DoesNotContactExternalAccountURLs(t *testing.T) {
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)

	blob, err := json.Marshal(map[string]any{
		"type":               "external_account",
		"audience":           "//iam.googleapis.com/projects/0/locations/global/workloadIdentityPools/x/providers/x",
		"subject_token_type": "urn:ietf:params:oauth:token-type:jwt",
		"token_url":          srv.URL + "/token",
		"credential_source": map[string]any{
			"url":    srv.URL + "/source",
			"format": map[string]string{"type": "text"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ServiceAccountTokenSourceFromJSON(context.Background(), blob); err == nil {
		t.Fatal("expected external_account credentials to be rejected")
	}
	if n := requests.Load(); n != 0 {
		t.Fatalf("external_account credentials reached a URL: %d request(s)", n)
	}
}
