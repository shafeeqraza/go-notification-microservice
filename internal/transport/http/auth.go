package httpapi

import (
	"context"
	"net/http"
	"regexp"
	"strings"

	"notification-service/internal/notification/application"
)

type principalKey struct{}

func PrincipalFromContext(ctx context.Context) (application.Principal, bool) {
	p, ok := ctx.Value(principalKey{}).(application.Principal)
	return p, ok
}

var subjectID = regexp.MustCompile(`^[a-zA-Z0-9._@-]+$`)
var scopeList = regexp.MustCompile(`^[a-zA-Z0-9:._-]+( [a-zA-Z0-9:._-]+)*$`)

// The API listener authenticates the assigned Envoy certificate before any handler runs.
func requirePrincipal(senders []string, permission string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, verified := verifiedPrincipal(r)
		if !verified {
			w.Header().Set("WWW-Authenticate", "Bearer")
			fail(w, 401)
			return
		}

		if !p.Allows(permission, senders) {
			fail(w, 403)
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), principalKey{}, p)))
	}
}

// verifiedPrincipal reads the identity supplied by the authenticated sidecar.
func verifiedPrincipal(r *http.Request) (application.Principal, bool) {
	if r.TLS == nil || len(r.TLS.VerifiedChains) == 0 {
		return application.Principal{}, false
	}
	kinds := r.Header.Values("X-PMF-Principal-Type")
	if len(kinds) != 1 || (kinds[0] != "user" && kinds[0] != "service") {
		return application.Principal{}, false
	}
	ids := r.Header.Values("X-PMF-Principal-ID")
	if len(ids) != 1 || !subjectID.MatchString(ids[0]) {
		return application.Principal{}, false
	}
	scopes := r.Header.Values("X-PMF-Scopes")
	if len(scopes) > 1 || (len(scopes) == 1 && scopes[0] != "" && !scopeList.MatchString(scopes[0])) {
		return application.Principal{}, false
	}
	return application.Principal{Kind: kinds[0], ID: ids[0], Scopes: strings.Fields(r.Header.Get("X-PMF-Scopes"))}, true
}
