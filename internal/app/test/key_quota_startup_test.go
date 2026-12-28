package test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"cpa-usage-keeper/internal/auth"
	"cpa-usage-keeper/internal/entities"
)

func TestStartupWiresViewerQuotaCapability(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		name := "disabled"
		if enabled {
			name = "enabled"
		}
		t.Run(name, func(t *testing.T) {
			cfg := testAppConfig(t)
			cfg.AppBasePath = "/keeper"
			cfg.AuthEnabled, cfg.APIKeyViewerQuotaEnabled = true, enabled
			application := newInitializedApp(t, cfg)
			key := entities.CPAAPIKey{ID: 42, APIKey: "fixture-key", CanViewIdentityDetail: true, CanRefreshQuota: true}
			file := entities.UsageIdentity{ID: 7, AuthType: entities.UsageIdentityAuthTypeCredential, Identity: "fixture-auth-index", Type: "claude", Name: "fixture-account"}
			grant := entities.CPAAPIKeyIdentity{CPAAPIKeyID: key.ID, UsageIdentityID: file.ID}
			for _, row := range []any{&key, &file, &grant} {
				if err := application.DB.Create(row).Error; err != nil {
					t.Fatal(err)
				}
			}
			store := auth.NewGormSessionStore(application.DB)
			for token, session := range map[string]auth.Session{
				"fixture-viewer": {Role: auth.RoleAPIKeyViewer, CPAAPIKeyID: 42, Source: auth.SessionSourceStandard, ExpiresAt: time.Now().Add(time.Hour)},
				"fixture-admin":  {Role: auth.RoleAdmin, Source: auth.SessionSourceStandard, ExpiresAt: time.Now().Add(time.Hour)},
			} {
				if err := store.Save(token, session); err != nil {
					t.Fatal(err)
				}
			}
			request := func(method, path, token string) *httptest.ResponseRecorder {
				r := httptest.NewRequest(method, cfg.AppBasePath+"/api/v1"+path, strings.NewReader(`{"auth_indexes":["fixture-auth-index"]}`))
				r.Header.Set("Content-Type", "application/json")
				r.Header.Set("X-CPA-Usage-Keeper-Request", "fetch")
				if token != "" {
					r.AddCookie(&http.Cookie{Name: "cpa_usage_keeper_session", Value: token})
				}
				response := httptest.NewRecorder()
				application.Router.ServeHTTP(response, r)
				return response
			}
			session := request(http.MethodGet, "/auth/session", "fixture-viewer")
			var body struct {
				APIKey struct {
					QuotaEnabled   bool `json:"quota_enabled"`
					HasCredentials bool `json:"has_credentials"`
				} `json:"api_key"`
			}
			if session.Code != http.StatusOK || json.Unmarshal(session.Body.Bytes(), &body) != nil || body.APIKey.QuotaEnabled != enabled || body.APIKey.HasCredentials {
				t.Fatalf("capability after v2 initialization: %d %s", session.Code, session.Body.String())
			}
			want := http.StatusForbidden
			if enabled {
				want = http.StatusOK
			}
			for token, status := range map[string]int{"fixture-viewer": want, "fixture-admin": http.StatusOK, "": http.StatusUnauthorized} {
				if response := request(http.MethodGet, "/quotas", token); response.Code != status {
					t.Fatalf("token=%q quota access: %d %s, want %d", token, response.Code, response.Body.String(), status)
				}
			}

			for _, route := range []struct{ method, path, token string }{
				{http.MethodGet, "/key-credentials/page", "fixture-viewer"},
				{http.MethodGet, "/key-credentials/7", "fixture-viewer"},
				{http.MethodGet, "/key-credentials/7/requests", "fixture-viewer"},
				{http.MethodPost, "/key-credentials/quota/cache", "fixture-viewer"},
				{http.MethodPost, "/key-credentials/quota/refresh", "fixture-viewer"},
				{http.MethodGet, "/usage/api-keys/42/credential-access", "fixture-admin"},
			} {
				if response := request(route.method, route.path, route.token); response.Code != http.StatusNotFound {
					t.Errorf("%s %s: %d %s", route.method, route.path, response.Code, response.Body.String())
				}
			}
			settings := request(http.MethodGet, "/usage/api-keys/settings", "fixture-admin")
			if settings.Code != http.StatusOK || !strings.Contains(settings.Body.String(), `"id":"42"`) ||
				strings.Contains(settings.Body.String(), `"canViewDetail"`) || strings.Contains(settings.Body.String(), `"canRefreshQuota"`) {
				t.Fatalf("API key settings exposed credential permissions: %d %s", settings.Code, settings.Body.String())
			}
		})
	}
}
