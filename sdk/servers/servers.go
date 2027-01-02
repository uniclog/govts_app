// Package servers keeps the server history (favorites first, then the
// thirty most recently visited), parses server addresses and reads a
// server's public status without connecting. Reach the history through
// sdk.Client.Servers.
package servers

import (
	"context"
	"errors"
	"net/netip"
	"strings"
	"time"

	"uniclog.io/sonoryx/internal/clientcore"
	"uniclog.io/sonoryx/internal/clientsettings"
	"uniclog.io/sonoryx/internal/identity"
	"uniclog.io/sonoryx/internal/network"
	"uniclog.io/sonoryx/internal/serveraddr"
	"uniclog.io/sonoryx/internal/serverstatus"
	"uniclog.io/sonoryx/sdk/internal/profile"
)

// Parse parses and resolves an IP or DNS name with an optional port (default
// 9000), as Connect does. IPv6 with a port uses "[IP]:port".
func Parse(address string) (netip.AddrPort, error) {
	return clientcore.ParseServerEndpoint(address)
}

// Validate checks address syntax without performing DNS lookups.
func Validate(address string) error {
	return serveraddr.Validate(address)
}

func IsLocalAddress(address string) bool {
	endpoint, err := Parse(address)
	return err == nil && !network.IsPublic(endpoint.Addr())
}

// Key is how the history names a server: its canonical host:port, without DNS.
func Key(address string) string { return clientsettings.ServerKey(address) }

// Status is a server's public status, readable without connecting.
type Status struct {
	Online       bool   `json:"online"`
	Participants int    `json:"participants"`
	Version      string `json:"version"`
	PingMS       int64  `json:"pingMs"`
}

// Query asks a server for its status in at most two seconds, for a server
// list. An unreachable server, or one that keeps its status private (the
// server option PublicStatus), is not an error: Online is false.
func Query(ctx context.Context, address string) (Status, error) {
	callerCtx := ctx
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	endpoint, err := serveraddr.Resolve(ctx, address)
	if err != nil {
		return Status{}, err
	}
	started := time.Now()
	count, version, err := serverstatus.QueryDetails(ctx, endpoint)
	if err != nil {
		if callerCtx.Err() != nil {
			return Status{}, callerCtx.Err()
		}
		return Status{}, nil
	}
	return Status{Online: true, Participants: int(count), Version: version, PingMS: time.Since(started).Milliseconds()}, nil
}

// Server is an entry of the history. Current marks the server of a working
// connection.
type Server struct {
	Address       string `json:"address"`
	Alias         string `json:"alias,omitempty"`
	Version       string `json:"version,omitempty"`
	Favorite      bool   `json:"favorite"`
	LastVisitedMS int64  `json:"lastVisited"`
	Current       bool   `json:"current"`
}

const maxAliasRunes = 64

// ErrUnknown: the address is not in the history.
var ErrUnknown = errors.New("server is not in the history")

// Client edits the history of one sdk.Client. A server enters it on its own
// once a connection to it works, unless ConnectOptions.SkipHistory is set.
type Client struct {
	core    *clientcore.App
	profile *profile.Store
	current func() string
	pins    string
}

// New is called by package sdk. current returns the Key of the server the
// client connects to, pins is the file with the servers' keys.
func New(core *clientcore.App, store *profile.Store, current func() string, pins string) *Client {
	return &Client{core: core, profile: store, current: current, pins: pins}
}

// ErrNoNetwork: the client has not yet learnt where the server's part in the
// Sonoryx network listens. Connecting to the server once tells it, unless the
// server has no HTTPS port.
var ErrNoNetwork = errors.New("the server's network address is not known: connect to it first")

// NetworkAddress returns "sono-relay:host:port#key" of a server from the
// history, for friends.Client.AddServer. It needs no connection.
func (c *Client) NetworkAddress(address string) (string, error) {
	endpoint, err := Parse(address)
	if err != nil {
		return "", err
	}
	for _, s := range c.profile.Read().RecentServers {
		if s.Address != Key(address) {
			continue
		}
		key, err := identity.PinnedKey(c.pins, endpoint.String())
		if err != nil {
			return "", err
		}
		if s.HTTPSPort == 0 || key == nil {
			return "", ErrNoNetwork
		}
		return network.Relay{Addr: netip.AddrPortFrom(endpoint.Addr(), s.HTTPSPort).String(), ID: network.ID(key)}.String(), nil
	}
	return "", ErrUnknown
}

// List returns the history.
func (c *Client) List() []Server {
	list := c.profile.Read().RecentServers
	clientsettings.SortServers(list)
	current := ""
	if c.core.ConnectedSession() != 0 {
		current = c.current()
	}
	result := make([]Server, 0, len(list))
	for _, s := range list {
		result = append(result, Server{Address: s.Address, Alias: s.Alias, Version: s.Version, Favorite: s.Favorite, LastVisitedMS: s.LastVisited, Current: s.Address == current})
	}
	return result
}

// change applies edit to the history entry of address.
func (c *Client) change(address string, edit func(*[]clientsettings.RecentServer, int)) error {
	address = Key(address)
	found := false
	c.profile.Update(func(s *clientsettings.Settings) {
		for i := range s.RecentServers {
			if s.RecentServers[i].Address == address {
				found = true
				edit(&s.RecentServers, i)
				return
			}
		}
	})
	if !found {
		return ErrUnknown
	}
	return nil
}

// SetFavorite pins a server to the top of the history.
func (c *Client) SetFavorite(address string, favorite bool) error {
	return c.change(address, func(list *[]clientsettings.RecentServer, i int) { (*list)[i].Favorite = favorite })
}

// SetAlias names a server in the history (at most 64 characters, empty to
// clear).
func (c *Client) SetAlias(address, alias string) error {
	alias = strings.TrimSpace(alias)
	if len([]rune(alias)) > maxAliasRunes {
		return errors.New("server alias must be at most 64 characters")
	}
	return c.change(address, func(list *[]clientsettings.RecentServer, i int) { (*list)[i].Alias = alias })
}

// Delete removes a server from the history.
func (c *Client) Delete(address string) error {
	return c.change(address, func(list *[]clientsettings.RecentServer, i int) {
		*list = append((*list)[:i], (*list)[i+1:]...)
	})
}
