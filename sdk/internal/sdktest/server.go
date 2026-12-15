// Package sdktest runs a Sonoryx server in process for SDK tests: voice UDP,
// file HTTPS and screen media signaling, as a real server runs them.
package sdktest

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"net"
	"net/http/httptest"
	"path/filepath"
	"testing"

	serverfiles "uniclog.io/sonoryx/apps/server/testsupport/filetransfer"
	servermedia "uniclog.io/sonoryx/apps/server/testsupport/media"
	"uniclog.io/sonoryx/apps/server/testsupport/persist"
	"uniclog.io/sonoryx/apps/server/testsupport/voice"
	"uniclog.io/sonoryx/internal/appversion"
	"uniclog.io/sonoryx/internal/identity"
	"uniclog.io/sonoryx/internal/protocol"
	"uniclog.io/sonoryx/internal/transport/udp"
)

// Server describes a running test server.
type Server struct {
	// Address is the voice endpoint for Connect.
	Address string
	// MediaFingerprint is the TLS pin of the screen signaling server.
	MediaFingerprint string
	// Store is the server database, for seeding accounts and rights.
	Store *persist.Store
}

// StartServer runs the server on loopback ports until the test ends and
// returns its voice address.
func StartServer(t testing.TB) string { return Start(t).Address }

// Start runs the server on loopback ports until the test ends.
func Start(t testing.TB) Server {
	t.Helper()
	dir := t.TempDir()
	raw, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	codec := protocol.NewSecureDatagramCodec(true)
	conn, err := udp.NewServerPacketConn(raw, codec)
	if err != nil {
		t.Fatal(err)
	}
	store, err := persist.Open(filepath.Join(dir, "voice.db"))
	if err != nil {
		t.Fatal(err)
	}
	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	authenticator, err := voice.NewAuthenticator(privateKey, store, codec)
	if err != nil {
		t.Fatal(err)
	}
	hub := voice.NewHub()
	info := hub.Inspect().ServerInfo
	if err := store.SaveInitialServer(context.Background(), persist.ServerState{
		Name: info.Name, DefaultChannelID: info.DefaultChannelID, Channels: hub.ListChannels(),
	}); err != nil {
		t.Fatal(err)
	}
	version, err := appversion.Parse(appversion.ServerVersion)
	if err != nil {
		t.Fatal(err)
	}
	hub.SetServerVersion(version)
	hub.SetPublicStatus(true)
	authenticator.SetAdministration(voice.NewAdministration(store, hub))

	ctx, cancel := context.WithCancel(context.Background())
	files, err := serverfiles.New(store, hub, filepath.Join(dir, "files"))
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	fileServer := httptest.NewTLSServer(files)
	hub.SetFileEndpoint(uint16(fileServer.Listener.Addr().(*net.TCPAddr).Port), identity.TLSFingerprint(fileServer.Certificate()))
	mediaHandler, closeMedia, err := servermedia.New(hub)
	if err != nil {
		cancel()
		fileServer.Close()
		t.Fatal(err)
	}
	mediaServer := httptest.NewTLSServer(mediaHandler)
	hub.SetMediaPort(uint16(mediaServer.Listener.Addr().(*net.TCPAddr).Port))

	filesDone := make(chan struct{})
	go func() { defer close(filesDone); files.Run(ctx) }()
	done := make(chan error, 1)
	go func() { done <- voice.ServeUDP(ctx, conn, hub, voice.NewRequestCache(), authenticator, nil) }()
	t.Cleanup(func() {
		cancel()
		_ = raw.Close()
		<-done
		fileServer.Close()
		mediaServer.Close()
		closeMedia()
		<-filesDone
		_ = store.Close()
	})
	return Server{
		Address:          raw.LocalAddr().String(),
		MediaFingerprint: identity.TLSFingerprint(mediaServer.Certificate()),
		Store:            store,
	}
}
