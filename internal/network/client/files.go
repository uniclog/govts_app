package client

import (
	"context"
	"net/netip"
	"time"

	"uniclog.io/sonoryx/internal/network"
	"uniclog.io/sonoryx/internal/network/wire"
)

// filesFresh is less than a server keeps its file storage open.
const filesFresh = 4 * time.Minute

// FileServer is an open file storage of one of the user's servers.
type FileServer struct {
	Server network.ID
	// Host is where the user has connected to the server.
	Host string
	// Outside is the host for other people.
	Outside string
	Access  wire.Files
	// Context ends with the connection to the server.
	Context context.Context
}

// Files opens the storage of the server, asking again when the last answer
// grows old. A server that has restarted is asked over a new connection.
func (c *Conn) Files(ctx context.Context) (wire.Files, error) {
	c.filesMu.Lock()
	defer c.filesMu.Unlock()
	if time.Since(c.filesAt) < filesFresh {
		return c.files, nil
	}
	files, err := request[wire.Files](ctx, c, "files", struct{}{}, "files_access")
	if err == nil {
		c.files, c.filesAt = files, time.Now()
	}
	return files, err
}

// outside returns the host by which others find the server. The user may
// have connected to it inside their own network.
func (c *Conn) outside() string {
	if ip, err := netip.ParseAddr(c.host); err != nil || network.IsPublic(ip) || len(c.Server.Addrs) == 0 {
		return c.host
	}
	return c.Server.Addrs[0].Addr().String()
}

// outsideAddr is outside with the port; addr is what the user has connected to.
func (c *Conn) outsideAddr(addr string) string {
	if c.outside() == c.host {
		return addr
	}
	return c.Server.Addrs[0].String()
}

// OpenFiles opens the storage of the server with this ID, or of the first of
// the user's servers that keeps files if the ID is zero.
func (c *Client) OpenFiles(ctx context.Context, id network.ID) (FileServer, error) {
	c.mu.Lock()
	var homes []*Conn
	for _, s := range sortedServers(c.servers) {
		if l := c.links[s.ID]; s.home > 0 && l != nil && l.conn != nil && (id.IsZero() || id == s.ID) {
			homes = append(homes, l.conn)
		}
	}
	c.mu.Unlock()
	err := ErrOffline
	for _, conn := range homes {
		var files wire.Files
		if files, err = conn.Files(ctx); err == nil {
			return FileServer{Server: conn.Server.ID, Host: conn.host, Outside: conn.outside(), Access: files, Context: conn.ctx}, nil
		}
	}
	return FileServer{}, err
}

// Connected returns the host of the user's server with this ID if it works
// now.
func (c *Client) Connected(id network.ID) (host string, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if l := c.links[id]; l != nil && l.conn != nil {
		return l.conn.host, true
	}
	return "", false
}

// TellFiles passes on that a transfer of a file has changed.
func (c *Client) TellFiles() { c.tell(Event{Kind: EventFiles}) }

// Context ends when the client closes.
func (c *Client) Context() context.Context { return c.ctx }

// Note returns one message of the history.
func (c *Client) Note(number int64) (Note, error) {
	return c.store.note(c.store.db, `type<>'reaction' AND number=?`, number)
}

// IsFriend reports whether the user has added the person.
func (c *Client) IsFriend(key network.ID) (bool, error) {
	p, _, err := findPerson(c.store.db, key)
	return p.friend && !p.blocked, err
}
