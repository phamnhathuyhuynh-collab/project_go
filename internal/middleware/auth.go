package middleware

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	"github.com/golang-jwt/jwt/v5"

	"dropzone/internal/models"
	"dropzone/internal/response"
)

type contextKey struct{}

type Identity struct {
	UserID int64
	Role   models.UserRole
}

type tokenClaims struct {
	Role models.UserRole `json:"role"`
	jwt.RegisteredClaims
}

func Authenticate(secret []byte) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			parts := strings.Fields(r.Header.Get("Authorization"))
			if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") || parts[1] == "" {
				response.Error(w, http.StatusUnauthorized, "Jeton Bearer manquant ou malformé")
				return
			}

			claims := new(tokenClaims)
			token, err := jwt.ParseWithClaims(parts[1], claims, func(token *jwt.Token) (any, error) {
				if token.Method != jwt.SigningMethodHS256 {
					return nil, jwt.ErrSignatureInvalid
				}
				return secret, nil
			}, jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}), jwt.WithExpirationRequired(), jwt.WithIssuedAt())
			if err != nil || token == nil || !token.Valid || claims.IssuedAt == nil {
				response.Error(w, http.StatusUnauthorized, "Jeton invalide ou expiré")
				return
			}

			userID, err := strconv.ParseInt(claims.Subject, 10, 64)
			if err != nil || userID <= 0 || (claims.Role != models.RoleBuyer && claims.Role != models.RoleSeller) {
				response.Error(w, http.StatusUnauthorized, "Jeton invalide ou expiré")
				return
			}

			identity := Identity{UserID: userID, Role: claims.Role}
			ctx := context.WithValue(r.Context(), contextKey{}, identity)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

func IdentityFromContext(ctx context.Context) (Identity, bool) {
	identity, ok := ctx.Value(contextKey{}).(Identity)
	return identity, ok
}
