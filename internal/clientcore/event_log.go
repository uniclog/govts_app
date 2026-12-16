package clientcore

import (
	"context"
	"log"
	"strings"
	"sync"
	"time"
)

const EventLogCapacity = 200

type ClientEvent struct {
	Sequence uint64
	Time     time.Time
	Kind     string
	// Code names the event for clients that translate or react to it, such
	// as "connection.lost"; Params carry its values. Message is the text the
	// desktop shows as is.
	Code     string
	Params   map[string]string
	Message  string
	Revision uint64
}

// Event codes. Params are listed after each code.
const (
	EventConnecting        = "connection.connecting"         // server
	EventConnected         = "connection.connected"          //
	EventRestored          = "connection.restored"           //
	EventDisconnected      = "connection.disconnected"       //
	EventFailed            = "connection.failed"             // error
	EventServerUnreachable = "connection.server_unreachable" // delay_ms
	EventConnectionLost    = "connection.lost"               // error, delay_ms
	EventServerKeyChanged  = "server_key.changed"            // endpoint
	EventServerKeyTrusted  = "server_key.trusted"            // endpoint
	EventChannelDenied     = "channel.access_denied"         // channel
	EventChannelJoinFailed = "channel.join_failed"           // channel, error
	EventAudioDevice       = "audio.device_changed"          //
	// Notices are server state changes in the local view, as text lines.
	EventParticipantNotice = "participant.notice" // text
	EventChannelNotice     = "channel.notice"     // text
	EventServerNotice      = "server.notice"      // text
)

type EventLog struct {
	mu          sync.Mutex
	next        uint64
	entries     []ClientEvent
	subscribers map[chan struct{}]struct{}
	logger      *log.Logger
}

func newEventLog() *EventLog {
	return &EventLog{subscribers: make(map[chan struct{}]struct{})}
}

// append records an event. params alternate names and values.
func (l *EventLog) append(kind, code, message string, revision uint64, params ...string) {
	message = strings.TrimSpace(message)
	if message == "" {
		return
	}
	if l.logger != nil {
		l.logger.Printf("client event: kind=%s code=%s revision=%d message=%q", kind, code, revision, message)
	}
	var values map[string]string
	if len(params) > 0 {
		values = make(map[string]string, len(params)/2)
		for i := 0; i+1 < len(params); i += 2 {
			values[params[i]] = params[i+1]
		}
	}
	l.mu.Lock()
	l.next++
	event := ClientEvent{Sequence: l.next, Time: time.Now(), Kind: kind, Code: code, Params: values, Message: message, Revision: revision}
	if len(l.entries) == EventLogCapacity {
		copy(l.entries, l.entries[1:])
		l.entries[len(l.entries)-1] = event
	} else {
		l.entries = append(l.entries, event)
	}
	for subscriber := range l.subscribers {
		select {
		case subscriber <- struct{}{}:
		default:
		}
	}
	l.mu.Unlock()
}

func (l *EventLog) clear() {
	l.mu.Lock()
	l.entries = nil
	l.mu.Unlock()
}

func (l *EventLog) after(sequence uint64) []ClientEvent {
	l.mu.Lock()
	defer l.mu.Unlock()
	result := make([]ClientEvent, 0, len(l.entries))
	for _, event := range l.entries {
		if event.Sequence > sequence {
			result = append(result, event)
		}
	}
	return result
}

func (l *EventLog) subscribe(ctx context.Context) (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	l.mu.Lock()
	l.subscribers[ch] = struct{}{}
	ch <- struct{}{}
	l.mu.Unlock()
	unsubscribe := func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		if _, ok := l.subscribers[ch]; ok {
			delete(l.subscribers, ch)
			close(ch)
		}
	}
	stop := context.AfterFunc(ctx, unsubscribe)
	return ch, func() { stop(); unsubscribe() }
}

type eventWriter struct {
	log *EventLog
}

func (w eventWriter) Write(data []byte) (int, error) {
	for line := range strings.Lines(string(data)) {
		kind, code := noticeKind(line)
		w.log.append(kind, code, line, 0, "text", strings.TrimSpace(line))
	}
	return len(data), nil
}

func noticeKind(line string) (kind, code string) {
	line = strings.TrimSpace(line)
	switch {
	case strings.HasPrefix(line, "→ ") && strings.Contains(line, " moved "):
		return "channel", EventChannelNotice
	case strings.HasPrefix(line, "+ "), strings.HasPrefix(line, "- "):
		return "participant", EventParticipantNotice
	default:
		return "server", EventServerNotice
	}
}
