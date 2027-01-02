package modules

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"
	"github.com/tetratelabs/wazero/sys"
	"uniclog.io/sonoryx/internal/network"
	api "uniclog.io/sonoryx/sdk/modules"
)

type engine struct{ cache wazero.CompilationCache }

func newEngine() *engine { return &engine{cache: wazero.NewCompilationCache()} }
func (e *engine) close() { _ = e.cache.Close(context.Background()) }

type limitedOutput struct{ bytes.Buffer }

func (b *limitedOutput) Write(p []byte) (int, error) {
	if b.Len()+len(p) > 64<<10 {
		return 0, errors.New("module_output_limit")
	}
	return b.Buffer.Write(p)
}

var resultCode = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)

func (e *engine) invoke(ctx context.Context, code []byte, input api.Invocation) (api.Result, error) {
	parent := ctx
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	config := wazero.NewRuntimeConfig().WithMemoryLimitPages(2048).WithCloseOnContextDone(true).WithCompilationCache(e.cache)
	runtime := wazero.NewRuntimeWithConfig(ctx, config)
	defer runtime.Close(context.Background())
	if _, err := wasi_snapshot_preview1.Instantiate(ctx, runtime); err != nil {
		return api.Result{}, errors.New("module_runtime_failed")
	}
	input.APIVersion = api.APIVersion
	data, err := json.Marshal(input)
	if err != nil {
		return api.Result{}, errors.New("module_input_failed")
	}
	var output limitedOutput
	compiled, err := runtime.CompileModule(ctx, code)
	if err != nil {
		return api.Result{}, errors.New("invalid_module_wasm")
	}
	// The engine-owned compilation cache retains code across invocations.
	// Closing CompiledModule here would evict it on every event.
	ctx, stopExecution := context.WithTimeout(parent, 3*time.Second)
	defer stopExecution()
	module, err := runtime.InstantiateModule(ctx, compiled, wazero.NewModuleConfig().WithStdin(bytes.NewReader(data)).WithStdout(&output).WithStderr(io.Discard).WithSysWalltime().WithSysNanotime().WithRandSource(rand.Reader))
	if module != nil {
		defer module.Close(context.Background())
	}
	var exit *sys.ExitError
	if err != nil && !(errors.As(err, &exit) && exit.ExitCode() == 0) {
		return api.Result{}, errors.New("module_execution_failed")
	}
	// Older v2 packages may include delivery hints. Accept them without
	// scheduling another attempt or delaying unrelated modules.
	var result struct {
		api.Result
		RetryAfterSeconds json.RawMessage `json:"retryAfterSeconds"`
		Permanent         json.RawMessage `json:"permanent"`
	}
	d := json.NewDecoder(&output)
	d.DisallowUnknownFields()
	if d.Decode(&result) != nil || d.Decode(new(any)) != io.EOF || result.APIVersion != api.APIVersion {
		return api.Result{}, errors.New("invalid_module_response")
	}
	if result.Error != "" && !resultCode.MatchString(result.Error) {
		return api.Result{}, errors.New("invalid_module_response")
	}
	// Error messages are machine codes only, and may not echo saved secrets.
	for _, secret := range input.Settings {
		if secret != "" && strings.Contains(result.Error, secret) {
			result.Error = "module_failed"
		}
	}
	return result.Result, nil
}

// outbound performs the module's requested HTTP call, without exposing raw URL
// errors (which may contain secrets). Direct sockets and redirects are denied.
func outbound(ctx context.Context, manifest api.Manifest, request *api.HTTPRequest) api.HTTPResponse {
	failed := api.HTTPResponse{NetworkError: true}
	if request == nil || len(request.Body) > 64<<10 || len(request.URL) > 4096 || len(request.Headers) > 16 {
		return failed
	}
	u, err := url.Parse(request.URL)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" || u.Fragment != "" {
		return failed
	}
	allowed := false
	for _, host := range manifest.Network {
		if u.Host == host {
			allowed = true
		}
	}
	if !allowed {
		return failed
	}
	switch request.Method {
	case "GET", "POST", "PUT", "PATCH", "DELETE":
	default:
		return failed
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, request.Method, request.URL, strings.NewReader(request.Body))
	if err != nil {
		return failed
	}
	for key, value := range request.Headers {
		if len(key) > 128 || len(value) > 4096 {
			return failed
		}
		switch strings.ToLower(key) {
		case "host", "connection", "transfer-encoding", "content-length", "proxy-authorization":
			return failed
		}
		req.Header.Set(key, value)
	}
	dialer := &net.Dialer{Timeout: 10 * time.Second, Control: func(_, address string, _ syscall.RawConn) error {
		addr, err := netip.ParseAddrPort(address)
		if err != nil || !network.IsPublic(addr.Addr()) {
			return errors.New("module_private_network_denied")
		}
		return nil
	}}
	transport := &http.Transport{DialContext: dialer.DialContext, TLSHandshakeTimeout: 10 * time.Second}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return failed
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, (64<<10)+1))
	if err != nil || len(body) > 64<<10 {
		return failed
	}
	return api.HTTPResponse{Status: res.StatusCode, Body: string(body)}
}
