package network

import (
	_ "embed"
	"errors"
	"fmt"
	"strings"
)

//go:embed bootstrap.txt
var builtinBootstraps string

// maxBootstraps bounds the list: every server registers with all of them.
const maxBootstraps = 16

// BuiltinBootstraps returns the servers through which others enter the
// network. Their keys are here too, so whoever takes over a DNS name still
// cannot stand in for one.
func BuiltinBootstraps() ([]Relay, error) { return ParseBootstraps(builtinBootstraps) }

// ParseBootstraps reads one server a line. Lines that begin with # are notes.
func ParseBootstraps(text string) ([]Relay, error) {
	var list []Relay
	for i, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		server, err := ParseRelay(line)
		if err != nil {
			return nil, fmt.Errorf("bootstrap list, line %d: %w", i+1, err)
		}
		list = append(list, server)
	}
	return list, CheckBootstraps(list)
}

// CheckBootstraps refuses a list that is too long or names a server twice.
func CheckBootstraps(list []Relay) error {
	if len(list) > maxBootstraps {
		return fmt.Errorf("there can be at most %d bootstrap servers", maxBootstraps)
	}
	seen := map[ID]bool{}
	for _, server := range list {
		if seen[server.ID] {
			return errors.New("the same bootstrap server is given twice: " + server.Addr)
		}
		seen[server.ID] = true
	}
	return nil
}
