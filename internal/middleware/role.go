package middleware

import (
	"net/http"

	"dropzone/internal/models"
	"dropzone/internal/response"
)

func RequireRole(required models.UserRole) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			identity, ok := IdentityFromContext(r.Context())
			if !ok {
				response.Error(w, http.StatusUnauthorized, "Authentification requise")
				return
			}
			if identity.Role != required {
				response.Error(w, http.StatusForbidden, "Rôle insuffisant")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
