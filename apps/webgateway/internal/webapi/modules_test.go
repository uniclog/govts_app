package webapi

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"uniclog.io/sonoryx/apps/webgateway/internal/config"
)

func TestModuleOrigin(t *testing.T) {
	const origin = "https://gateway.example"
	gateway := New(config.Config{Origin: origin}, nil)
	// Without a session, 401 means the request passed the Origin check.
	for _, tc := range []struct {
		name    string
		method  string
		origins []string
		want    int
	}{
		{"GET without Origin", http.MethodGet, nil, http.StatusUnauthorized},
		{"GET same origin", http.MethodGet, []string{origin}, http.StatusUnauthorized},
		{"GET foreign origin", http.MethodGet, []string{"https://other.example"}, http.StatusForbidden},
		{"GET duplicate Origin", http.MethodGet, []string{origin, origin}, http.StatusForbidden},
		{"POST without Origin", http.MethodPost, nil, http.StatusForbidden},
		{"POST same origin", http.MethodPost, []string{origin}, http.StatusUnauthorized},
		{"POST foreign origin", http.MethodPost, []string{"https://other.example"}, http.StatusForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(tc.method, origin+"/api/admin/modules", nil)
			for _, value := range tc.origins {
				r.Header.Add("Origin", value)
			}
			w := httptest.NewRecorder()
			gateway.ServeHTTP(w, r)
			if w.Code != tc.want {
				t.Fatalf("got %d, want %d: %s", w.Code, tc.want, w.Body)
			}
		})
	}
}
