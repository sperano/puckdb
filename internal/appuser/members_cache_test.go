package appuser

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testMembersTTL = time.Minute

// fakeClock is a settable clock.
type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// scriptedLoader returns its members (or err) and counts its reads.
type scriptedLoader struct {
	mu      sync.Mutex
	members Members
	err     error
	reads   int
}

func (l *scriptedLoader) load(context.Context) (Members, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.reads++
	return l.members, l.err
}

func (l *scriptedLoader) set(t *testing.T, yaml string, err error) {
	t.Helper()
	members, perr := ParseMembers([]byte(yaml))
	require.NoError(t, perr)
	l.mu.Lock()
	defer l.mu.Unlock()
	l.members, l.err = members, err
}

func nameOf(t *testing.T, members Members, email string) string {
	t.Helper()
	member, ok := members.Lookup(email)
	if !ok {
		return ""
	}
	return member.Name
}

func TestMemberCache_RereadsAfterTheTTL(t *testing.T) {
	ctx := context.Background()
	clock := &fakeClock{now: time.Date(2026, 12, 28, 18, 0, 0, 0, time.UTC)}
	loader := &scriptedLoader{}
	loader.set(t, "jean@example.com: {name: Jean}\n", nil)
	cache, err := NewMemberCache(ctx, loader.load, testMembersTTL, clock.Now)
	require.NoError(t, err)
	assert.Equal(t, 1, loader.reads, "read once at creation")

	loader.set(t, "jean@example.com: {name: Jean-Luc}\n", nil)
	clock.Advance(testMembersTTL - time.Second)
	assert.Equal(t, "Jean", nameOf(t, cache.Current(ctx), "jean@example.com"), "within the TTL")
	assert.Equal(t, 1, loader.reads)

	clock.Advance(time.Second)
	assert.Equal(t, "Jean-Luc", nameOf(t, cache.Current(ctx), "jean@example.com"), "an edit applies once the TTL passed")
	assert.Equal(t, 2, loader.reads)
	assert.Equal(t, "Jean-Luc", nameOf(t, cache.Current(ctx), "jean@example.com"))
	assert.Equal(t, 2, loader.reads, "a fresh read serves another TTL")
}

func TestMemberCache_FailedReadKeepsThePreviousMembers(t *testing.T) {
	ctx := context.Background()
	clock := &fakeClock{now: time.Date(2026, 12, 28, 18, 0, 0, 0, time.UTC)}
	loader := &scriptedLoader{}
	loader.set(t, "jean@example.com: {name: Jean}\n", nil)
	cache, err := NewMemberCache(ctx, loader.load, testMembersTTL, clock.Now)
	require.NoError(t, err)

	loader.set(t, "", errors.New("connection refused"))
	clock.Advance(testMembersTTL)
	assert.Equal(t, "Jean", nameOf(t, cache.Current(ctx), "jean@example.com"), "the previous members")
	assert.Equal(t, 2, loader.reads)
	assert.Equal(t, "Jean", nameOf(t, cache.Current(ctx), "jean@example.com"))
	assert.Equal(t, 2, loader.reads, "no retry before another TTL")

	loader.set(t, "jean@example.com: {name: Jean-Luc}\n", nil)
	clock.Advance(testMembersTTL)
	assert.Equal(t, "Jean-Luc", nameOf(t, cache.Current(ctx), "jean@example.com"), "retried after the TTL")
}

func TestNewMemberCache_FailsWhenTheFirstReadFails(t *testing.T) {
	refused := errors.New("connection refused")
	loader := &scriptedLoader{err: refused}
	_, err := NewMemberCache(context.Background(), loader.load, testMembersTTL, time.Now)
	require.ErrorIs(t, err, refused)
}

func TestMemberCache_OneReadAtATime(t *testing.T) {
	ctx := context.Background()
	clock := &fakeClock{now: time.Date(2026, 12, 28, 18, 0, 0, 0, time.UTC)}
	first, err := ParseMembers([]byte("jean@example.com: {name: Jean}\n"))
	require.NoError(t, err)
	second, err := ParseMembers([]byte("jean@example.com: {name: Jean-Luc}\n"))
	require.NoError(t, err)
	inRead, release := make(chan struct{}), make(chan struct{})
	reads := 0
	load := func(ctx context.Context) (Members, error) {
		if reads++; reads == 1 {
			return first, nil
		}
		close(inRead)
		<-release
		assert.NoError(t, ctx.Err(), "the read is detached from the request")
		return second, nil
	}
	cache, err := NewMemberCache(ctx, load, testMembersTTL, clock.Now)
	require.NoError(t, err)
	clock.Advance(testMembersTTL)

	requestCtx, cancel := context.WithCancel(ctx)
	done := make(chan Members, 1)
	go func() { done <- cache.Current(requestCtx) }()
	<-inRead
	cancel()
	assert.Equal(t, "Jean", nameOf(t, cache.Current(ctx), "jean@example.com"), "a request during a read serves the previous members")
	close(release)
	assert.Equal(t, "Jean-Luc", nameOf(t, <-done, "jean@example.com"))
	assert.Equal(t, 2, reads)
	assert.Equal(t, "Jean-Luc", nameOf(t, cache.Current(ctx), "jean@example.com"))
}
