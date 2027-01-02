package modules

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"time"

	api "uniclog.io/sonoryx/sdk/modules"
	"uniclog.io/sonoryx/sdk/subscribe"
)

var identifier = regexp.MustCompile(`^[a-z][a-z0-9-]{0,47}$`)
var fieldKey = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_]{0,47}$`)
var version = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)
var domainName = regexp.MustCompile(`^[a-z0-9]([a-z0-9.-]*[a-z0-9])?\.[a-z]{2,}$`)

type bundle struct {
	Manifest api.Manifest
	Code     []byte
	Digest   string
	CodeHash string
}

func readPackage(data []byte) (bundle, error) {
	var b bundle
	if len(data) == 0 || len(data) > api.MaxPackageBytes {
		return b, errors.New("invalid_package_size")
	}
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil || len(z.File) != 2 {
		return b, errors.New("package_requires_manifest_and_wasm")
	}
	files := map[string][]byte{}
	for _, f := range z.File {
		limit := int64(32 << 10)
		if f.Name == "module.wasm" {
			limit = api.MaxWASMBytes
		} else if f.Name != "manifest.json" {
			return b, errors.New("invalid_package_file")
		}
		if !f.Mode().IsRegular() || f.UncompressedSize64 > uint64(limit) || files[f.Name] != nil {
			return b, errors.New("invalid_package_file")
		}
		r, err := f.Open()
		if err != nil {
			return b, errors.New("invalid_package_file")
		}
		body, readErr := io.ReadAll(io.LimitReader(r, limit+1))
		_ = r.Close()
		if readErr != nil || int64(len(body)) > limit {
			return b, errors.New("invalid_package_file")
		}
		files[f.Name] = body
	}
	d := json.NewDecoder(bytes.NewReader(bytes.TrimPrefix(files["manifest.json"], []byte{0xef, 0xbb, 0xbf})))
	d.DisallowUnknownFields()
	if d.Decode(&b.Manifest) != nil || d.Decode(new(any)) != io.EOF {
		return b, errors.New("invalid_package_manifest")
	}
	if err = validateManifest(b.Manifest); err != nil {
		return b, err
	}
	b.Code = files["module.wasm"]
	if len(b.Code) < 8 || !bytes.Equal(b.Code[:8], []byte{0, 97, 115, 109, 1, 0, 0, 0}) {
		return b, errors.New("invalid_module_wasm")
	}
	digest := sha256.Sum256(data)
	b.Digest = hex.EncodeToString(digest[:])
	codeHash := sha256.Sum256(b.Code)
	b.CodeHash = hex.EncodeToString(codeHash[:])
	return b, nil
}
func validateManifest(m api.Manifest) error {
	if len(m.Errors) > 32 {
		return errors.New("invalid_module_errors")
	}
	for code, label := range m.Errors {
		if !resultCode.MatchString(code) || len(label) > 256 {
			return errors.New("invalid_module_errors")
		}
	}
	if m.APIVersion != api.APIVersion || m.Runtime != "wasi-command-v1" || m.Entrypoint != "module.wasm" || !identifier.MatchString(m.ID) || !version.MatchString(m.Version) || len(m.Version) > 32 || strings.TrimSpace(m.Name) == "" || len(m.Name) > 128 || len(m.Fields) > 32 || len(m.Events) == 0 || len(m.Events) > 9 || len(m.Network) > 8 {
		return errors.New("unsupported_module_manifest")
	}
	for _, kind := range m.Events {
		switch kind {
		case subscribe.ParticipantJoined, subscribe.ParticipantLeft, subscribe.ParticipantMoved, subscribe.ParticipantAudio, subscribe.ParticipantPresence, subscribe.ScreenStreamStarted, subscribe.ScreenStreamStopped, subscribe.ChannelUpdated, subscribe.ChannelDeleted:
		default:
			return errors.New("unsupported_module_event")
		}
	}
	keys := map[string]bool{}
	for _, f := range m.Fields {
		if !fieldKey.MatchString(f.Key) || keys[f.Key] || len(f.Label) > 128 || strings.TrimSpace(f.Label) == "" || len(f.Default) > 4096 {
			return errors.New("invalid_module_field")
		}
		keys[f.Key] = true
		switch f.Kind {
		case "secret":
			if f.Default != "" {
				return errors.New("invalid_module_field")
			}
		case "text", "textarea":
		default:
			return errors.New("invalid_module_field")
		}
	}
	for _, host := range m.Network {
		if !domainName.MatchString(host) || len(host) > 253 || strings.Contains(host, "..") || strings.HasSuffix(host, ".local") {
			return errors.New("invalid_module_network")
		}
		if _, err := netip.ParseAddr(host); err == nil {
			return errors.New("invalid_module_network")
		}
	}
	return nil
}

// Only GitHub-owned HTTPS endpoints are allowed, including every redirect.
// No credentials or arbitrary URLs from a package are ever used.
func githubURL(u *url.URL) bool {
	if u.Scheme != "https" || u.User != nil || u.Port() != "" {
		return false
	}
	switch u.Host {
	case "github.com", "api.github.com", "release-assets.githubusercontent.com", "objects.githubusercontent.com":
		return true
	}
	return false
}

func downloadPackage(ctx context.Context, address string) ([]byte, error) {
	u, err := url.Parse(address)
	if err != nil || !githubURL(u) || u.Host != "github.com" || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("invalid_github_release_url")
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	client := &http.Client{Timeout: 45 * time.Second, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if len(via) >= 5 || !githubURL(r.URL) {
			return errors.New("invalid_github_redirect")
		}
		return nil
	}}
	get := func(address string, limit int64) ([]byte, error) {
		req, err := http.NewRequestWithContext(ctx, "GET", address, nil)
		if err != nil {
			return nil, errors.New("github_download_failed")
		}
		req.Header.Set("User-Agent", "Sonoryx-modules")
		res, err := client.Do(req)
		if err != nil {
			return nil, errors.New("github_download_failed")
		}
		defer res.Body.Close()
		if res.StatusCode != 200 {
			return nil, errors.New("github_download_failed")
		}
		b, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
		if err != nil || int64(len(b)) > limit {
			return nil, errors.New("github_response_too_large")
		}
		return b, nil
	}
	if len(parts) == 2 && identifier.MatchString(strings.ToLower(parts[0])) && regexp.MustCompile(`^[A-Za-z0-9_.-]+$`).MatchString(parts[1]) {
		b, err := get("https://api.github.com/repos/"+parts[0]+"/"+parts[1]+"/releases/latest", 1<<20)
		if err != nil {
			return nil, err
		}
		var release struct {
			Assets []struct {
				Name string `json:"name"`
				URL  string `json:"browser_download_url"`
			} `json:"assets"`
		}
		if json.Unmarshal(b, &release) != nil {
			return nil, errors.New("github_release_invalid")
		}
		address = ""
		for _, asset := range release.Assets {
			if strings.HasSuffix(asset.Name, ".zip") {
				if address != "" {
					return nil, errors.New("github_release_choose_zip_url")
				}
				address = asset.URL
			}
		}
		if address == "" {
			return nil, errors.New("github_release_has_no_zip")
		}
		u, err = url.Parse(address)
		if err != nil || !githubURL(u) || u.Host != "github.com" {
			return nil, errors.New("invalid_github_release_url")
		}
	} else if len(parts) < 6 || parts[2] != "releases" || (parts[3] != "download" && !(parts[3] == "latest" && parts[4] == "download")) || !strings.HasSuffix(u.Path, ".zip") {
		return nil, errors.New("invalid_github_release_url")
	}
	return get(address, api.MaxPackageBytes)
}
