package filetransfer

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"uniclog.io/sonoryx/apps/server/internal/modules"
	modulefixture "uniclog.io/sonoryx/apps/server/testsupport/modules"
	api "uniclog.io/sonoryx/sdk/modules"
)

func TestModulesOwnerInstallationPersistenceAndSecretRedaction(t *testing.T) {
	f := fileFixture(t)
	ctx := context.Background()
	directory := t.TempDir()
	m, err := modules.New(ctx, f.store, directory)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	f.s.SetModules(m)
	path := "/files/v1/admin/modules"
	expectStatus(t, f.call("GET", path, 0, nil, nil), 403)
	if err = f.store.SetOwner(ctx, f.users[0].ID); err != nil {
		t.Fatal(err)
	}
	request := api.Request{Action: "install", Package: modulefixture.Package(t)}
	b, _ := json.Marshal(request)
	expectStatus(t, f.call("POST", path, 1, b, nil), 403)
	expectStatus(t, f.call("POST", path, 0, b, nil), 200)
	secret := "123456:" + strings.Repeat("x", 30)
	b, _ = json.Marshal(api.Request{Action: "save", ID: "telegram-notifications", Settings: &api.Settings{Values: map[string]string{"token": secret, "chatId": "@channel", "template": "{user}"}, Enabled: true}})
	w := f.call("POST", path, 0, b, nil)
	expectStatus(t, w, 200)
	if strings.Contains(w.Body.String(), secret) || !strings.Contains(w.Body.String(), `"token":true`) {
		t.Fatal("secret exposed or missing status")
	}
	audit, err := f.store.AuditPage(ctx, 0, 20)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range audit {
		if strings.Contains(a.Detail, secret) {
			t.Fatal("token in audit")
		}
	}
	restored, err := modules.New(ctx, f.store, directory)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(restored.Close)
	if v := restored.View(); len(v.Modules) != 1 || !v.Modules[0].Secrets["token"] || !v.Modules[0].Enabled {
		t.Fatalf("restore: %+v", v)
	}
	expectStatus(t, f.call("POST", path, 0, []byte(`{"action":"remove","id":"telegram-notifications"}`), nil), 200)
	if len(m.View().Modules) != 0 {
		t.Fatal("remove failed")
	}
}
