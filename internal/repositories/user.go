package repositories

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5/pgconn"

	"dropzone/internal/models"
)

var ErrDuplicateEmail = errors.New("adresse e-mail déjà utilisée")

type UserRepository interface {
	Create(context.Context, *models.User) error
	FindByEmail(context.Context, string) (*models.User, error)
	FindByID(context.Context, int64) (*models.User, error)
}

type SQLUserRepository struct{ db *sql.DB }

func NewUserRepository(db *sql.DB) *SQLUserRepository { return &SQLUserRepository{db: db} }

func (r *SQLUserRepository) Create(ctx context.Context, user *models.User) error {
	err := r.db.QueryRowContext(ctx,
		`INSERT INTO users(email, password_hash, role) VALUES ($1, $2, $3)
		 RETURNING id, created_at`, user.Email, user.PasswordHash, user.Role,
	).Scan(&user.ID, &user.CreatedAt)
	if err != nil {
		var pgError *pgconn.PgError
		if errors.As(err, &pgError) && pgError.Code == "23505" && pgError.ConstraintName == "users_email_key" {
			return ErrDuplicateEmail
		}
		return fmt.Errorf("créer l'utilisateur : %w", err)
	}
	return nil
}

func (r *SQLUserRepository) FindByEmail(ctx context.Context, email string) (*models.User, error) {
	user := new(models.User)
	err := r.db.QueryRowContext(ctx,
		`SELECT id, email, password_hash, role, created_at FROM users WHERE email = $1`, email,
	).Scan(&user.ID, &user.Email, &user.PasswordHash, &user.Role, &user.CreatedAt)
	if err != nil {
		return nil, fmt.Errorf("rechercher l'utilisateur par e-mail : %w", err)
	}
	return user, nil
}

func (r *SQLUserRepository) FindByID(ctx context.Context, id int64) (*models.User, error) {
	user := new(models.User)
	err := r.db.QueryRowContext(ctx,
		`SELECT id, email, password_hash, role, created_at FROM users WHERE id = $1`, id,
	).Scan(&user.ID, &user.Email, &user.PasswordHash, &user.Role, &user.CreatedAt)
	if err != nil {
		return nil, fmt.Errorf("rechercher l'utilisateur par id : %w", err)
	}
	return user, nil
}
