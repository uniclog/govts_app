package server

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"uniclog.io/sonoryx/internal/network"
	"uniclog.io/sonoryx/internal/network/node"
)

func (console *Console) executeNetwork(argument string) error {
	if console.network == nil {
		_, err := io.WriteString(console.output, "the network is off; start the server with -network\n")
		return err
	}
	words := strings.Fields(argument)
	var text string
	var err error
	switch {
	case len(words) == 0:
		text = console.network.Status()
	case len(words) == 1 && words[0] == "check":
		if err = console.network.CheckAddress(); err == nil {
			text = console.network.Status()
		}
	case len(words) == 1 && words[0] == "users":
		text, err = console.networkUsers()
	case len(words) == 1 && words[0] == "blocked":
		text = console.networkBlocked()
	case len(words) == 2 && (words[0] == "block" || words[0] == "unblock"):
		text, err = console.changeNetworkBlock(words[0] == "block", words[1])
	default:
		return console.writeUsage("network [check|users|blocked|block <who>|unblock <who>]")
	}
	if err != nil {
		text += fmt.Sprintf("error: %v\n", err)
	}
	_, err = io.WriteString(console.output, text)
	return err
}

// accountName describes the account with this key for the owner.
func (console *Console) accountName(key network.ID) string {
	if key.IsZero() || console.store == nil {
		return "no account here"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	account, err := console.store.AccountByKey(ctx, key)
	if errors.Is(err, sql.ErrNoRows) {
		return "a deleted account"
	}
	if err != nil {
		return "account unknown: " + err.Error()
	}
	return fmt.Sprintf("account %d %q", account.ID, account.DisplayName)
}

func (console *Console) networkUsers() (string, error) {
	users, err := console.network.Users()
	if err != nil {
		return "", err
	}
	if len(users) == 0 {
		return "nobody uses the network through this server\n", nil
	}
	var text strings.Builder
	for _, user := range users {
		fmt.Fprintf(&text, "%s  %s", network.FormatContact(user.Key), console.accountName(user.Account))
		if user.Mailbox {
			fmt.Fprintf(&text, ", in the mailbox: %d", user.Stored)
		}
		if !user.Account.IsZero() {
			fmt.Fprintf(&text, ", waiting to be sent: %d", user.Waiting)
		}
		if user.Online {
			text.WriteString(", online")
		}
		text.WriteString("\n")
	}
	return text.String(), nil
}

func (console *Console) networkBlocked() string {
	blocks := console.network.Blocks()
	if len(blocks) == 0 {
		return "nothing is blocked\n"
	}
	var text strings.Builder
	for _, b := range blocks {
		name := ""
		switch b.Kind {
		case node.BlockedUser:
			name = network.FormatContact(b.ID)
		case node.BlockedAccount:
			name = console.accountName(b.ID)
		default:
			name = b.ID.String()
		}
		fmt.Fprintf(&text, "%s  %-7s %s\n", b.At.Local().Format("2006-01-02 15:04"), b.Kind, name)
	}
	return text.String()
}

// changeNetworkBlock understands an account number, a contact and a server key.
func (console *Console) changeNetworkBlock(block bool, who string) (string, error) {
	kind, id, err := console.parseNetworkID(who)
	if err != nil {
		return "", err
	}
	if !block {
		found, err := console.network.Unblock(kind, id)
		if err != nil {
			return "", err
		}
		if !found {
			return "it was not blocked\n", nil
		}
		return "unblocked\n", nil
	}
	switch kind {
	case node.BlockedServer:
		err = console.network.BlockServer(id)
	case node.BlockedUser:
		err = console.network.BlockUser(id)
	default:
		err = console.network.BlockAccount(id)
	}
	if err != nil {
		return "", err
	}
	if kind == node.BlockedServer {
		return "blocked: this server takes no connections and no messages from it\n", nil
	}
	return "blocked: the user cannot use the network through this server; the voice space is not affected\n", nil
}

func (console *Console) parseNetworkID(who string) (node.BlockKind, network.ID, error) {
	if strings.HasPrefix(strings.ToLower(who), "sono:") {
		id, err := network.ParseContact(who)
		return node.BlockedUser, id, err
	}
	number, err := strconv.ParseInt(who, 10, 64)
	if err != nil {
		id, err := network.ParseServerID(who)
		return node.BlockedServer, id, err
	}
	if console.store == nil {
		return "", network.ID{}, errors.New("there are no accounts")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	account, err := console.store.Account(ctx, number)
	if errors.Is(err, sql.ErrNoRows) {
		return "", network.ID{}, fmt.Errorf("there is no account %d", number)
	}
	return node.BlockedAccount, account.PublicKey, err
}
