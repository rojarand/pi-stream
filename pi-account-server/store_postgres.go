package main

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"pi-common/protocol"
)

//go:embed migrations/*.sql
var migrations embed.FS

type postgresStore struct {
	pool *pgxpool.Pool
}

// openPostgres connects, applies pending migrations and returns the store.
func openPostgres(ctx context.Context, url string, maxConns int32) (*postgresStore, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, fmt.Errorf("database URL: %w", err)
	}
	cfg.MaxConns = maxConns
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("connect to database: %w", err)
	}
	if err := migrate(ctx, pool); err != nil {
		pool.Close()
		return nil, err
	}
	return &postgresStore{pool: pool}, nil
}

func migrate(ctx context.Context, pool *pgxpool.Pool) error {
	db := stdlib.OpenDBFromPool(pool)
	defer db.Close()
	provider, err := goose.NewProvider(goose.DialectPostgres, db, mustSub(migrations, "migrations"))
	if err != nil {
		return fmt.Errorf("migrations: %w", err)
	}
	results, err := provider.Up(ctx)
	if err != nil {
		return fmt.Errorf("apply migrations: %w", err)
	}
	for _, r := range results {
		logf("database: applied migration %s", r.Source.Path)
	}
	return nil
}

func (s *postgresStore) Close() { s.pool.Close() }

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

func notFound(err error) error {
	if errors.Is(err, pgx.ErrNoRows) || errors.Is(err, sql.ErrNoRows) {
		return errNotFound
	}
	return err
}

func (s *postgresStore) CreateAccount(ctx context.Context, email, passwordHash string) (string, error) {
	var id string
	err := s.pool.QueryRow(ctx, `INSERT INTO accounts (email, password_hash) VALUES ($1, $2) RETURNING id`, email, passwordHash).Scan(&id)
	if isUniqueViolation(err) {
		return "", errEmailTaken
	}
	return id, err
}

func (s *postgresStore) AccountByEmail(ctx context.Context, email string) (account, error) {
	var a account
	var hash *string
	err := s.pool.QueryRow(ctx, `SELECT id, email, password_hash FROM accounts WHERE email = $1`, email).Scan(&a.ID, &a.Email, &hash)
	if hash != nil {
		a.PasswordHash = *hash
	}
	return a, notFound(err)
}

func (s *postgresStore) CreateSession(ctx context.Context, accountID string, refreshHash []byte, expiresAt time.Time) (string, error) {
	var id string
	err := s.pool.QueryRow(ctx, `INSERT INTO sessions (account_id, refresh_token_hash, expires_at) VALUES ($1, $2, $3) RETURNING id`,
		accountID, refreshHash, expiresAt).Scan(&id)
	return id, err
}

func (s *postgresStore) RotateSession(ctx context.Context, oldHash, newHash []byte, expiresAt time.Time) (session, error) {
	var ses session
	err := s.pool.QueryRow(ctx, `
		UPDATE sessions SET previous_refresh_token_hash = refresh_token_hash, refresh_token_hash = $2,
		       expires_at = $3, last_used_at = now()
		 WHERE refresh_token_hash = $1 AND expires_at > now()
		RETURNING id, account_id, (SELECT email FROM accounts WHERE accounts.id = sessions.account_id)`,
		oldHash, newHash, expiresAt).Scan(&ses.ID, &ses.AccountID, &ses.Email)
	if err == nil {
		return ses, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return ses, err
	}
	tag, err := s.pool.Exec(ctx, `DELETE FROM sessions WHERE previous_refresh_token_hash = $1`, oldHash)
	if err != nil {
		return ses, err
	}
	if tag.RowsAffected() > 0 {
		return ses, errTokenReused
	}
	return ses, errNotFound
}

func (s *postgresStore) DeleteSession(ctx context.Context, sessionID string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM sessions WHERE id = $1`, sessionID)
	return err
}

func (s *postgresStore) ListMachines(ctx context.Context, accountID string) ([]protocol.Machine, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT m.id, m.name, m.created_at, m.last_seen_at, c.id, c.name, c.device_id, c.status, c.last_seen_at
		  FROM machines m LEFT JOIN cameras c ON c.machine_id = m.id
		 WHERE m.account_id = $1 AND m.credential_hash IS NOT NULL
		 ORDER BY m.created_at, m.id, c.name, c.id`, accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	machines := []protocol.Machine{}
	index := map[string]int{}
	for rows.Next() {
		var m protocol.Machine
		var camID, camName, camDevice, camStatus *string
		var camSeen *time.Time
		if err := rows.Scan(&m.ID, &m.Name, &m.CreatedAt, &m.LastSeenAt, &camID, &camName, &camDevice, &camStatus, &camSeen); err != nil {
			return nil, err
		}
		i, ok := index[m.ID]
		if !ok {
			m.Cameras = []protocol.Camera{}
			machines = append(machines, m)
			i = len(machines) - 1
			index[m.ID] = i
		}
		if camID != nil {
			machines[i].Cameras = append(machines[i].Cameras, protocol.Camera{ID: *camID, Name: *camName, DeviceID: *camDevice, Status: *camStatus, LastSeenAt: camSeen})
		}
	}
	return machines, rows.Err()
}

func (s *postgresStore) CreateMachine(ctx context.Context, accountID, name string, credentialHash []byte) (string, error) {
	var id string
	err := s.pool.QueryRow(ctx, `INSERT INTO machines (account_id, name, credential_hash, last_seen_at) VALUES ($1, $2, $3, now()) RETURNING id`,
		accountID, name, credentialHash).Scan(&id)
	return id, err
}

func (s *postgresStore) RenameMachine(ctx context.Context, accountID, machineID, name string) error {
	return expectOne(s.pool.Exec(ctx, `UPDATE machines SET name = $3 WHERE id = $2 AND account_id = $1 AND credential_hash IS NOT NULL`, accountID, machineID, name))
}

func (s *postgresStore) DeleteMachine(ctx context.Context, accountID, machineID string) error {
	return expectOne(s.pool.Exec(ctx, `DELETE FROM machines WHERE id = $2 AND account_id = $1`, accountID, machineID))
}

func (s *postgresStore) MachineByCredential(ctx context.Context, credentialHash []byte) (machineIdentity, error) {
	var m machineIdentity
	err := s.pool.QueryRow(ctx, `UPDATE machines SET last_seen_at = now() WHERE credential_hash = $1 RETURNING id, account_id`, credentialHash).
		Scan(&m.MachineID, &m.AccountID)
	return m, notFound(err)
}

func (s *postgresStore) RenameCamera(ctx context.Context, accountID, cameraID, name string) error {
	return expectOne(s.pool.Exec(ctx, `
		UPDATE cameras SET name = $3
		 WHERE id = $2 AND machine_id IN (SELECT id FROM machines WHERE account_id = $1)`, accountID, cameraID, name))
}

func (s *postgresStore) ReportCameras(ctx context.Context, machineID string, cameras []protocol.ReportedCamera) ([]protocol.Camera, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var exists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM machines WHERE id = $1 AND credential_hash IS NOT NULL)`, machineID).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		return nil, errNotFound
	}
	deviceIDs := make([]string, 0, len(cameras))
	for _, c := range cameras {
		deviceIDs = append(deviceIDs, c.DeviceID)
		if _, err := tx.Exec(ctx, `
			INSERT INTO cameras (machine_id, name, device_id, status, last_seen_at) VALUES ($1, $2, $3, 'available', now())
			ON CONFLICT (machine_id, device_id) DO UPDATE SET status = 'available', last_seen_at = now()`,
			machineID, c.Name, c.DeviceID); err != nil {
			return nil, err
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE cameras SET status = 'unavailable' WHERE machine_id = $1 AND NOT (device_id = ANY($2))`, machineID, deviceIDs); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `SELECT id, name, device_id, status, last_seen_at FROM cameras WHERE machine_id = $1`, machineID)
	if err != nil {
		return nil, err
	}
	result := []protocol.Camera{}
	for rows.Next() {
		var c protocol.Camera
		if err := rows.Scan(&c.ID, &c.Name, &c.DeviceID, &c.Status, &c.LastSeenAt); err != nil {
			rows.Close()
			return nil, err
		}
		result = append(result, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Name < result[j].Name })
	return result, tx.Commit(ctx)
}

func (s *postgresStore) CameraStatus(ctx context.Context, accountID, machineID, cameraID string) (string, error) {
	var status string
	err := s.pool.QueryRow(ctx, `
		SELECT c.status FROM cameras c JOIN machines m ON m.id = c.machine_id
		 WHERE c.id = $3 AND m.id = $2 AND m.account_id = $1 AND m.credential_hash IS NOT NULL`,
		accountID, machineID, cameraID).Scan(&status)
	return status, notFound(err)
}

func expectOne(tag pgconn.CommandTag, err error) error {
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return errNotFound
	}
	return nil
}
