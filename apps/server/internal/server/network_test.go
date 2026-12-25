package server

import (
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"uniclog.io/sonoryx/apps/server/internal/persist"
	"uniclog.io/sonoryx/apps/server/internal/voice"
	"uniclog.io/sonoryx/internal/identity"
	"uniclog.io/sonoryx/internal/network"
	"uniclog.io/sonoryx/internal/network/client"
	"uniclog.io/sonoryx/internal/network/node"
	"uniclog.io/sonoryx/internal/network/wire"
)

func runConfig(t *testing.T, enabled bool) RunConfig {
	t.Helper()
	udpConn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	tcp, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer udpConn.Close()
	defer tcp.Close()
	directory := t.TempDir()
	networkConfig := NetworkConfig{Enabled: enabled}
	if enabled { // instead of the built-in list: tests must not enter the real network
		networkConfig.Bootstraps = []network.Relay{{Addr: "127.0.0.1:1", ID: network.ID{1}}}
	}
	return RunConfig{
		Version: "1.0.0", DatabasePath: filepath.Join(directory, "server.db"),
		VoiceIdentityPath: filepath.Join(directory, "voice.seed"), MediaIdentity: filepath.Join(directory, "media"),
		VoicePort: udpConn.LocalAddr().(*net.UDPAddr).Port, MediaPort: tcp.Addr().(*net.TCPAddr).Port,
		MediaMinPort: 21400, MediaMaxPort: 21410, MaxSessions: 10,
		VoiceReserves: VoiceReserveConfig{RecipientKiB: 128, GlobalKiB: 8192, ControlRecipientKiB: 64, ControlGlobalKiB: 4096},
		Network:       networkConfig,
	}
}

// startServer runs a whole server and returns the address of its HTTPS port
// and a function that stops it.
func startServer(t *testing.T, config RunConfig) (string, func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	stopped := make(chan error, 1)
	go func() { stopped <- Run(ctx, config) }()
	addr := fmt.Sprintf("127.0.0.1:%d", config.MediaPort)
	deadline := time.Now().Add(10 * time.Second)
	for {
		conn, err := net.Dial("tcp", addr)
		if err == nil {
			conn.Close()
			break
		}
		select {
		case err := <-stopped:
			cancel()
			t.Fatalf("the server did not start: %v", err)
		case <-time.After(10 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			cancel()
			t.Fatal("the server does not listen")
		}
	}
	return addr, func() {
		cancel()
		select {
		case err := <-stopped:
			if err != nil {
				t.Errorf("the server stopped with %v", err)
			}
		case <-time.After(4 * time.Second):
			t.Error("the server does not stop")
		}
	}
}

func status(t *testing.T, method, url string) int {
	t.Helper()
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}, Timeout: 5 * time.Second}
	defer client.CloseIdleConnections()
	request, err := http.NewRequestWithContext(t.Context(), method, url, strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	return response.StatusCode
}

func TestServerTakesPartInTheNetwork(t *testing.T) {
	config := runConfig(t, true)
	addr, stop := startServer(t, config)
	key, err := identity.LoadOrCreate(config.VoiceIdentityPath)
	if err != nil {
		t.Fatal(err)
	}
	_, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	other, err := node.New(node.Config{Key: private, Relays: []network.Relay{{Addr: addr, ID: network.PublicID(key)}}})
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	other.Start()
	deadline := time.Now().Add(5 * time.Second)
	for len(other.Peers()) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the servers did not connect")
		}
		time.Sleep(5 * time.Millisecond)
	}
	// Screen sharing keeps the rest of the port.
	if got := status(t, http.MethodPost, "https://"+addr+"/media/capabilities"); got != http.StatusUnauthorized {
		t.Errorf("media without a session: status %d", got)
	}
	// The open connection must not hold the server when it stops.
	stop()
	if _, err := os.Stat(filepath.Join(filepath.Dir(config.DatabasePath), "sonoryx-network.json")); err == nil {
		t.Error("a server without an address was saved")
	}
}

func TestPersonalMessagesNeedAnAccount(t *testing.T) {
	config := runConfig(t, true)
	config.Network.Discovery, config.Network.Mailbox = true, true
	addr, stop := startServer(t, config)
	defer stop()
	key, err := identity.LoadOrCreate(config.VoiceIdentityPath)
	if err != nil {
		t.Fatal(err)
	}
	_, account, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	keys, err := network.DeriveChatKeys(account.Seed())
	if err != nil {
		t.Fatal(err)
	}
	conn, err := client.Dial(t.Context(), network.Relay{Addr: addr, ID: network.PublicID(key)}, keys, 0, client.Events{})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if !conn.Server.Has(network.RoleDiscovery) || !conn.Server.Has(network.RoleMailbox) {
		t.Errorf("roles %v", conn.Server.Roles)
	}
	if _, err := conn.Attach(t.Context(), account); !client.IsCode(err, wire.CodeNoAccount) {
		t.Errorf("attached without an account: %v", err)
	}
}

func TestNetworkPanel(t *testing.T) {
	free, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := free.Addr().String()
	free.Close()
	config := runConfig(t, true)
	config.Network.PanelAddress = address
	_, stop := startServer(t, config)
	var response *http.Response
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if response, err = http.Get("http://" + address + "/events"); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal(err)
		}
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Errorf("status %d", response.StatusCode)
	}
	stop() // an open page must not hold the server

	config = runConfig(t, true)
	config.Network.PanelAddress = "0.0.0.0:0"
	if err := Run(t.Context(), config); err == nil || !strings.Contains(err.Error(), "local address") {
		t.Errorf("the panel is open to everyone: %v", err)
	}
}

func TestConsoleShowsTheNetwork(t *testing.T) {
	var output strings.Builder
	console := NewConsole(voice.NewHub(), strings.NewReader(""), &output, ConsoleInfo{})
	if err := console.Execute("network"); err != nil || !strings.Contains(output.String(), "-network") {
		t.Errorf("without the network: %q, %v", output.String(), err)
	}
	output.Reset()
	store, err := persist.Open(filepath.Join(t.TempDir(), "server.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	account, err := store.FindOrCreateAccount(t.Context(), [32]byte{7}, "Ann")
	if err != nil {
		t.Fatal(err)
	}
	_, private, _ := ed25519.GenerateKey(nil)
	part, err := node.New(node.Config{
		Key: private, Discovery: true, StorePath: filepath.Join(t.TempDir(), "network.db"),
		Account: func(context.Context, network.ID) (bool, bool, error) { return true, false, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer part.Close()
	console = NewConsole(voice.NewHub(), strings.NewReader(""), &output, ConsoleInfo{}, store)
	console.SetNetwork(part)
	contact, server := network.FormatContact(network.ID{8}), network.ID{9}.String()
	relay := network.Relay{Addr: "example.org:1", ID: network.ID{9}}.String()
	for _, step := range []struct{ command, want string }{
		{"network", "waiting to be sent: 0"},
		{"network check", "error: "},
		{"network users", "nobody uses"},
		{"network blocked", "nothing is blocked"},
		{fmt.Sprintf("network block %d", account.ID), "blocked: the user"},
		{"network block " + contact, "blocked: the user"},
		{"network block " + server, "blocked: this server"},
		{"network blocked", "\"Ann\""},
		{"network blocked", contact},
		{"network blocked", server},
		{"network unblock " + relay, "unblocked"},
		{"network unblock " + server, "it was not blocked"},
		{fmt.Sprintf("network unblock %d", account.ID), "unblocked"},
		{"network unblock " + contact, "unblocked"},
		{"network blocked", "nothing is blocked"},
		{"network block 999", "no account 999"},
		{"network block sono:typo", "error: contact"},
		{"network block nonsense", "44 characters"},
		{"network block", "usage"},
	} {
		output.Reset()
		if err := console.Execute(step.command); err != nil || !strings.Contains(output.String(), step.want) {
			t.Errorf("%s: %q, %v; want %q", step.command, output.String(), err, step.want)
		}
	}
}

func TestBootstrapsAreChecked(t *testing.T) {
	one := network.Relay{Addr: "example.org:1", ID: network.ID{1}}
	config := runConfig(t, true)
	config.Network.Bootstraps = []network.Relay{one, one}
	if err := Run(t.Context(), config); err == nil || !strings.Contains(err.Error(), "twice") {
		t.Errorf("one bootstrap twice: %v", err)
	}
	var many NetworkConfig
	for i := range 5 {
		many.Bootstraps = append(many.Bootstraps, network.Relay{Addr: "example.org:1", ID: network.ID{byte(i + 1)}})
	}
	if servers, roots, err := many.bootstraps(); err != nil || len(servers) != 5 || len(roots) != node.MaxRoots {
		t.Errorf("%d servers, %d roots, %v", len(servers), len(roots), err)
	}
}

func TestNetworkIsOffByDefault(t *testing.T) {
	addr, stop := startServer(t, runConfig(t, false))
	defer stop()
	if got := status(t, http.MethodGet, "https://"+addr+wire.ServerPath); got != http.StatusMethodNotAllowed {
		t.Errorf("status %d, want the answer of the media handler", got)
	}
}

func TestNetworkNeedsTheHTTPSPort(t *testing.T) {
	config := runConfig(t, true)
	config.MediaPort = 0
	if err := Run(t.Context(), config); err == nil || !strings.Contains(err.Error(), "-media-port") {
		t.Errorf("started without the HTTPS port: %v", err)
	}
	config = runConfig(t, false)
	config.Network.Relays = []network.Relay{{Addr: "a:1"}}
	if err := Run(t.Context(), config); err == nil || !strings.Contains(err.Error(), "-network") {
		t.Errorf("a relay without the network: %v", err)
	}
}
