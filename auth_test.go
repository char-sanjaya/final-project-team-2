package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRequireRoleChecksBearerAndActorRole(t *testing.T) {
	app := &application{auth: map[string]identity{
		"donor-secret": {role: roleDonor, id: "donor-1"},
		"org-secret":   {role: roleOrganization, id: "org-1"},
	}}
	handler := app.requireRole(roleDonor, func(w http.ResponseWriter, _ *http.Request, actor identity) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(actor.id))
	})

	tests := []struct {
		name       string
		authHeader string
		wantStatus int
		wantBody   string
	}{
		{name: "authorized actor", authHeader: "Bearer donor-secret", wantStatus: http.StatusOK, wantBody: "donor-1"},
		{name: "wrong role", authHeader: "Bearer org-secret", wantStatus: http.StatusForbidden},
		{name: "missing token", wantStatus: http.StatusUnauthorized},
		{name: "wrong scheme", authHeader: "Basic donor-secret", wantStatus: http.StatusUnauthorized},
		{name: "unknown token", authHeader: "Bearer not-configured", wantStatus: http.StatusUnauthorized},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, "/", nil)
			if test.authHeader != "" {
				request.Header.Set("Authorization", test.authHeader)
			}
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != test.wantStatus {
				t.Fatalf("status = %d, want %d", response.Code, test.wantStatus)
			}
			if test.wantBody != "" && response.Body.String() != test.wantBody {
				t.Fatalf("body = %q, want %q", response.Body.String(), test.wantBody)
			}
		})
	}
}
