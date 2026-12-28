package appuser

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rs/zerolog/log"
)

const (
	// MembersCacheTTL is how long a MemberCache serves the members it read
	// before reading them again, so an edit of app_members applies within it
	// without a restart.
	MembersCacheTTL = 30 * time.Second
	// membersLoadTimeout bounds one read of the members, which runs detached
	// from the request that started it.
	membersLoadTimeout = 5 * time.Second
)

// MemberLoader reads an instance's current members (PGStore.Members).
type MemberLoader func(ctx context.Context) (Members, error)

// MemberCache is a MemberDirectory over a MemberLoader: it serves the members
// it read last and reads them again once they are older than its TTL. One
// request at a time reads; the others meanwhile serve the previous members.
// A failed read is logged and keeps the previous members for another TTL.
type MemberCache struct {
	load MemberLoader
	ttl  time.Duration
	now  func() time.Time

	current   atomic.Pointer[cachedMembers]
	refreshMu sync.Mutex
}

// cachedMembers is one read of the members and when it happened (or last
// failed).
type cachedMembers struct {
	members Members
	at      time.Time
}

// NewMemberCache reads the members once, failing when that read fails, and
// returns a cache serving them for ttl at a time, timed by now.
func NewMemberCache(ctx context.Context, load MemberLoader, ttl time.Duration, now func() time.Time) (*MemberCache, error) {
	members, err := load(ctx)
	if err != nil {
		return nil, err
	}
	c := &MemberCache{load: load, ttl: ttl, now: now}
	c.current.Store(&cachedMembers{members: members, at: now()})
	return c, nil
}

// Current implements MemberDirectory.
func (c *MemberCache) Current(ctx context.Context) Members {
	cur := c.current.Load()
	if c.now().Sub(cur.at) < c.ttl {
		return cur.members
	}
	if !c.refreshMu.TryLock() {
		return cur.members // another request is reading them
	}
	defer c.refreshMu.Unlock()
	if cur = c.current.Load(); c.now().Sub(cur.at) < c.ttl {
		return cur.members
	}
	return c.refresh(ctx, cur.members)
}

// refresh reads the members, keeping previous on failure.
func (c *MemberCache) refresh(ctx context.Context, previous Members) Members {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), membersLoadTimeout)
	defer cancel()
	members, err := c.load(ctx)
	if err != nil {
		log.Warn().Err(err).Int("members", previous.Len()).Msg("read members failed; keeping the previous members")
		members = previous
	}
	c.current.Store(&cachedMembers{members: members, at: c.now()})
	return members
}
