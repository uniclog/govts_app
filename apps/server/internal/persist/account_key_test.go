package persist

import (
	"database/sql"
	"errors"
	"testing"
)

func TestAccountByKeyDoesNotRegister(t *testing.T) {
	store := openDeletionStore(t)
	key := [32]byte{1}
	for range 2 {
		if _, err := store.AccountByKey(t.Context(), key); !errors.Is(err, sql.ErrNoRows) {
			t.Fatalf("an unknown key: %v", err)
		}
	}
	created, err := store.FindOrCreateAccount(t.Context(), key, "Ann")
	if err != nil {
		t.Fatal(err)
	}
	if found, err := store.AccountByKey(t.Context(), key); err != nil || found != created {
		t.Errorf("got %+v, %v, want %+v", found, err, created)
	}
}
