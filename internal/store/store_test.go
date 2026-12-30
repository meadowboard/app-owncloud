package store

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"flag"
	"log"
	"net/url"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/testcontainers/testcontainers-go"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/wait"
)

// The tests run against the newest supported PostgreSQL. Set
// MB_TEST_PG_IMAGE (for example postgres:16) to test another version.
// They are skipped with go test -short.
const defaultImage = "postgres:19"

var (
	adminDSN string
	key      = bytes.Repeat([]byte{1}, 32)
)

func TestMain(m *testing.M) {
	flag.Parse()
	if testing.Short() {
		os.Exit(m.Run())
	}
	image := os.Getenv("MB_TEST_PG_IMAGE")
	if image == "" {
		image = defaultImage
	}
	ctx := context.Background()
	c, err := tcpostgres.Run(ctx, image,
		tcpostgres.WithDatabase("postgres"),
		tcpostgres.WithUsername("app"),
		tcpostgres.WithPassword("app"),
		testcontainers.WithWaitStrategy(wait.ForLog("database system is ready to accept connections").
			WithOccurrence(2).WithStartupTimeout(2*time.Minute)),
	)
	if err != nil {
		log.Fatalf("start %q: %v", image, err) //nolint:gosec // the image name comes from the developer's own environment
	}
	if adminDSN, err = c.ConnectionString(ctx, "sslmode=disable"); err != nil {
		log.Fatal(err)
	}
	code := m.Run()
	_ = testcontainers.TerminateContainer(c)
	os.Exit(code)
}

// open returns a Store on a new, empty database.
func open(t *testing.T) *Store {
	t.Helper()
	if testing.Short() {
		t.Skip("needs PostgreSQL (run without -short)")
	}
	ctx := context.Background()
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	name := "test_" + hex.EncodeToString(b)
	admin, err := pgx.Connect(ctx, adminDSN)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = admin.Close(ctx) }()
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{name}.Sanitize()); err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(adminDSN)
	u.Path = "/" + name
	s, err := Open(ctx, u.String(), key)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}

var (
	ada   = uuid.MustParse("0193c9e2-0000-7000-8000-0000000000a1")
	grace = uuid.MustParse("0193c9e2-0000-7000-8000-0000000000a2")
)

func connection(id uuid.UUID, n string) Connection {
	return Connection{ActorID: id, AccountName: "name " + n, AccessToken: "access-" + n, RefreshToken: "refresh-" + n,
		ExpiresAt: time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)}
}

func TestConnections(t *testing.T) {
	s, ctx := open(t), context.Background()
	if _, err := s.Connection(ctx, ada); !errors.Is(err, ErrNotConnected) {
		t.Fatalf("error = %v, want ErrNotConnected", err)
	}
	for _, n := range []string{"1", "2"} {
		if err := s.SaveConnection(ctx, connection(ada, n)); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.Connection(ctx, ada)
	if err != nil {
		t.Fatal(err)
	}
	got.ExpiresAt = got.ExpiresAt.UTC()
	if *got != connection(ada, "2") {
		t.Errorf("connection = %+v", got)
	}
	if _, err := s.Connection(ctx, grace); !errors.Is(err, ErrNotConnected) {
		t.Errorf("another person: %v, want ErrNotConnected", err)
	}
	if err := s.DeleteConnection(ctx, ada); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Connection(ctx, ada); !errors.Is(err, ErrNotConnected) {
		t.Errorf("after deleting: %v, want ErrNotConnected", err)
	}
}

func TestTokensAreEncryptedForTheirOwner(t *testing.T) {
	s, ctx := open(t), context.Background()
	for id, n := range map[uuid.UUID]string{ada: "ada", grace: "grace"} {
		if err := s.SaveConnection(ctx, connection(id, n)); err != nil {
			t.Fatal(err)
		}
	}
	var access, refresh []byte
	if err := s.pool.QueryRow(ctx, "SELECT access_token, refresh_token FROM connections WHERE actor_id = $1", ada).Scan(&access, &refresh); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(access, []byte("access-ada")) || bytes.Contains(refresh, []byte("refresh-ada")) {
		t.Error("a token is stored as it is")
	}
	if _, err := s.pool.Exec(ctx, "UPDATE connections SET access_token = $1, refresh_token = $2 WHERE actor_id = $3", access, refresh, grace); err != nil {
		t.Fatal(err)
	}
	if c, err := s.Connection(ctx, grace); err == nil {
		t.Errorf("a token moved to another person works: %+v", c)
	}
}

func TestUpdateConnection_OneAtATime(t *testing.T) {
	s, ctx := open(t), context.Background()
	if err := s.SaveConnection(ctx, connection(ada, "")); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			err := s.UpdateConnection(ctx, ada, func(c *Connection) (bool, error) {
				c.AccessToken += "x"
				return true, nil
			})
			if err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if c, err := s.Connection(ctx, ada); err != nil || c.AccessToken != "access-xxxxxxxx" {
		t.Errorf("connection = %+v, %v", c, err)
	}
	failure := errors.New("no")
	err := s.UpdateConnection(ctx, ada, func(c *Connection) (bool, error) { c.AccessToken = "lost"; return true, failure })
	if !errors.Is(err, failure) {
		t.Errorf("error = %v", err)
	}
	if c, _ := s.Connection(ctx, ada); c == nil || c.AccessToken == "lost" {
		t.Error("a failed change was saved")
	}
	if err := s.UpdateConnection(ctx, ada, func(*Connection) (bool, error) { return false, nil }); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateConnection(ctx, ada, func(*Connection) (bool, error) { return true, nil }); !errors.Is(err, ErrNotConnected) {
		t.Errorf("after deleting: %v, want ErrNotConnected", err)
	}
}

func TestSessions(t *testing.T) {
	s, ctx := open(t), context.Background()
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	if err := s.AddSession(ctx, []byte("h0"), ada, now.Add(time.Hour)); err == nil {
		t.Error("a session was made for a person without a connection")
	}
	if err := s.SaveConnection(ctx, connection(ada, "")); err != nil {
		t.Fatal(err)
	}
	for hash, length := range map[string]time.Duration{"short": time.Minute, "long": time.Hour} {
		if err := s.AddSession(ctx, []byte(hash), ada, now.Add(length)); err != nil {
			t.Fatal(err)
		}
	}
	has := func(hash string) bool {
		t.Helper()
		id, ok, err := s.SessionActor(ctx, []byte(hash))
		if err != nil || ok && id != ada {
			t.Fatalf("SessionActor(%s) = %v, %v, %v", hash, id, ok, err)
		}
		return ok
	}
	if !has("short") || !has("long") || has("other") {
		t.Error("sessions aren't found by their hash")
	}
	now = now.Add(2 * time.Minute)
	if has("short") || !has("long") {
		t.Error("the short session should have expired, and only it")
	}
	if err := s.DeleteConnection(ctx, ada); err != nil {
		t.Fatal(err)
	}
	if has("long") {
		t.Error("a session outlived the connection")
	}
}
