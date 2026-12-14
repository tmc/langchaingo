// Package googleauth builds OAuth2 token sources for the Google AI and Vertex
// providers while restricting the accepted credential type.
//
// option.WithCredentialsJSON and option.WithCredentialsFile accept any
// credential type the Google auth libraries can parse. The helpers here accept
// only a service account key (type: service_account), which is useful when a
// caller loads credential JSON whose contents it does not fully control and
// wants to accept nothing but an inert key. See the security note on
// golang.org/x/oauth2/google/externalaccount for background on why a caller may
// wish to restrict the credential type.
//
// Pass the returned token source to the provider's WithTokenSource option.
package googleauth

import (
	"context"
	"fmt"
	"os"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
)

// CloudPlatformScope is the OAuth2 scope requested when the caller passes none.
const CloudPlatformScope = "https://www.googleapis.com/auth/cloud-platform"

// ServiceAccountTokenSourceFromJSON parses credentialsJSON as a Google service
// account key and returns a token source for it, returning an error for any
// other credential type (external_account, authorized_user,
// impersonated_service_account, and so on). Restricting to a service account
// key lets credentialsJSON come from a source the caller does not fully control.
func ServiceAccountTokenSourceFromJSON(
	ctx context.Context,
	credentialsJSON []byte,
	scopes ...string,
) (oauth2.TokenSource, error) {
	if len(scopes) == 0 {
		scopes = []string{CloudPlatformScope}
	}
	creds, err := google.CredentialsFromJSONWithTypeAndParams(
		ctx,
		credentialsJSON,
		google.ServiceAccount,
		google.CredentialsParams{Scopes: scopes},
	)
	if err != nil {
		return nil, fmt.Errorf("googleauth: credentials must be a service account key: %w", err)
	}
	return creds.TokenSource, nil
}

// ServiceAccountTokenSourceFromFile reads the file at path and validates its
// contents with ServiceAccountTokenSourceFromJSON. Only the file contents are
// checked to be a service account key; the caller is responsible for the path
// itself.
func ServiceAccountTokenSourceFromFile(
	ctx context.Context,
	path string,
	scopes ...string,
) (oauth2.TokenSource, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("googleauth: reading credentials file: %w", err)
	}
	return ServiceAccountTokenSourceFromJSON(ctx, data, scopes...)
}
