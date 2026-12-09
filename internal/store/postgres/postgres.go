package postgres

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/al-bo/rd-linkforge/internal/auth"
	"github.com/al-bo/rd-linkforge/internal/link"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	_ "embed"
)

var _ link.Store = (*LinkStore)(nil)
var _ auth.UserStore = (*UserStore)(nil)

//go:embed schema.sql
var schema string

// Migrate creates the tables and the indexes that are missing. It can run again.
func Migrate(ctx context.Context, pool *pgxpool.Pool) error {
	_, err := pool.Exec(ctx, schema, pgx.QueryExecModeSimpleProtocol)

	if err != nil {
		return fmt.Errorf("storage: postgres migrate error: %w", err)
	}

	return nil
}

// LinkStore stores links in PostgreSQL and is safe for concurrent use.
type LinkStore struct {
	pool *pgxpool.Pool
}

func NewLinkStore(pool *pgxpool.Pool) *LinkStore {
	return &LinkStore{
		pool: pool,
	}
}
func (s *LinkStore) Delete(ctx context.Context, id uint64) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("postgres: delete link: %w", err)
	}

	if id > math.MaxInt64 {
		return fmt.Errorf("postgres: delete link: %w", link.ErrNotFound)
	}

	r, err := s.pool.Exec(ctx, deleteLinkQuery, int64(id))

	if err != nil {
		return fmt.Errorf("postgres: delete link: %w", err)
	}

	if r.RowsAffected() == 0 {
		return fmt.Errorf("postgres: delete link: %w", link.ErrNotFound)
	}

	return nil
}

func (s *LinkStore) ByCode(ctx context.Context, code string) (link.Link, error) {
	if err := ctx.Err(); err != nil {
		return link.Link{}, fmt.Errorf("postgres: byCode error: %w", err)
	}

	var l link.Link
	var id int64
	var expiresAt pgtype.Timestamptz

	err := s.pool.QueryRow(ctx, linkByCodeQuery, code).Scan(
		&id,
		&l.Code,
		&l.Target,
		&l.OwnerID,
		&l.CreatedAt,
		&expiresAt,
	)

	if errors.Is(err, pgx.ErrNoRows) {
		return link.Link{}, fmt.Errorf("postgres: byCode error: %w", link.ErrNotFound)
	} else if err != nil {
		return link.Link{}, fmt.Errorf("postgres: byCode error: %w", err)
	}

	l.ID = uint64(id)
	l.CreatedAt = l.CreatedAt.UTC()

	if expiresAt.Valid {
		l.ExpiresAt = expiresAt.Time.UTC()
	}

	return l, nil
}

func (s *LinkStore) Create(ctx context.Context, l link.Link) (link.Link, error) {
	if err := ctx.Err(); err != nil {
		return link.Link{}, fmt.Errorf("postgres: create error: %w", err)
	}

	var id int64
	var created time.Time

	createdAt := pgtype.Timestamptz{
		Time:  l.CreatedAt,
		Valid: !l.CreatedAt.IsZero(),
	}

	expiresAt := pgtype.Timestamptz{
		Time:  l.ExpiresAt,
		Valid: !l.ExpiresAt.IsZero(),
	}

	err := s.pool.QueryRow(
		ctx,
		createLinkQuery,
		l.Code,
		l.Target,
		l.OwnerID,
		createdAt,
		expiresAt,
	).Scan(
		&id,
		&created,
	)

	if err != nil {

		var pgErr *pgconn.PgError

		if errors.As(err, &pgErr) &&
			pgErr.Code == "23505" &&
			pgErr.ConstraintName == "links_code_key" {
			return link.Link{}, fmt.Errorf(
				"postgres: create link: %w", link.ErrAliasTaken,
			)
		}

		return link.Link{}, fmt.Errorf("postgres: create link error: %w", err)
	}

	l.ID = uint64(id)
	l.CreatedAt = created.UTC()

	if !l.ExpiresAt.IsZero() {
		l.ExpiresAt = l.ExpiresAt.UTC()
	}

	return l, nil
}

func (s *LinkStore) ListByOwner(ctx context.Context, ownerID string, page link.Page) ([]link.Link, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("postgres: listByOwner: %w", err)
	}

	page = page.Normalize()

	afterID, err := page.AfterID()
	if err != nil {
		return nil, err
	}

	if afterID > math.MaxInt64 {
		return nil, nil
	}

	rows, err := s.pool.Query(
		ctx,
		listByOwnerQuery,
		ownerID,
		int64(afterID),
		page.Limit,
	)
	if err != nil {
		return nil, fmt.Errorf("postgres: listByOwner: %w", err)
	}
	defer rows.Close()

	var links []link.Link
	for rows.Next() {
		var l link.Link
		var id int64
		var expiresAt pgtype.Timestamptz

		err := rows.Scan(
			&id,
			&l.Code,
			&l.Target,
			&l.OwnerID,
			&l.CreatedAt,
			&expiresAt,
		)

		if err != nil {
			return nil, fmt.Errorf("postgres: listByOwner: %w", err)
		}

		l.ID = uint64(id)
		l.CreatedAt = l.CreatedAt.UTC()

		if expiresAt.Valid {
			l.ExpiresAt = expiresAt.Time.UTC()
		}

		links = append(links, l)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("postgres: listByOwner: %w", err)
	}

	return links, nil
}

// UserStore stores users in PostgreSQL and is safe for concurrent use.
type UserStore struct {
	pool *pgxpool.Pool
}

func NewUserStore(pool *pgxpool.Pool) *UserStore {
	return &UserStore{
		pool: pool,
	}
}

func (s *UserStore) Create(ctx context.Context, u auth.User) (auth.User, error) {
	if err := ctx.Err(); err != nil {
		return auth.User{}, fmt.Errorf("postgres: create user: %w", err)
	}

	var id string
	var created time.Time

	err := s.pool.QueryRow(
		ctx,
		createUserQuery,
		u.Email,
		u.PasswordHash,
	).Scan(
		&id,
		&created,
	)

	if err != nil {

		var pgErr *pgconn.PgError

		if errors.As(err, &pgErr) &&
			pgErr.Code == "23505" &&
			pgErr.ConstraintName == "users_email_key" {
			return auth.User{}, fmt.Errorf(
				"postgres: user create: %w", auth.ErrEmailTaken,
			)
		}

		return auth.User{}, fmt.Errorf("postgres: user create error: %w", err)
	}

	u.ID = id
	u.CreatedAt = created.UTC()

	return u, nil
}

func (s *UserStore) ByEmail(ctx context.Context, email string) (auth.User, error) {
	if err := ctx.Err(); err != nil {
		return auth.User{}, fmt.Errorf("postgres: user by email: %w", err)
	}
	var u auth.User

	err := s.pool.QueryRow(
		ctx,
		userByEmailQuery,
		email,
	).Scan(
		&u.ID,
		&u.Email,
		&u.PasswordHash,
		&u.CreatedAt,
	)

	if errors.Is(err, pgx.ErrNoRows) {
		return auth.User{}, fmt.Errorf("postgres: users byEmail error: %w", auth.ErrUserNotFound)
	} else if err != nil {
		return auth.User{}, fmt.Errorf("postgres: users byEmail error: %w", err)
	}

	u.CreatedAt = u.CreatedAt.UTC()

	return u, nil
}
