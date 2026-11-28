// Copyright © 2023 Ory Corp
// SPDX-License-Identifier: Apache-2.0

package oidc_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v4"
	"github.com/ory/herodot"
	"github.com/ory/kratos/driver"
	"github.com/ory/kratos/driver/config"
	"github.com/ory/kratos/pkg"
	"github.com/ory/kratos/selfservice/strategy/oidc"
	"github.com/rakutentech/jwk-go/jwk"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ory/kratos/selfservice/flow/login"
	"github.com/ory/kratos/x"
)

func makeOIDCClaims() json.RawMessage {
	claims, _ := json.Marshal(map[string]interface{}{
		"id_token": map[string]interface{}{
			"email": map[string]bool{
				"essential": true,
			},
			"email_verified": map[string]bool{
				"essential": true,
			},
		},
	})
	return claims
}

func makeAuthCodeURL(t *testing.T, r *login.Flow, reg *driver.RegistryDefault) string {
	p := oidc.NewProviderGenericOIDC(&oidc.Configuration{
		Provider:        "generic",
		ID:              "valid",
		ClientID:        "client",
		ClientSecret:    "secret",
		IssuerURL:       "https://accounts.google.com",
		Mapper:          "file://./stub/hydra.schema.json",
		RequestedClaims: makeOIDCClaims(),
	}, reg)
	c, err := p.(oidc.OAuth2Provider).OAuth2(context.Background())
	require.NoError(t, err)
	return c.AuthCodeURL("state", p.(oidc.OAuth2Provider).AuthCodeURLOptions(r)...)
}

func TestProviderGenericOIDC_NonceValidation(t *testing.T) {
	for _, tc := range []struct {
		name         string
		requireNonce bool
		nonce        string
		skip         bool
	}{
		{name: "required nonce", requireNonce: true},
		{name: "optional missing nonce", skip: true},
		{name: "optional present nonce", nonce: "nonce"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := oidc.NewProviderGenericOIDC(&oidc.Configuration{RequireNonce: tc.requireNonce}, nil)
			skipper, ok := p.(oidc.NonceValidationSkipper)
			require.True(t, ok)
			assert.Equal(t, tc.skip, skipper.CanSkipNonce(&oidc.Claims{Nonce: tc.nonce}))
		})
	}
}

func TestProviderGenericOIDC_IDToken(t *testing.T) {
	var issuer string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			assert.NoError(t, json.NewEncoder(w).Encode(map[string]string{
				"issuer": issuer, "jwks_uri": issuer + "/keys",
			}))
		case "/keys":
			_, err := w.Write(publicJWKS)
			assert.NoError(t, err)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	issuer = server.URL

	key := &jwk.KeySpec{}
	require.NoError(t, json.Unmarshal(rawKey, key))
	_, reg := pkg.NewVeryFastRegistryWithoutDB(t)
	provider := oidc.NewProviderGenericOIDC(&oidc.Configuration{
		ClientID: "client", IssuerURL: issuer, RequireNonce: true,
	}, reg)
	strategy := &oidc.Strategy{}

	for _, tc := range []struct {
		name, audience, tokenNonce, requestNonce string
		expiry                                   time.Time
		wantErr                                  string
	}{
		{name: "valid", audience: "client", tokenNonce: "nonce", requestNonce: "nonce", expiry: time.Now().Add(time.Hour)},
		{name: "wrong audience", audience: "other", tokenNonce: "nonce", requestNonce: "nonce", expiry: time.Now().Add(time.Hour), wantErr: "Could not verify id_token"},
		{name: "expired", audience: "client", tokenNonce: "nonce", requestNonce: "nonce", expiry: time.Now().Add(-time.Hour), wantErr: "Could not verify id_token"},
		{name: "missing token nonce", audience: "client", requestNonce: "nonce", expiry: time.Now().Add(time.Hour), wantErr: "No nonce was included"},
		{name: "missing request nonce", audience: "client", tokenNonce: "nonce", expiry: time.Now().Add(time.Hour), wantErr: "No nonce was provided"},
		{name: "mismatched nonce", audience: "client", tokenNonce: "nonce", requestNonce: "other", expiry: time.Now().Add(time.Hour), wantErr: "supplied nonce does not match"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			claims := jwt.MapClaims{"iss": issuer, "sub": "user", "aud": tc.audience, "exp": tc.expiry.Unix()}
			if tc.tokenNonce != "" {
				claims["nonce"] = tc.tokenNonce
			}
			token := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
			token.Header["kid"] = key.KeyID
			signed, err := token.SignedString(key.Key)
			require.NoError(t, err)
			result, err := strategy.ProcessIDToken(httptest.NewRequest(http.MethodPost, "/", nil), provider, signed, tc.requestNonce)
			if tc.wantErr != "" {
				var responseErr *herodot.DefaultError
				require.ErrorAs(t, err, &responseErr)
				require.Contains(t, responseErr.Reason(), tc.wantErr)
				return
			}
			require.NoError(t, err)
			require.Equal(t, "user", result.Subject)
			require.Equal(t, tc.tokenNonce, result.Nonce)
		})
	}
}

func TestProviderGenericOIDC_AddAuthCodeURLOptions(t *testing.T) {
	ctx := context.Background()
	conf, reg := pkg.NewFastRegistryWithMocks(t)
	conf.MustSet(ctx, config.ViperKeyPublicBaseURL, "https://ory.sh")
	t.Run("case=redirectURI is public base url", func(t *testing.T) {
		r := &login.Flow{ID: x.NewUUID(), Refresh: true}
		actual, err := url.ParseRequestURI(makeAuthCodeURL(t, r, reg))
		require.NoError(t, err)
		assert.Contains(t, actual.Query().Get("redirect_uri"), "https://ory.sh")
	})

	t.Run("case=redirectURI is public base url", func(t *testing.T) {
		conf.MustSet(ctx, config.ViperKeyOIDCBaseRedirectURL, "https://example.org")
		t.Cleanup(func() {
			conf.MustSet(ctx, config.ViperKeyOIDCBaseRedirectURL, nil)
		})
		r := &login.Flow{ID: x.NewUUID(), Refresh: true}
		actual, err := url.ParseRequestURI(makeAuthCodeURL(t, r, reg))
		require.NoError(t, err)
		assert.Contains(t, actual.Query().Get("redirect_uri"), "https://example.org")
	})

	t.Run("case=expect prompt to be login with forced flag", func(t *testing.T) {
		r := &login.Flow{
			ID:      x.NewUUID(),
			Refresh: true,
		}
		assert.Contains(t, makeAuthCodeURL(t, r, reg), "prompt=login")
	})

	t.Run("case=expect prompt to not be login without forced flag", func(t *testing.T) {
		r := &login.Flow{
			ID: x.NewUUID(),
		}
		assert.NotContains(t, makeAuthCodeURL(t, r, reg), "prompt=login")
	})

	t.Run("case=expect requested claims to be set", func(t *testing.T) {
		r := &login.Flow{
			ID: x.NewUUID(),
		}
		assert.Contains(t, makeAuthCodeURL(t, r, reg), "claims="+url.QueryEscape(string(makeOIDCClaims())))
	})
}
