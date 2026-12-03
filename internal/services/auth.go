package services

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/bcrypt"

	"dropzone/internal/models"
	"dropzone/internal/repositories"
)

var (
	ErrInvalidCredentials = errors.New("identifiants invalides")
	ErrInvalidEmail       = errors.New("adresse e-mail invalide")
	ErrInvalidRole        = errors.New("rôle invalide : choisir buyer ou seller")
	ErrInvalidPassword    = errors.New("le mot de passe doit contenir entre 12 et 72 octets")
)

type AuthService struct {
	users      repositories.UserRepository
	secret     []byte
	expiration time.Duration
	now        func() time.Time
}

func NewAuthService(users repositories.UserRepository, secret, expiration string) (*AuthService, error) {
	if len([]byte(secret)) < 32 {
		return nil, fmt.Errorf("JWT_SECRET doit contenir au moins 32 octets")
	}
	duration, err := time.ParseDuration(expiration)
	if err != nil || duration <= 0 {
		return nil, fmt.Errorf("JWT_EXPIRATION doit être une durée positive valide")
	}
	return &AuthService{users: users, secret: []byte(secret), expiration: duration, now: time.Now}, nil
}

func (s *AuthService) Register(ctx context.Context, email, password string, role models.UserRole) (*models.User, error) {
	email, err := normalizeEmail(email)
	if err != nil {
		return nil, err
	}
	if role != models.RoleBuyer && role != models.RoleSeller {
		return nil, ErrInvalidRole
	}
	if !utf8.ValidString(password) || len([]byte(password)) < 12 || len([]byte(password)) > 72 {
		return nil, ErrInvalidPassword
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return nil, fmt.Errorf("hacher le mot de passe : %w", err)
	}
	user := &models.User{Email: email, PasswordHash: string(hash), Role: role}
	if err := s.users.Create(ctx, user); err != nil {
		return nil, err
	}
	return user, nil
}

func (s *AuthService) Login(ctx context.Context, email, password string) (string, error) {
	email, err := normalizeEmail(email)
	if err != nil || password == "" {
		return "", ErrInvalidCredentials
	}
	user, err := s.users.FindByEmail(ctx, email)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", ErrInvalidCredentials
		}
		return "", fmt.Errorf("rechercher le compte : %w", err)
	}
	if err := bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(password)); err != nil {
		return "", ErrInvalidCredentials
	}

	now := s.now()
	claims := jwt.RegisteredClaims{
		Subject:   fmt.Sprintf("%d", user.ID),
		IssuedAt:  jwt.NewNumericDate(now),
		ExpiresAt: jwt.NewNumericDate(now.Add(s.expiration)),
	}
	claimsMap := struct {
		Role models.UserRole `json:"role"`
		jwt.RegisteredClaims
	}{Role: user.Role, RegisteredClaims: claims}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claimsMap)
	signedToken, err := token.SignedString(s.secret)
	if err != nil {
		return "", fmt.Errorf("signer le jeton : %w", err)
	}
	return signedToken, nil
}

func normalizeEmail(email string) (string, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	if len(email) > 254 {
		return "", ErrInvalidEmail
	}
	address, err := mail.ParseAddress(email)
	if err != nil || address.Address != email || !strings.Contains(email, "@") {
		return "", ErrInvalidEmail
	}
	return email, nil
}
