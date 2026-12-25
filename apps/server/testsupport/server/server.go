// Package server runs a whole Sonoryx server in the network for web integration
// tests.
package server

import (
	"context"
	"net"
	"path/filepath"
	"strconv"

	"uniclog.io/sonoryx/apps/server/internal/filetransfer"
	"uniclog.io/sonoryx/apps/server/internal/server"
	"uniclog.io/sonoryx/internal/identity"
	"uniclog.io/sonoryx/internal/network"
)

// Server keeps its data in dir and serves only this computer's tests.
type Server struct {
	// Endpoint is for voice clients, HTTPS for the network.
	Endpoint, HTTPS string
	// Key is the public key of the server.
	Key    []byte
	config server.RunConfig
}

func New(dir string) (*Server, error) {
	udp, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	defer udp.Close()
	var ports [2]int
	for i := range ports {
		tcp, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return nil, err
		}
		defer tcp.Close()
		ports[i] = tcp.Addr().(*net.TCPAddr).Port
	}
	key, err := identity.LoadOrCreate(filepath.Join(dir, "voice.seed"))
	if err != nil {
		return nil, err
	}
	id := network.PublicID(key)
	s := &Server{Endpoint: udp.LocalAddr().String(), HTTPS: net.JoinHostPort("127.0.0.1", strconv.Itoa(ports[0])), Key: id[:]}
	storage := filetransfer.DefaultConfig(filepath.Join(dir, "files"))
	storage.MinFreeBytes = 0
	storage.UserBytesPerSecond, storage.ServerBytesPerSecond = 1<<30, 1<<30
	s.config = server.RunConfig{
		Version: "1.0.0", DatabasePath: filepath.Join(dir, "server.db"),
		VoiceIdentityPath: filepath.Join(dir, "voice.seed"), MediaIdentity: filepath.Join(dir, "media"),
		VoicePort: udp.LocalAddr().(*net.UDPAddr).Port, MediaPort: ports[0], MediaMinPort: 21420, MediaMaxPort: 21430, MaxSessions: 10,
		VoiceReserves: server.VoiceReserveConfig{RecipientKiB: 128, GlobalKiB: 8192, ControlRecipientKiB: 64, ControlGlobalKiB: 4096},
		Files:         server.FileServerConfig{Port: ports[1], Identity: filepath.Join(dir, "files-tls"), Storage: storage},
		// The only bootstrap is this server: tests must not enter the real network.
		Network: server.NetworkConfig{Enabled: true, Discovery: true, Mailbox: true, AllowLocal: true,
			Bootstraps: []network.Relay{{Addr: "127.0.0.1:1", ID: id}}},
	}
	return s, nil
}

// Run serves until ctx ends.
func (s *Server) Run(ctx context.Context) error { return server.Run(ctx, s.config) }
