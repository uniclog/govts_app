//go:build !ios

// Command network-chat is a personal chat in the console, for trying the
// Sonoryx network by hand. Contacts, history and unsent messages stay in -data.
//
//	go run ./cmd/network-chat -data network-chat-data/ann -name Ann -join 127.0.0.1:9000
//
// -join signs in to a voice space once: this creates the account that the
// server asks for and tells its network address. Later runs need only -data.
// The program prints its own contact. Type /help for the commands.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"uniclog.io/sonoryx/sdk"
	"uniclog.io/sonoryx/sdk/network/friends"
)

const help = `/add <contact> [name]  add a friend or accept a request
/to <name or contact>  choose whom to write to, then type messages
/list                  contacts, requests and unread messages
/history [name]        the last messages
/block, /unblock, /remove <name or contact>
/resend <number>       try a failed message once more
/servers               your servers and what is wrong with them
/server <sono-relay:…> attach to one more server
/leave <sono-relay:…>  leave a server
/takeover              retry a displaced connection
/backup <file> <password>
/quit`

func main() {
	data := flag.String("data", "network-chat-data", "directory of the user's key and messages; keep it between runs")
	name := flag.String("name", "", "name shown to friends")
	join := flag.String("join", "", "address of a voice space to join the network through")
	password := flag.String("password", "", "password of the voice space, if it has one")
	relay := flag.String("relay", "", "another server to attach to, as sono-relay:host:port#key")
	restore := flag.String("restore", "", "file made by /backup, to use the same key here")
	backupPassword := flag.String("restore-password", "", "password of that file")
	replace := flag.Bool("restore-replace", false, "let -restore replace another key in -data; the old files stay beside")
	allowLocal := flag.Bool("allow-local", false, "for tests on one computer: let file servers have private addresses")
	flag.Parse()
	config := friends.Config{DataDir: *data, AllowLocal: *allowLocal, Logger: log.New(os.Stderr, "", log.Ltime)}
	err := func() error {
		if *restore != "" {
			copied, err := os.ReadFile(*restore)
			if err != nil {
				return err
			}
			if err := friends.Restore(config, copied, *backupPassword, *replace); err != nil {
				return fmt.Errorf("-restore: %w", err)
			}
		}
		servers := []string{}
		if *relay != "" {
			servers = append(servers, *relay)
		}
		if *join != "" {
			server, err := register(*data, *name, *join, *password)
			if err != nil {
				return fmt.Errorf("-join: %w", err)
			}
			servers = append(servers, server)
		}
		return run(config, *name, servers)
	}()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

type chat struct {
	*friends.Client
	friend string
}

func run(config friends.Config, name string, servers []string) error {
	var c chat
	opened := make(chan struct{})
	config.Event = func(event friends.Event) {
		<-opened
		c.show(event)
	}
	client, err := friends.Open(config)
	if err != nil {
		return err
	}
	c.Client = client
	close(opened)
	defer c.Close()
	if name != "" {
		if err := c.SetName(name); err != nil {
			return err
		}
	}
	for _, server := range servers {
		if err := c.AddServer(server); err != nil {
			return err
		}
	}
	fmt.Println("your contact:", c.Contact())
	if len(c.State().Servers) == 0 {
		fmt.Println("you have no server: start with -join <address of a voice space>")
	}
	input := bufio.NewScanner(os.Stdin)
	for input.Scan() {
		line := strings.TrimSpace(input.Text())
		if line == "/quit" {
			return nil
		}
		if line == "" {
			continue
		}
		if err := c.do(line); err != nil {
			fmt.Println("!", err)
		}
	}
	return input.Err()
}

func (c *chat) show(event friends.Event) {
	switch event.Kind {
	case friends.EventMessage:
		if !event.Message.Mine {
			c.print(*event.Message)
		}
	case friends.EventStatus:
		fmt.Printf("  [%d %s]\n", event.Message.Number, event.Message.Status)
	case friends.EventState:
		if c.State().Replaced {
			fmt.Println("! connection displaced by a legacy node or another copy of this device; /takeover retries")
		}
	}
}

func (c *chat) print(m friends.Message) {
	who, note := c.nameOf(m.Contact), ""
	if m.Mine {
		who, note = "me", fmt.Sprintf("  [%d %s]", m.Number, m.Status)
	}
	text := m.Text
	if m.Type != friends.TypeText {
		text = "(update the program to read this message)"
	}
	fmt.Printf("%s %s: %s%s\n", time.UnixMilli(m.TimeMS).Format("02.01 15:04"), who, text, note)
}

func (c *chat) nameOf(contact string) string {
	people, _ := c.Contacts()
	i := slices.IndexFunc(people, func(p friends.Contact) bool { return p.Contact == contact })
	switch {
	case i < 0:
		return contact
	case people[i].Name != "":
		return people[i].Name
	case people[i].State == friends.Request:
		return fmt.Sprintf("(request, says %q) %s", people[i].SelfName, contact)
	case people[i].SelfName != "":
		return people[i].SelfName
	}
	return contact
}

// find returns the contact of a person given by name or by contact.
func (c *chat) find(who string) (string, error) {
	if friends.CheckContact(who) == nil {
		return who, nil
	}
	people, err := c.Contacts()
	if err != nil {
		return "", err
	}
	for _, p := range people {
		if who != "" && (p.Name == who || p.Name == "" && p.SelfName == who) {
			return p.Contact, nil
		}
	}
	return "", fmt.Errorf("nobody is called %q; see /list", who)
}

func (c *chat) do(line string) error {
	command, rest, _ := strings.Cut(line, " ")
	rest = strings.TrimSpace(rest)
	first, second, _ := strings.Cut(rest, " ")
	on := func(do func(string) error) error {
		contact, err := c.find(rest)
		if err != nil {
			return err
		}
		return do(contact)
	}
	switch command {
	case "/help":
		fmt.Println(help)
		return nil
	case "/add":
		return c.AddContact(first, strings.TrimSpace(second))
	case "/to":
		return on(func(contact string) error { c.friend = contact; return c.MarkRead(contact) })
	case "/block":
		return on(c.Block)
	case "/unblock":
		return on(c.Unblock)
	case "/remove":
		return on(c.RemoveContact)
	case "/list":
		people, err := c.Contacts()
		for _, p := range people {
			fmt.Printf("%-8s %d unread  %s  %s\n", p.State, p.Unread, c.nameOf(p.Contact), p.Contact)
		}
		return err
	case "/history":
		if rest == "" {
			rest = c.friend
		}
		return on(func(contact string) error {
			messages, err := c.History(contact, 0, 20)
			for _, m := range slices.Backward(messages) {
				c.print(m)
			}
			return errors.Join(err, c.MarkRead(contact))
		})
	case "/resend":
		number, err := strconv.ParseInt(rest, 10, 64)
		if err != nil {
			return err
		}
		return c.Resend(number)
	case "/servers":
		state := c.State()
		fmt.Printf("online: %t, mailboxes: %d\n", state.Online, state.Mailboxes)
		for _, s := range state.Servers {
			fmt.Printf("%s online: %t, chosen: %t, mailbox: %t %s\n", s.Server, s.Online, s.Chosen, s.Mailbox, s.Problem)
		}
		return nil
	case "/server":
		return c.AddServer(rest)
	case "/leave":
		return c.RemoveServer(rest)
	case "/takeover":
		return c.TakeOver()
	case "/backup":
		copied, err := c.Backup(second)
		if err != nil {
			return err
		}
		return os.WriteFile(first, copied, 0o600)
	}
	if strings.HasPrefix(command, "/") {
		return errors.New("unknown command; see /help")
	}
	if c.friend == "" {
		return errors.New("choose whom to write to with /to; see /help")
	}
	message, err := c.Send(c.friend, line)
	if err == nil {
		fmt.Printf("  [%d %s]\n", message.Number, message.Status)
	}
	return err
}

// register enters the voice space without sound, leaves it and returns the
// server's address in the network.
func register(data, name, server, password string) (string, error) {
	voice, err := sdk.New(sdk.Config{DataDir: data, Audio: sdk.NullAudio{}})
	if err != nil {
		return "", err
	}
	defer func() { _ = voice.Close(context.Background()) }()
	if name == "" {
		name = "Guest"
	}
	if err := voice.Connect(sdk.ConnectOptions{Name: name, Server: server, Password: password}); err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	for {
		// The history has the server once the connection works.
		relay, err := voice.Servers().NetworkAddress(server)
		if err == nil && voice.State().Status == sdk.StatusConnected {
			return relay, nil
		}
		if voice.State().Status == sdk.StatusDisconnected && voice.LastError() != "" {
			return "", errors.New(voice.LastError())
		}
		select {
		case <-ctx.Done():
			return "", errors.Join(ctx.Err(), err)
		case <-time.After(50 * time.Millisecond):
		}
	}
}
