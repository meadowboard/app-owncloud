package connect

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
)

// sessionLength is how long a browser can use the picker before it has to
// sign in to Meadowboard again.
const sessionLength = 30 * 24 * time.Hour

func hash(token string) []byte {
	h := sha256.Sum256([]byte(token))
	return h[:]
}

// newSession returns a token that lets its holder use the picker as a
// person who is connected.
func (c *Connector) newSession(ctx context.Context, actorID uuid.UUID) (string, error) {
	token := rand.Text() + rand.Text()
	return token, c.o.Store.AddSession(ctx, hash(token), actorID, c.now().Add(sessionLength))
}

// Person returns who a request with a session's token in its Authorization
// header is from. Cookies don't count, so another site can't make a browser
// send a request as the person.
func (c *Connector) Person(r *http.Request) (uuid.UUID, bool, error) {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || token == "" {
		return uuid.Nil, false, nil
	}
	return c.o.Store.SessionActor(r.Context(), hash(token))
}
