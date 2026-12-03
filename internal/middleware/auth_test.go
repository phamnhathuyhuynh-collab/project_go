package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"dropzone/internal/models"
)

const testSecret = "0123456789abcdef0123456789abcdef"

func signedToken(t *testing.T, method jwt.SigningMethod, claims jwt.MapClaims, secret string) string {
	t.Helper()
	token := jwt.NewWithClaims(method, claims)
	signed, err := token.SignedString([]byte(secret))
	if err != nil {
		t.Fatal(err)
	}
	return signed
}

func standardClaims(role string, issuedAt, expiresAt time.Time) jwt.MapClaims {
	return jwt.MapClaims{
		"sub":  "7",
		"role": role,
		"iat":  issuedAt.Unix(),
		"exp":  expiresAt.Unix(),
	}
}

func TestAuthenticate(t *testing.T) {
	now := time.Now()
	valid := signedToken(t, jwt.SigningMethodHS256, standardClaims("buyer", now.Add(-time.Minute), now.Add(time.Hour)), testSecret)
	expired := signedToken(t, jwt.SigningMethodHS256, standardClaims("buyer", now.Add(-2*time.Hour), now.Add(-time.Hour)), testSecret)
	badSignature := signedToken(t, jwt.SigningMethodHS256, standardClaims("buyer", now.Add(-time.Minute), now.Add(time.Hour)), "fedcba9876543210fedcba9876543210")
	badAlgorithm := signedToken(t, jwt.SigningMethodHS384, standardClaims("buyer", now.Add(-time.Minute), now.Add(time.Hour)), testSecret)
	missingIssuedAtClaims := standardClaims("buyer", now, now.Add(time.Hour))
	delete(missingIssuedAtClaims, "iat")
	missingIssuedAt := signedToken(t, jwt.SigningMethodHS256, missingIssuedAtClaims, testSecret)
	missingExpirationClaims := standardClaims("buyer", now, now.Add(time.Hour))
	delete(missingExpirationClaims, "exp")
	missingExpiration := signedToken(t, jwt.SigningMethodHS256, missingExpirationClaims, testSecret)
	invalidRole := signedToken(t, jwt.SigningMethodHS256, standardClaims("admin", now.Add(-time.Minute), now.Add(time.Hour)), testSecret)

	tests := []struct {
		name       string
		authority  string
		wantStatus int
		wantID     int64
	}{
		{name: "valid JWT", authority: "Bearer " + valid, wantStatus: http.StatusNoContent, wantID: 7},
		{name: "missing token", wantStatus: http.StatusUnauthorized},
		{name: "malformed header", authority: "Basic token", wantStatus: http.StatusUnauthorized},
		{name: "malformed JWT", authority: "Bearer not-a-jwt", wantStatus: http.StatusUnauthorized},
		{name: "expired JWT", authority: "Bearer " + expired, wantStatus: http.StatusUnauthorized},
		{name: "wrong signature", authority: "Bearer " + badSignature, wantStatus: http.StatusUnauthorized},
		{name: "wrong algorithm", authority: "Bearer " + badAlgorithm, wantStatus: http.StatusUnauthorized},
		{name: "missing iat", authority: "Bearer " + missingIssuedAt, wantStatus: http.StatusUnauthorized},
		{name: "missing expiration", authority: "Bearer " + missingExpiration, wantStatus: http.StatusUnauthorized},
		{name: "invalid role claim", authority: "Bearer " + invalidRole, wantStatus: http.StatusUnauthorized},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				identity, ok := IdentityFromContext(r.Context())
				if !ok || identity.UserID != test.wantID || identity.Role != models.RoleBuyer {
					t.Errorf("identité de contexte inattendue : %#v, ok=%v", identity, ok)
				}
				w.WriteHeader(http.StatusNoContent)
			})
			handler := Authenticate([]byte(testSecret))(next)
			request := httptest.NewRequest(http.MethodGet, "/protected", nil)
			request.Header.Set("Authorization", test.authority)
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != test.wantStatus {
				t.Fatalf("statut = %d, attendu %d : %s", response.Code, test.wantStatus, response.Body.String())
			}
		})
	}
}

func TestRequireRole(t *testing.T) {
	now := time.Now()
	buyerToken := signedToken(t, jwt.SigningMethodHS256, standardClaims("buyer", now, now.Add(time.Hour)), testSecret)
	sellerToken := signedToken(t, jwt.SigningMethodHS256, standardClaims("seller", now, now.Add(time.Hour)), testSecret)

	tests := []struct {
		name       string
		authority  string
		required   models.UserRole
		wantStatus int
	}{
		{name: "authorized role", authority: "Bearer " + buyerToken, required: models.RoleBuyer, wantStatus: http.StatusNoContent},
		{name: "wrong role", authority: "Bearer " + buyerToken, required: models.RoleSeller, wantStatus: http.StatusForbidden},
		{name: "not authenticated", required: models.RoleBuyer, wantStatus: http.StatusUnauthorized},
		{name: "seller role allowed", authority: "Bearer " + sellerToken, required: models.RoleSeller, wantStatus: http.StatusNoContent},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			endpoint := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusNoContent)
			})
			handler := Authenticate([]byte(testSecret))(RequireRole(test.required)(endpoint))
			request := httptest.NewRequest(http.MethodGet, "/protected", nil)
			if test.authority != "" {
				request.Header.Set("Authorization", test.authority)
			}
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != test.wantStatus {
				t.Fatalf("statut = %d, attendu %d : %s", response.Code, test.wantStatus, response.Body.String())
			}
		})
	}
}
