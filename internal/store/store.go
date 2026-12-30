// Package store keeps the app's own state in PostgreSQL: which ownCloud
// account belongs to a person, and the browsers that may use the picker as
// them.
package store

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var migrations embed.FS

// MinPostgresMajor is the oldest supported PostgreSQL major version.
const MinPostgresMajor = 16

// Store is the PostgreSQL store.
type Store struct {
	pool *pgxpool.Pool
	aead cipher.AEAD
	now  func() time.Time
}

// Open connects to the database at dsn and applies pending migrations. key
// encrypts tokens and has 32 bytes.
func Open(ctx context.Context, dsn string, key []byte) (*Store, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("store: %w", err)
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, fmt.Errorf("store: %w", err)
	}
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return nil, fmt.Errorf("store: connect: %w", err)
	}
	s := &Store{pool: pool, aead: aead, now: time.Now}
	if err := s.checkVersion(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	if err := s.migrate(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	return s, nil
}

// Close closes the connections.
func (s *Store) Close() { s.pool.Close() }

func (s *Store) checkVersion(ctx context.Context) error {
	var num int
	if err := s.pool.QueryRow(ctx, "SELECT current_setting('server_version_num')::int").Scan(&num); err != nil {
		return fmt.Errorf("store: read the server version: %w", err)
	}
	if num/10000 < MinPostgresMajor {
		return fmt.Errorf("store: PostgreSQL %d or newer is required, the server is %d", MinPostgresMajor, num/10000)
	}
	return nil
}

// migrate applies the embedded migrations that haven't been applied yet,
// each in its own transaction. An advisory lock keeps two instances from
// migrating at once.
func (s *Store) migrate(ctx context.Context) error {
	names, err := fs.Glob(migrations, "migrations/*.sql")
	if err != nil {
		return err
	}
	slices.Sort(names)
	conn, err := s.pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()
	const lock = 0x6d625f6f6331 // "mb_oc1"
	if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock($1)", lock); err != nil {
		return fmt.Errorf("store: lock for migrations: %w", err)
	}
	defer func() { _, _ = conn.Exec(context.WithoutCancel(ctx), "SELECT pg_advisory_unlock($1)", lock) }()
	if _, err := conn.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		version text PRIMARY KEY, applied_at timestamptz NOT NULL)`); err != nil {
		return fmt.Errorf("store: create schema_migrations: %w", err)
	}
	for _, name := range names {
		version := strings.TrimSuffix(strings.TrimPrefix(name, "migrations/"), ".sql")
		var done bool
		if err := conn.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM schema_migrations WHERE version = $1)", version).Scan(&done); err != nil {
			return err
		}
		if done {
			continue
		}
		sql, err := migrations.ReadFile(name)
		if err != nil {
			return err
		}
		err = pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, string(sql)); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, "INSERT INTO schema_migrations (version, applied_at) VALUES ($1, $2)", version, s.now())
			return err
		})
		if err != nil {
			return fmt.Errorf("store: migration %s: %w", version, err)
		}
	}
	return nil
}

// Connection is a person's ownCloud account.
type Connection struct {
	ActorID uuid.UUID
	// AccountName is what ownCloud calls the person.
	AccountName  string
	AccessToken  string
	RefreshToken string
	// ExpiresAt is when AccessToken expires.
	ExpiresAt time.Time
}

// ErrNotConnected means that the person has no ownCloud account connected.
var ErrNotConnected = errors.New("store: not connected")

// SaveConnection adds or replaces a person's connection.
func (s *Store) SaveConnection(ctx context.Context, c Connection) error {
	return s.save(ctx, s.pool, c)
}

type querier interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func (s *Store) save(ctx context.Context, q querier, c Connection) error {
	_, err := q.Exec(ctx, `INSERT INTO connections (actor_id, account_name, access_token, refresh_token, expires_at, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $6)
		ON CONFLICT (actor_id) DO UPDATE SET account_name = EXCLUDED.account_name, access_token = EXCLUDED.access_token,
			refresh_token = EXCLUDED.refresh_token, expires_at = EXCLUDED.expires_at, updated_at = EXCLUDED.updated_at`,
		c.ActorID, c.AccountName, s.seal(c.ActorID, "access", c.AccessToken), s.seal(c.ActorID, "refresh", c.RefreshToken),
		c.ExpiresAt, s.now())
	return err
}

// Connection returns a person's connection, or ErrNotConnected.
func (s *Store) Connection(ctx context.Context, actorID uuid.UUID) (*Connection, error) {
	return s.connection(ctx, s.pool, actorID, "")
}

func (s *Store) connection(ctx context.Context, q querier, actorID uuid.UUID, lock string) (*Connection, error) {
	c := Connection{ActorID: actorID}
	var access, refresh []byte
	err := q.QueryRow(ctx, "SELECT account_name, access_token, refresh_token, expires_at FROM connections WHERE actor_id = $1"+lock, actorID).
		Scan(&c.AccountName, &access, &refresh, &c.ExpiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotConnected
	}
	if err != nil {
		return nil, err
	}
	if c.AccessToken, err = s.open(actorID, "access", access); err != nil {
		return nil, err
	}
	if c.RefreshToken, err = s.open(actorID, "refresh", refresh); err != nil {
		return nil, err
	}
	return &c, nil
}

// UpdateConnection changes a person's connection while no other request
// can: a refresh token often works only once. change edits the connection,
// or returns false to delete it. An error from change changes nothing.
func (s *Store) UpdateConnection(ctx context.Context, actorID uuid.UUID, change func(*Connection) (keep bool, err error)) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		c, err := s.connection(ctx, tx, actorID, " FOR UPDATE")
		if err != nil {
			return err
		}
		keep, err := change(c)
		if err != nil {
			return err
		}
		if !keep {
			_, err = tx.Exec(ctx, "DELETE FROM connections WHERE actor_id = $1", actorID)
			return err
		}
		c.ActorID = actorID
		return s.save(ctx, tx, *c)
	})
}

// DeleteConnection forgets a person's account and signs their browsers out.
func (s *Store) DeleteConnection(ctx context.Context, actorID uuid.UUID) error {
	_, err := s.pool.Exec(ctx, "DELETE FROM connections WHERE actor_id = $1", actorID)
	return err
}

// AddSession lets the holder of a token with this hash act as a person who
// is connected, until expires.
func (s *Store) AddSession(ctx context.Context, tokenHash []byte, actorID uuid.UUID, expires time.Time) error {
	if _, err := s.pool.Exec(ctx, "DELETE FROM sessions WHERE expires_at <= $1", s.now()); err != nil {
		return err
	}
	_, err := s.pool.Exec(ctx, "INSERT INTO sessions (token_hash, actor_id, expires_at) VALUES ($1, $2, $3)", tokenHash, actorID, expires)
	return err
}

// SessionActor returns the person a session belongs to, or false when the
// session doesn't exist or has expired.
func (s *Store) SessionActor(ctx context.Context, tokenHash []byte) (uuid.UUID, bool, error) {
	var id uuid.UUID
	err := s.pool.QueryRow(ctx, "SELECT actor_id FROM sessions WHERE token_hash = $1 AND expires_at > $2", tokenHash, s.now()).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, false, nil
	}
	return id, err == nil, err
}

// seal encrypts a token. Its owner and purpose are authenticated, so a row's
// value can't be moved to another person or column.
func (s *Store) seal(actorID uuid.UUID, purpose, token string) []byte {
	return s.aead.Seal(nil, nil, []byte(token), []byte(purpose+":"+actorID.String())) //nolint:gosec // the cipher makes a random nonce itself
}

func (s *Store) open(actorID uuid.UUID, purpose string, sealed []byte) (string, error) {
	b, err := s.aead.Open(nil, nil, sealed, []byte(purpose+":"+actorID.String()))
	if err != nil {
		return "", errors.New("store: a token can't be decrypted; was MEADOWBOARD_OWNCLOUD_SECRET_KEY changed?")
	}
	return string(b), nil
}
