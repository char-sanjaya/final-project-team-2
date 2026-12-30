package main

import (
	"crypto/subtle"
	"net/http"
	"strings"
)

const (
	roleDonor        = "donor"
	roleOrganization = "organization"
)

type identity struct {
	role string
	id   string
}

type identityHandler func(http.ResponseWriter, *http.Request, identity)

func (a *application) authenticate(r *http.Request) (identity, bool) {
	parts := strings.Fields(r.Header.Get("Authorization"))
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		return identity{}, false
	}
	for token, actor := range a.auth {
		if subtle.ConstantTimeCompare([]byte(parts[1]), []byte(token)) == 1 {
			return actor, true
		}
	}
	return identity{}, false
}

func (a *application) requireRole(role string, next identityHandler) http.Handler {
	return a.requireRoleEither(role, "", next)
}

func (a *application) requireRoleEither(first, second string, next identityHandler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		actor, ok := a.authenticate(r)
		if !ok {
			w.Header().Set("WWW-Authenticate", `Bearer`)
			writeError(w, http.StatusUnauthorized, "valid Bearer token required")
			return
		}
		if actor.role != first && actor.role != second {
			writeError(w, http.StatusForbidden, "token role is not allowed")
			return
		}
		next(w, r, actor)
	})
}
