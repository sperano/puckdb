package appuser

import (
	"context"
	"errors"
	"net/http"

	"github.com/rs/zerolog/log"
)

// identityKey carries the identity RequireIdentity verified.
type identityKey struct{}

// unauthenticatedBody is the whole 401 answer: why a token was refused stays
// in the log, not in the response.
const unauthenticatedBody = "authentication required"

// RequireIdentity returns middleware that authenticates every request with p
// before any handler runs, so no route of an instance using it answers a
// request without a valid identity, whatever its handler does. A request
// for one of the exact paths open (health probes) passes without one. A
// request without a valid identity (none, a token failing verification,
// both providers' headers) gets 401; one p could not verify for another
// reason (its signing keys unavailable, the request ended) gets 503. The
// verified identity is kept for Middleware, which then does not authenticate
// the request again.
func RequireIdentity(p Provider, open ...string) func(http.Handler) http.Handler {
	openPaths := make(map[string]struct{}, len(open))
	for _, path := range open {
		openPaths[path] = struct{}{}
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if _, ok := openPaths[r.URL.Path]; ok {
				next.ServeHTTP(w, r)
				return
			}
			identity, err := p.Authenticate(r.Context(), r.Header)
			if err != nil {
				refuse(w, r, err)
				return
			}
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), identityKey{}, identity)))
		})
	}
}

// refuse answers a request RequireIdentity could not authenticate.
func refuse(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, ErrUnauthenticated) || errors.Is(err, ErrInvalidToken) || errors.Is(err, ErrConflictingIdentities) {
		log.Debug().Err(err).Str("path", r.URL.Path).Msg("request refused without a valid identity")
		http.Error(w, unauthenticatedBody, http.StatusUnauthorized)
		return
	}
	// Debug, not Warn: during a key set outage every request lands here,
	// and the failed fetch already logged one warning (keySet.startRefresh).
	log.Debug().Err(err).Str("path", r.URL.Path).Msg("request identity could not be verified")
	http.Error(w, http.StatusText(http.StatusServiceUnavailable), http.StatusServiceUnavailable)
}

// authenticate returns the identity RequireIdentity verified for r, else
// authenticates r with provider.
func authenticate(ctx context.Context, provider Provider, r *http.Request) (Identity, error) {
	if identity, ok := r.Context().Value(identityKey{}).(Identity); ok {
		return identity, nil
	}
	return provider.Authenticate(ctx, r.Header)
}
