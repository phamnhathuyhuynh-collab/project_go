package services

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/bcrypt"

	"dropzone/internal/models"
	"dropzone/internal/repositories"
)

type memoryUsers struct {
	mu    sync.Mutex
	users map[string]*models.User
	next  int64
}

func newMemoryUsers() *memoryUsers { return &memoryUsers{users: make(map[string]*models.User)} }

func (r *memoryUsers) Create(_ context.Context, user *models.User) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.users[user.Email]; exists {
		return repositories.ErrDuplicateEmail
	}
	r.next++
	user.ID = r.next
	r.users[user.Email] = &models.User{ID: user.ID, Email: user.Email, PasswordHash: user.PasswordHash, Role: user.Role}
	return nil
}

func (r *memoryUsers) FindByEmail(_ context.Context, email string) (*models.User, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	user, exists := r.users[email]
	if !exists {
		return nil, sql.ErrNoRows
	}
	copy := *user
	return &copy, nil
}

func (r *memoryUsers) FindByID(_ context.Context, id int64) (*models.User, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, user := range r.users {
		if user.ID == id {
			copy := *user
			return &copy, nil
		}
	}
	return nil, sql.ErrNoRows
}

func newTestAuth(t *testing.T, users *memoryUsers) *AuthService {
	t.Helper()
	service, err := NewAuthService(users, "0123456789abcdef0123456789abcdef", "24h")
	if err != nil {
		t.Fatal(err)
	}
	return service
}

func TestRegister(t *testing.T) {
	duplicateUsers := newMemoryUsers()
	duplicateUsers.users["taken@example.com"] = &models.User{Email: "taken@example.com"}

	tests := []struct {
		name     string
		email    string
		password string
		role     models.UserRole
		users    *memoryUsers
		wantErr  error
	}{
		{name: "buyer", email: " BUYER@Example.com ", password: "ExamplePassword123!", role: models.RoleBuyer},
		{name: "seller", email: "seller@example.com", password: "ExamplePassword123!", role: models.RoleSeller},
		{name: "invalid email", email: "no-at-sign", password: "ExamplePassword123!", role: models.RoleBuyer, wantErr: ErrInvalidEmail},
		{name: "invalid role", email: "buyer@example.com", password: "ExamplePassword123!", role: "admin", wantErr: ErrInvalidRole},
		{name: "short password", email: "buyer@example.com", password: "short", role: models.RoleBuyer, wantErr: ErrInvalidPassword},
		{name: "bcrypt byte limit", email: "buyer@example.com", password: string(make([]byte, 73)), role: models.RoleBuyer, wantErr: ErrInvalidPassword},
		{name: "duplicate email", email: "TAKEN@example.com", password: "ExamplePassword123!", role: models.RoleBuyer, users: duplicateUsers, wantErr: repositories.ErrDuplicateEmail},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			users := test.users
			if users == nil {
				users = newMemoryUsers()
			}
			service := newTestAuth(t, users)
			user, err := service.Register(context.Background(), test.email, test.password, test.role)
			if !errors.Is(err, test.wantErr) {
				t.Fatalf("erreur = %v, attendue %v", err, test.wantErr)
			}
			if test.wantErr != nil {
				return
			}
			if user.Email != stringsLowerTrim(test.email) || user.Role != test.role {
				t.Fatalf("utilisateur créé inattendu : %#v", user)
			}
			if user.PasswordHash == test.password || bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(test.password)) != nil {
				t.Fatal("le mot de passe n'est pas stocké sous forme de hash bcrypt valide")
			}
		})
	}
}

func TestLogin(t *testing.T) {
	users := newMemoryUsers()
	hash, err := bcrypt.GenerateFromPassword([]byte("ExamplePassword123!"), bcrypt.DefaultCost)
	if err != nil {
		t.Fatal(err)
	}
	users.users["buyer@example.com"] = &models.User{ID: 42, Email: "buyer@example.com", PasswordHash: string(hash), Role: models.RoleBuyer}
	service := newTestAuth(t, users)

	tests := []struct {
		name     string
		email    string
		password string
		wantErr  error
	}{
		{name: "credentials valid", email: "BUYER@example.com", password: "ExamplePassword123!"},
		{name: "wrong password", email: "buyer@example.com", password: "WrongPassword123!", wantErr: ErrInvalidCredentials},
		{name: "unknown user", email: "missing@example.com", password: "ExamplePassword123!", wantErr: ErrInvalidCredentials},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			token, err := service.Login(context.Background(), test.email, test.password)
			if !errors.Is(err, test.wantErr) {
				t.Fatalf("erreur = %v, attendue %v", err, test.wantErr)
			}
			if test.wantErr == nil {
				parsed, _, err := new(jwt.Parser).ParseUnverified(token, jwt.MapClaims{})
				if err != nil {
					t.Fatalf("décoder le JWT : %v", err)
				}
				claims := parsed.Claims.(jwt.MapClaims)
				if parsed.Method != jwt.SigningMethodHS256 || claims["sub"] != "42" || claims["role"] != "buyer" || claims["iat"] == nil || claims["exp"] == nil {
					t.Fatalf("claims JWT incomplets : %#v", claims)
				}
				expiresAt := time.Unix(int64(claims["exp"].(float64)), 0)
				if time.Until(expiresAt) <= 0 {
					t.Fatal("le JWT doit expirer dans le futur")
				}
			}
		})
	}
}

func TestNewAuthServiceRejectsInvalidJWTConfiguration(t *testing.T) {
	tests := []struct {
		secret     string
		expiration string
	}{
		{secret: "short", expiration: "24h"},
		{secret: fmt.Sprintf("%032s", "s"), expiration: "not-a-duration"},
		{secret: fmt.Sprintf("%032s", "s"), expiration: "0s"},
	}
	for _, test := range tests {
		if _, err := NewAuthService(newMemoryUsers(), test.secret, test.expiration); err == nil {
			t.Errorf("configuration acceptée à tort : %#v", test)
		}
	}
}

func stringsLowerTrim(value string) string {
	return strings.ToLower(strings.TrimSpace(value))
}
