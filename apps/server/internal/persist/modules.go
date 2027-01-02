package persist

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

func (s *Store) ModulesState(ctx context.Context) (string, error) {
	var data string
	err := s.db.QueryRowContext(ctx, "SELECT data FROM module_state WHERE id=1").Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return data, err
}

// Settings, queue and administrative audit commit together. Audit only stores
// the action and module ID, never settings, tokens, URLs or package bytes.
func (s *Store) SaveModulesState(ctx context.Context, actor, action, detail, data string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `INSERT INTO module_state(id,data) VALUES(1,?) ON CONFLICT(id) DO UPDATE SET data=excluded.data`, data); err != nil {
		return err
	}
	if actor != "" {
		if _, err = tx.ExecContext(ctx, `INSERT INTO audit(happened_at,actor,action,detail) VALUES(?,?,?,?)`, time.Now().UTC().Format(time.RFC3339Nano), actor, action, detail); err != nil {
			return err
		}
	}
	return tx.Commit()
}
