package clientsettings

import (
	"sort"
	"strconv"
	"strings"
	"time"

	"uniclog.io/sonoryx/internal/serveraddr"
)

// The helpers below are the rules every client applies to saved settings, so
// that the desktop and the SDK read and write one settings.json alike.

// MaxRecentServers is how many servers that are not favorites the history
// keeps.
const MaxRecentServers = 30

// ServerKey is the canonical address saved data is keyed by.
func ServerKey(server string) string { return serveraddr.Key(server) }

// SortServers orders the history: favorites first, then the most recently
// visited.
func SortServers(list []RecentServer) {
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].Favorite != list[j].Favorite {
			return list[i].Favorite
		}
		return list[i].LastVisited > list[j].LastVisited
	})
}

// VisitServer records a visit to server (any spelling of its address) with
// the server's version and HTTPS port, sorts the history and keeps the favorites and the
// MaxRecentServers most recent others. It may reuse list's array.
func VisitServer(list []RecentServer, server, version string, httpsPort uint16, at time.Time) []RecentServer {
	address := ServerKey(server)
	index := -1
	for i := range list {
		if list[i].Address == address {
			index = i
			break
		}
	}
	if index < 0 {
		list = append(list, RecentServer{Address: address})
		index = len(list) - 1
	}
	list[index].LastVisited = at.UnixMilli()
	list[index].Version = version
	list[index].HTTPSPort = httpsPort
	SortServers(list)
	unpinned := 0
	kept := list[:0]
	for _, entry := range list {
		if !entry.Favorite {
			unpinned++
			if unpinned > MaxRecentServers {
				continue
			}
		}
		kept = append(kept, entry)
	}
	return kept
}

// volumeAccount keys the volumes one local account set on one server.
func volumeAccount(server string, localUser int64) string {
	return ServerKey(server) + "|" + strconv.FormatInt(localUser, 10)
}

// ServerVolumes returns the saved participant volumes of server by local
// user ID and remote user ID, as the client core applies them.
func ServerVolumes(saved map[string]map[string]float32, server string) map[int64]map[int64]float32 {
	result := make(map[int64]map[int64]float32)
	prefix := ServerKey(server) + "|"
	for account, volumes := range saved {
		if !strings.HasPrefix(account, prefix) {
			continue
		}
		local, err := strconv.ParseInt(strings.TrimPrefix(account, prefix), 10, 64)
		if err != nil {
			continue
		}
		remote := make(map[int64]float32, len(volumes))
		for user, value := range volumes {
			if id, err := strconv.ParseInt(user, 10, 64); err == nil {
				remote[id] = value
			}
		}
		result[local] = remote
	}
	return result
}

// SetParticipantVolume saves the volume localUser set for remoteUser on
// server; isDefault forgets it instead, so the default is never stored. It
// returns the map, created when saved was nil. Zero user IDs change nothing.
func SetParticipantVolume(saved map[string]map[string]float32, server string, localUser, remoteUser int64, value float32, isDefault bool) map[string]map[string]float32 {
	if localUser == 0 || remoteUser == 0 {
		return saved
	}
	account := volumeAccount(server, localUser)
	user := strconv.FormatInt(remoteUser, 10)
	if isDefault {
		if volumes := saved[account]; volumes != nil {
			delete(volumes, user)
			if len(volumes) == 0 {
				delete(saved, account)
			}
		}
		return saved
	}
	if saved == nil {
		saved = make(map[string]map[string]float32)
	}
	if saved[account] == nil {
		saved[account] = make(map[string]float32)
	}
	saved[account][user] = value
	return saved
}

// MediaPin is the pinned media key of server. Entries saved under other
// spellings of the same address count too; disagreeing ones are joined by
// newlines, a value no key matches, so the user confirms again.
func MediaPin(pins map[string]string, server string) string {
	server = ServerKey(server)
	unique := make(map[string]struct{})
	for address, fingerprint := range pins {
		if fingerprint != "" && ServerKey(address) == server {
			unique[fingerprint] = struct{}{}
		}
	}
	list := make([]string, 0, len(unique))
	for fingerprint := range unique {
		list = append(list, fingerprint)
	}
	sort.Strings(list)
	return strings.Join(list, "\n")
}

// SetMediaPin replaces every entry of server with one canonical entry and
// returns the map, created when pins was nil.
func SetMediaPin(pins map[string]string, server, fingerprint string) map[string]string {
	server = ServerKey(server)
	if pins == nil {
		pins = make(map[string]string)
	}
	for address := range pins {
		if ServerKey(address) == server {
			delete(pins, address)
		}
	}
	pins[server] = fingerprint
	return pins
}
