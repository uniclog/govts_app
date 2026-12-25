package node

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"time"

	"uniclog.io/sonoryx/internal/network"
	"uniclog.io/sonoryx/internal/network/wire"
)

// BlockKind tells what the owner of the server has blocked.
type BlockKind string

const (
	BlockedServer  BlockKind = "server"
	BlockedUser    BlockKind = "user"    // a chat key
	BlockedAccount BlockKind = "account" // the key of an account on this server
)

// Block is a decision of the owner. It lasts until the owner takes it back.
type Block struct {
	Kind BlockKind  `json:"kind"`
	ID   network.ID `json:"id"`
	// Account is the account a blocked user was attached with. It is blocked
	// too, or a new chat key would be enough to return.
	Account network.ID `json:"account,omitzero"`
	At      time.Time  `json:"at"`
}

func loadBlocks(path string) ([]Block, error) {
	if path == "" {
		return nil, nil
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	var blocks []Block
	if err == nil {
		err = json.Unmarshal(data, &blocks)
	}
	if err != nil {
		// Without the list those who were blocked would silently return.
		return nil, fmt.Errorf("the list of blocked servers and users: %w", err)
	}
	return blocks, nil
}

// blocked needs Node.mu.
func (n *Node) blocked(kind BlockKind, id network.ID) bool {
	return slices.ContainsFunc(n.blocks, func(b Block) bool { return b.Kind == kind && b.ID == id })
}

func (n *Node) isBlocked(kind BlockKind, id network.ID) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.blocked(kind, id)
}

// Blocks returns what the owner has blocked, the oldest first.
func (n *Node) Blocks() []Block {
	n.mu.Lock()
	defer n.mu.Unlock()
	return slices.Clone(n.blocks)
}

// changeBlocks saves the new list before it takes effect.
func (n *Node) changeBlocks(change func([]Block) []Block) error {
	n.blocksMu.Lock()
	defer n.blocksMu.Unlock()
	blocks := change(n.Blocks())
	if n.blocksPath != "" {
		data, err := json.MarshalIndent(blocks, "", "  ")
		if err != nil {
			return err
		}
		if err := saveFile(n.blocksPath, data); err != nil {
			return fmt.Errorf("the list was not saved: %w", err)
		}
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	n.blocks = blocks
	return nil
}

func addBlock(blocks []Block, added Block) []Block {
	if slices.ContainsFunc(blocks, func(b Block) bool { return b.Kind == added.Kind && b.ID == added.ID }) {
		return blocks
	}
	added.At = time.Now().Truncate(time.Second)
	return append(blocks, added)
}

// BlockServer ends the connection with a server and takes nothing from it any
// more: no connections, no messages of its users. Our users can still write to
// people there through other servers.
func (n *Node) BlockServer(id network.ID) error {
	if id == n.id {
		return errors.New("this is the server itself")
	}
	if err := n.changeBlocks(func(blocks []Block) []Block { return addBlock(blocks, Block{Kind: BlockedServer, ID: id}) }); err != nil {
		return err
	}
	n.mu.Lock()
	p := n.peers[id]
	n.known.remove(id)
	n.mu.Unlock()
	if p != nil {
		p.cancel(errors.New("blocked by the owner"))
	}
	return nil
}

// BlockUser disconnects a user from the network on this server: the user is
// not attached any more, the mailbox takes nothing, unsent messages are
// dropped. Received ones stay until they expire, in case it was a mistake.
func (n *Node) BlockUser(key network.ID) error {
	if n.store == nil {
		return errNoUsers
	}
	account := n.user(key).account
	err := n.changeBlocks(func(blocks []Block) []Block {
		blocks = addBlock(blocks, Block{Kind: BlockedUser, ID: key, Account: account})
		if !account.IsZero() {
			blocks = addBlock(blocks, Block{Kind: BlockedAccount, ID: account})
		}
		return blocks
	})
	if err != nil {
		return err
	}
	return n.cutOff(key)
}

// BlockAccount does the same for all users attached with the account.
func (n *Node) BlockAccount(account network.ID) error {
	if n.store == nil {
		return errNoUsers
	}
	// Nobody can attach with it after this, so the list of users is final.
	if err := n.changeBlocks(func(blocks []Block) []Block { return addBlock(blocks, Block{Kind: BlockedAccount, ID: account}) }); err != nil {
		return err
	}
	var errs []error
	n.mu.Lock()
	var users []network.ID
	for key, h := range n.hosted {
		if h.account == account {
			users = append(users, key)
		}
	}
	n.mu.Unlock()
	for _, key := range users {
		errs = append(errs, n.BlockUser(key))
	}
	return errors.Join(errs...)
}

var errNoUsers = errors.New("this server serves no users: it has neither the Discovery nor the Mailbox role")

// Unblock takes a decision back. A user and the account blocked together are
// also unblocked together. It reports false when there was nothing to do.
func (n *Node) Unblock(kind BlockKind, id network.ID) (bool, error) {
	found := false
	err := n.changeBlocks(func(blocks []Block) []Block {
		account := network.ID{}
		if kind == BlockedAccount {
			account = id
		}
		for _, b := range blocks {
			if b.Kind == kind && b.ID == id {
				found = true
				if kind == BlockedUser {
					account = b.Account
				}
			}
		}
		if !found {
			return blocks
		}
		return slices.DeleteFunc(blocks, func(b Block) bool {
			same := !account.IsZero() && (b.Kind == BlockedAccount && b.ID == account || b.Kind == BlockedUser && b.Account == account)
			return b.Kind == kind && b.ID == id || same
		})
	})
	return found, err
}

// cutOff ends all the server does for a user.
func (n *Node) cutOff(key network.ID) error {
	err := n.changeUser(key, func(h *hosted) error { *h = hosted{}; return nil })
	err = errors.Join(err, n.store.dropUnsent(key, time.Now()))
	n.mu.Lock()
	s := n.sessions[key]
	n.mu.Unlock()
	if s != nil {
		n.dismiss(s, wire.CodeBanned, "the owner of the server has blocked you")
	}
	return err
}

// UserInfo is what the owner of the server sees about a user.
type UserInfo struct {
	Key, Account network.ID // no account: only a mailbox is here
	Mailbox      bool
	Online       bool
	Stored       int // messages in the mailbox
	Waiting      int // messages not sent yet
}

// PeopleRevision identifies changes to the attached accounts.
func (n *Node) PeopleRevision() uint64 {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.peopleRevision
}

// People returns the accounts of the attached users by the keys their contacts
// know them by.
func (n *Node) People() map[network.ID]network.ID {
	n.mu.Lock()
	defer n.mu.Unlock()
	people := make(map[network.ID]network.ID, len(n.hosted))
	for key, h := range n.hosted {
		if h.attached() {
			people[key] = h.account
		}
	}
	return people
}

// Users returns the people this server works for.
func (n *Node) Users() ([]UserInfo, error) {
	if n.store == nil {
		return nil, errNoUsers
	}
	stored, waiting, err := n.store.countsByUser()
	if err != nil {
		return nil, err
	}
	now := time.Now()
	n.mu.Lock()
	defer n.mu.Unlock()
	users := make([]UserInfo, 0, len(n.hosted))
	for key, h := range n.hosted {
		users = append(users, UserInfo{
			Key: key, Account: h.account, Mailbox: h.hasMailbox(now), Online: n.sessions[key] != nil,
			Stored: stored[key], Waiting: waiting[key],
		})
	}
	slices.SortFunc(users, func(a, b UserInfo) int { return slices.Compare(a.Key[:], b.Key[:]) })
	return users, nil
}

// dismiss tells a client why its connection ends.
func (n *Node) dismiss(s *session, code, text string) {
	n.work(func() {
		ctx, cancel := context.WithTimeout(n.ctx, n.timing.visit)
		defer cancel()
		_ = s.conn.Send(ctx, "error", wire.NewRequestID(), errorBody{Code: code, Text: text})
		s.conn.Close(code)
		s.cancel(errors.New(code))
	})
}
