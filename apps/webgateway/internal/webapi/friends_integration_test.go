package webapi

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"math/rand/v2"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	testserver "uniclog.io/sonoryx/apps/server/testsupport/server"
	"uniclog.io/sonoryx/apps/webgateway/internal/config"
	"uniclog.io/sonoryx/apps/webgateway/internal/session"
	"uniclog.io/sonoryx/internal/fileapi"
	"uniclog.io/sonoryx/internal/friendchat"
	"uniclog.io/sonoryx/internal/identity"
	"uniclog.io/sonoryx/sdk/files"
)

// browser is one person with a page.
type browser struct {
	t      *testing.T
	origin string
	client *http.Client
	kinds  chan string // of friends events
}

func (b *browser) do(method, path, contentType string, body io.Reader, header ...string) (int, []byte) {
	b.t.Helper()
	request, err := http.NewRequestWithContext(b.t.Context(), method, b.origin+path, body)
	if err != nil {
		b.t.Fatal(err)
	}
	request.Header.Set("Origin", b.origin)
	request.Header.Set("Content-Type", contentType)
	for i := 0; i < len(header); i += 2 {
		request.Header.Set(header[i], header[i+1])
	}
	response, err := b.client.Do(request)
	if err != nil {
		b.t.Fatal(err)
	}
	defer response.Body.Close()
	data, err := io.ReadAll(response.Body)
	if err != nil {
		b.t.Fatal(err)
	}
	return response.StatusCode, data
}

func (b *browser) call(method, path string, input, output any) {
	b.t.Helper()
	body, err := json.Marshal(input)
	if err != nil {
		b.t.Fatal(err)
	}
	status, data := b.do(method, path, "application/json", bytes.NewReader(body))
	if status != http.StatusOK {
		b.t.Fatalf("%s %s: %d %s", method, path, status, data)
	}
	if output != nil {
		if err := json.Unmarshal(data, output); err != nil {
			b.t.Fatalf("%s: %v: %s", path, err, data)
		}
	}
}

func (b *browser) view() (view friendchat.View) {
	b.t.Helper()
	b.call(http.MethodGet, "/api/friends", nil, &view)
	return view
}

func (b *browser) chat(contact string, r friendchat.Request) (page friendchat.Page) {
	b.t.Helper()
	r.Kind, r.TargetID = "direct", contact
	b.call(http.MethodPost, "/api/friends/chat", r, &page)
	return page
}

func (b *browser) wait(what string, done func() bool) {
	b.t.Helper()
	for deadline := time.Now().Add(20 * time.Second); !done(); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			b.t.Fatalf("too long: %s", what)
		}
	}
}

// open logs in and connects the page. The cookies of the client decide who it is.
func openPage(t *testing.T, origin string, client *http.Client, name string) *browser {
	t.Helper()
	b := &browser{t: t, origin: origin, client: client, kinds: make(chan string, 256)}
	if status, data := b.do(http.MethodPost, "/api/session", "application/json", strings.NewReader(`{"nickname":"`+name+`"}`)); status != http.StatusCreated {
		t.Fatalf("login of %s: %d %s", name, status, data)
	}
	ws, _, err := websocket.Dial(t.Context(), "wss"+strings.TrimPrefix(origin, "https")+"/api/events", &websocket.DialOptions{
		HTTPClient: client, HTTPHeader: http.Header{"Origin": {origin}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ws.CloseNow() })
	ws.SetReadLimit(1 << 20)
	connected := make(chan struct{})
	go func() {
		ready := false
		for {
			_, raw, err := ws.Read(context.Background())
			if err != nil {
				return
			}
			var event struct{ Type, Kind, Status string }
			_ = json.Unmarshal(raw, &event)
			if event.Type == "friends" {
				select {
				case b.kinds <- event.Kind:
				default:
				}
			}
			if !ready && event.Status == "connected" {
				ready = true
				close(connected)
			}
		}
	}()
	select {
	case <-connected:
	case <-time.After(20 * time.Second):
		t.Fatalf("%s did not connect", name)
	}
	return b
}

func TestFriendsInBrowsers(t *testing.T) {
	dir := t.TempDir()
	server, err := testserver.New(filepath.Join(dir, "server"))
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.Background())
	stopped := make(chan error, 1)
	go func() { stopped <- server.Run(ctx) }()
	t.Cleanup(func() {
		stop()
		if err := <-stopped; err != nil {
			t.Errorf("server: %v", err)
		}
	})
	pins := filepath.Join(dir, "pins.json")
	if err := identity.CheckOrTrust(pins, server.Endpoint, server.Key); err != nil {
		t.Fatal(err)
	}
	httpServer := httptest.NewUnstartedServer(nil)
	origin := "https://" + httpServer.Listener.Addr().String()
	cfg := config.Config{LoginMode: "nickname", Origin: origin, Endpoint: server.Endpoint, StateDir: dir,
		SessionTTL: time.Minute, ReconnectGrace: 10 * time.Second, MaxSessions: 4}
	manager := session.NewManager(cfg, pins, nil)
	t.Cleanup(manager.Close)
	httpServer.Config.Handler = New(cfg, manager)
	httpServer.StartTLS()
	t.Cleanup(httpServer.Close)
	newClient := func() *http.Client {
		jar, _ := cookiejar.New(nil)
		return &http.Client{Transport: httpServer.Client().Transport, Jar: jar}
	}

	ann, bob := openPage(t, origin, newClient(), "Ann"), openPage(t, origin, newClient(), "Bob")
	annContact, bobContact := ann.view().Contact, bob.view().Contact
	if annContact == "" || annContact == bobContact {
		t.Fatalf("contacts %q and %q", annContact, bobContact)
	}
	// Another site can neither read nor change anything.
	if status, _ := ann.do(http.MethodPost, "/api/friends", "application/json", strings.NewReader(`{"action":"register"}`), "Origin", "https://evil.example"); status != http.StatusForbidden {
		t.Errorf("a foreign origin: %d", status)
	}
	if status, _ := (&browser{t: t, origin: origin, client: newClient()}).do(http.MethodGet, "/api/friends", "", nil); status != http.StatusUnauthorized {
		t.Errorf("no session: %d", status)
	}
	for _, b := range []*browser{ann, bob} {
		// The port of the server's network arrives with its state.
		b.wait("register", func() bool {
			status, _ := b.do(http.MethodPost, "/api/friends", "application/json", strings.NewReader(`{"action":"register"}`))
			return status == http.StatusOK
		})
		b.wait("online", func() bool { return b.view().Online })
	}
	ann.call(http.MethodPost, "/api/friends", map[string]string{"action": "add", "contact": bobContact, "name": "Bob"}, nil)
	bob.call(http.MethodPost, "/api/friends", map[string]string{"action": "add", "contact": annContact, "name": "Ann"}, nil)

	sent := ann.chat(bobContact, friendchat.Request{Operation: "send", Text: "hi", ClientID: "c1"}).Messages[0]
	var got friendchat.Message
	bob.wait("the message", func() bool {
		page := bob.chat(annContact, friendchat.Request{Operation: "history", Cursor: "0"})
		if len(page.Messages) == 1 {
			got = page.Messages[0]
		}
		return got.ID != ""
	})
	if got.Text != "hi" || got.SenderID != annContact {
		t.Errorf("Bob has %+v", got)
	}
	ann.wait("the delivery", func() bool {
		page := ann.chat(bobContact, friendchat.Request{Operation: "history", Cursor: "0"})
		return page.Messages[0].ID == sent.ID && page.Messages[0].Status == "delivered"
	})
	var kinds []string
	for len(bob.kinds) > 0 {
		kinds = append(kinds, <-bob.kinds)
	}
	if !slices.Contains(kinds, "message") {
		t.Errorf("the page was told %v", kinds)
	}
	var people map[string]string
	ann.wait("Bob among the accounts of the server", func() bool {
		ann.call(http.MethodGet, "/api/friends/people", nil, &people)
		return len(people) == 1
	})
	for _, contact := range people {
		if contact != bobContact {
			t.Errorf("people %v", people)
		}
	}

	// A picture larger than one request goes through the gateway encrypted.
	picture := image.NewGray(image.Rect(0, 0, 2400, 2000))
	noise := rand.NewChaCha8([32]byte{})
	_, _ = noise.Read(picture.Pix)
	var content bytes.Buffer
	if err := png.Encode(&content, picture); err != nil {
		t.Fatal(err)
	}
	var upload struct {
		ID         string
		ChunkBytes int
	}
	ann.call(http.MethodPost, "/api/friends/uploads", map[string]int{"size": 12}, &upload)
	incomplete := "/api/friends/uploads/" + upload.ID
	if status, _ := ann.do(http.MethodPatch, incomplete, "application/octet-stream", strings.NewReader("ab"), "Upload-Offset", "0"); status != http.StatusOK {
		t.Fatalf("partial upload: %d", status)
	}
	body, err := json.Marshal(map[string]string{"contact": bobContact, "name": "partial.txt"})
	if err != nil {
		t.Fatal(err)
	}
	if status, data := ann.do(http.MethodPost, incomplete, "application/json", bytes.NewReader(body)); status != http.StatusConflict || !bytes.Contains(data, []byte(session.ErrIncompleteUpload.Error())) {
		t.Fatalf("incomplete upload: %d %s", status, data)
	}
	if status, _ := ann.do(http.MethodPatch, incomplete, "application/octet-stream", strings.NewReader("more"), "Upload-Offset", "2"); status != http.StatusConflict {
		t.Fatalf("staging slot still open: %d", status)
	}
	ann.call(http.MethodPost, "/api/friends/uploads", map[string]int{"size": content.Len()}, &upload)
	if upload.ChunkBytes != fileapi.ChunkSize {
		t.Fatalf("upload %+v", upload)
	}
	path := "/api/friends/uploads/" + upload.ID
	offset := 0
	for part := range slices.Chunk(content.Bytes(), upload.ChunkBytes) {
		if status, data := ann.do(http.MethodPatch, path, "application/octet-stream", bytes.NewReader(part), "Upload-Offset", strconv.Itoa(offset)); status != http.StatusOK {
			t.Fatalf("chunk at %d: %d %s", offset, status, data)
		}
		offset += len(part)
	}
	if status, _ := ann.do(http.MethodPatch, path, "application/octet-stream", strings.NewReader("more"), "Upload-Offset", strconv.Itoa(offset)); status != http.StatusConflict {
		t.Errorf("bytes over the promised size: %d", status)
	}
	var task friendchat.Task
	ann.call(http.MethodPost, path, map[string]string{"contact": bobContact, "name": "sun.png"}, &task)
	ann.wait("the upload", func() bool {
		var queue []friendchat.Task
		ann.call(http.MethodGet, "/api/friends/transfers", nil, &queue)
		i := slices.IndexFunc(queue, func(t friendchat.Task) bool { return t.ID == task.ID })
		if i < 0 {
			t.Fatal("the transfer is lost")
		}
		task = queue[i]
		return task.State == "ready"
	})
	uploadMessage := friendchat.Request{Operation: "send", AttachmentIDs: []string{task.AttachmentID}, ClientID: "c2"}
	uploaded := ann.chat(bobContact, uploadMessage).Messages[0]
	if retry := ann.chat(bobContact, uploadMessage).Messages[0]; retry.ID != uploaded.ID {
		t.Fatal("upload retried as a second message")
	}
	var file string
	bob.wait("the file", func() bool {
		page := bob.chat(annContact, friendchat.Request{Operation: "history", Cursor: "0"})
		if len(page.Messages) == 2 && len(page.Messages[1].AttachmentIDs) == 1 {
			file = page.Messages[1].AttachmentIDs[0]
		}
		return file != ""
	})
	var known []files.Attachment
	bob.call(http.MethodGet, "/api/friends/files?id="+file, nil, &known)
	if len(known) != 1 || known[0].Name != "sun.png" {
		t.Errorf("the file is %+v", known)
	}
	if status, data := bob.do(http.MethodGet, "/api/friends/files/"+file+"/content", "", nil); status != http.StatusOK || !bytes.Equal(data, content.Bytes()) {
		t.Errorf("content: %d, %d bytes of %d", status, len(data), content.Len())
	}
	if status, data := bob.do(http.MethodGet, "/api/friends/files/"+file+"/preview", "", nil); status != http.StatusOK || http.DetectContentType(data) != "image/jpeg" {
		t.Errorf("preview: %d, %d bytes", status, len(data))
	}
	if status, _ := bob.do(http.MethodGet, "/api/friends/files/999999/content", "", nil); status != http.StatusNotFound {
		t.Errorf("a file that is not there: %d", status)
	}

	// Another browser becomes Ann with her copy, and Ann's messages come along.
	status, copied := ann.do(http.MethodPost, "/api/friends/backup", "application/json", strings.NewReader(`{"password":"long password"}`))
	if status != http.StatusOK {
		t.Fatalf("backup: %d %s", status, copied)
	}
	restore := func(b *browser, replace bool) (int, []byte) {
		body, _ := json.Marshal(map[string]any{"password": "long password", "copy": copied, "replace": replace})
		return b.do(http.MethodPost, "/api/friends/restore", "application/json", bytes.NewReader(body))
	}
	next := openPage(t, origin, newClient(), "Next")
	if status, data := restore(next, false); status != http.StatusConflict || !strings.Contains(string(data), "friends-other-identity") {
		t.Errorf("restore over another key: %d %s", status, data)
	}
	if !next.view().Available {
		t.Error("the messages are closed after a refusal")
	}
	if status, data := restore(next, true); status != http.StatusOK {
		t.Fatalf("restore: %d %s", status, data)
	}
	if status, _ := next.do(http.MethodGet, "/api/friends", "", nil); status != http.StatusUnauthorized {
		t.Errorf("the old session goes on: %d", status)
	}
	time.Sleep(5 * time.Second) // an account may not log in more often
	next = openPage(t, origin, next.client, "Next")
	if view := next.view(); view.Contact != annContact {
		t.Errorf("restored %q, not %q", view.Contact, annContact)
	}
	// The gateway's only registration can be removed and added again.
	registered := bob.view()
	if len(registered.Servers) != 1 {
		t.Fatalf("registrations: %+v", registered.Servers)
	}
	relay := registered.Servers[0].Server.Server
	bob.call(http.MethodPost, "/api/friends", map[string]string{"action": "remove-server", "contact": relay}, nil)
	if view := bob.view(); view.Online || len(view.Servers) != 0 || view.Contact != bobContact {
		t.Fatalf("after unlinking: %+v", view)
	}
	bob.call(http.MethodPost, "/api/friends", map[string]string{"action": "register"}, nil)
	bob.wait("registered again", func() bool { return bob.view().Online })
}
