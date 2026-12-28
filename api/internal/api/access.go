package api

import (
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/getkin/kin-openapi/openapi3"

	"github.com/samirahafezi/corkboard/api/internal/users"
)

// allowedRolesKey is the spec extension that limits an operation to some roles.
const allowedRolesKey = "x-allowed-roles"

// accessRule says who may call an operation.
type accessRule struct {
	// public operations opt out of sign-in with `security: []`.
	public bool
	// roles, when set, limits the operation to these roles. When empty, any
	// signed-in user may call it.
	roles []string
}

// accessRules maps a route pattern, such as "GET /me", to its rule. The
// patterns match http.Request.Pattern for the routes the generated code
// registers.
type accessRules map[string]accessRule

// loadAccessRules reads every operation's rule from the spec, so the spec
// stays the single source of truth for who can call what.
func loadAccessRules(spec *openapi3.T) (accessRules, error) {
	rules := accessRules{}
	for path, item := range spec.Paths.Map() {
		for method, op := range item.Operations() {
			rule := accessRule{
				public: op.Security != nil && len(*op.Security) == 0,
			}

			if raw, ok := op.Extensions[allowedRolesKey]; ok {
				roles, err := parseRoles(raw)
				if err != nil {
					return nil, fmt.Errorf("%s %s: %s: %w", method, path, allowedRolesKey, err)
				}
				if rule.public {
					return nil, fmt.Errorf("%s %s: a public operation can't have %s", method, path, allowedRolesKey)
				}
				rule.roles = roles
			}

			rules[strings.ToUpper(method)+" "+path] = rule
		}
	}
	return rules, nil
}

func parseRoles(raw any) ([]string, error) {
	list, ok := raw.([]any)
	if !ok || len(list) == 0 {
		return nil, fmt.Errorf("want a non-empty list of roles, got %v", raw)
	}
	roles := make([]string, 0, len(list))
	for _, item := range list {
		role, ok := item.(string)
		if !ok || !users.ValidRole(role) {
			return nil, fmt.Errorf("%v is not a role", item)
		}
		roles = append(roles, role)
	}
	return roles, nil
}

// requireAccess rejects requests that the route's rule doesn't allow, before
// the handler runs or the body is read. It runs after routing, so
// r.Pattern names the matched route. A route with no rule requires sign-in,
// so a mistake leaves an endpoint closed rather than open.
func requireAccess(rules accessRules) MiddlewareFunc {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			rule := rules[r.Pattern] // the zero rule requires sign-in
			if rule.public {
				next.ServeHTTP(w, r)
				return
			}

			s, ok := sessionFromContext(r.Context())
			if !ok {
				writeError(w, http.StatusUnauthorized, "Sign in to continue.")
				return
			}
			if len(rule.roles) > 0 && !slices.Contains(rule.roles, s.user.Role) {
				writeError(w, http.StatusForbidden, "You don't have access to this.")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
