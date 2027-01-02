package modules

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
	fixture "uniclog.io/sonoryx/apps/server/testsupport/modules"
	api "uniclog.io/sonoryx/sdk/modules"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func mockTransport(t *testing.T, f roundTripFunc) {
	t.Helper()
	old := http.DefaultTransport
	http.DefaultTransport = f
	t.Cleanup(func() { http.DefaultTransport = old })
}
func response(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}
}
func TestIndependentTelegramModuleProtocol(t *testing.T) {
	_, code := fixture.Files(t)
	engine := newEngine()
	defer engine.close()
	ctx := context.Background()
	settings := map[string]string{"token": "123456:" + strings.Repeat("a", 30), "chatId": "@channel", "template": "{user} & {server}"}
	e := join(1)
	result, err := engine.invoke(ctx, code, api.Invocation{Action: "deliver", Settings: settings, Event: &e})
	if err != nil {
		t.Fatal(err)
	}
	if result.Request == nil || result.Request.Method != "POST" || !strings.HasPrefix(result.Request.URL, "https://api.telegram.org/bot") {
		t.Fatal("module did not produce HTTP request")
	}
	var body map[string]string
	_ = json.Unmarshal([]byte(result.Request.Body), &body)
	if body["text"] != "<Alice> & Server" || len(body) != 2 {
		t.Fatalf("body: %v", body)
	}
	result, err = engine.invoke(ctx, code, api.Invocation{Action: "response", Settings: settings, Response: &api.HTTPResponse{Status: 429, Body: `{"ok":false,"error_code":429,"parameters":{"retry_after":25}}`}})
	if err != nil || result.OK || result.Error != "telegram_rate_limited" {
		t.Fatal("module rate limit classification failed")
	}
	if got := outbound(ctx, api.Manifest{Network: []string{"api.telegram.org"}}, &api.HTTPRequest{Method: "POST", URL: "https://localhost/secret"}); !got.NetworkError {
		t.Fatal("undeclared destination allowed")
	}
}
func TestGitHubRepositoryAndRedirectValidation(t *testing.T) {
	archive := telegramPackage(t)
	redirect := false
	mockTransport(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "api.github.com" {
			return response(200, `{"assets":[{"name":"telegram.zip","browser_download_url":"https://github.com/owner/repo/releases/download/v2/telegram.zip"}]}`), nil
		}
		if redirect {
			res := response(302, "")
			res.Header.Set("Location", "https://localhost/secret")
			return res, nil
		}
		return response(200, string(archive)), nil
	})
	prepared, err := preparePackage(context.Background(), api.Request{Action: "install", URL: "https://github.com/owner/repo"})
	if err != nil || len(prepared.Code) == 0 {
		t.Fatal(err)
	}
	redirect = true
	if _, err = downloadPackage(context.Background(), "https://github.com/owner/repo/releases/download/v2/telegram.zip"); err == nil {
		t.Fatal("redirect escaped GitHub")
	}
}
func TestWASMExecutionDeadline(t *testing.T) {
	// Minimal WASI command whose _start loops forever.
	code := []byte{0, 97, 115, 109, 1, 0, 0, 0, 1, 4, 1, 96, 0, 0, 3, 2, 1, 0, 7, 10, 1, 6, '_', 's', 't', 'a', 'r', 't', 0, 0, 10, 9, 1, 7, 0, 3, 64, 12, 0, 11, 11}
	e := newEngine()
	defer e.close()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := e.invoke(ctx, code, api.Invocation{Action: "probe"}); err == nil || err.Error() != "module_execution_failed" || ctx.Err() == nil {
		t.Fatalf("expected execution deadline, got %v", err)
	}
	if time.Since(start) > time.Second {
		t.Fatal("execution deadline not enforced")
	}
}
