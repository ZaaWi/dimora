package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"
)

const (
	passwordCost = 12
	sessionTTL   = 7 * 24 * time.Hour
)

var errCredentials = errors.New("invalid credentials")

type Store struct {
	bootstrap string
	pool      *pgxpool.Pool
	dummyHash []byte
	secret    []byte
}

func NewStore(pool *pgxpool.Pool, sessionSecret string) (*Store, error) {
	dummy, err := bcrypt.GenerateFromPassword([]byte("home-keep unused dummy password"), passwordCost)
	if err != nil {
		return nil, err
	}
	return &Store{pool: pool, dummyHash: dummy, secret: []byte(sessionSecret)}, nil
}

type Session struct {
	Token     string    `json:"-"`
	ExpiresAt time.Time `json:"expires_at"`
	Workspace Workspace `json:"workspace"`
}

func (s *Store) Register(ctx context.Context, username, password string) (Session, error) {
	if username == s.bootstrap {
		return Session{}, errCredentials
	}
	hash, err := HashPassword(password)
	if err != nil {
		return Session{}, err
	}
	ws := Workspace{Kind: Personal, Username: username}
	var session Session
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, "INSERT INTO users (username, password_hash) VALUES ($1, $2) RETURNING id",
			username, hash).Scan(&ws.UserID); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, "INSERT INTO workspaces (kind, owner_id) VALUES ('personal', $1) RETURNING id",
			ws.UserID).Scan(&ws.ID); err != nil {
			return err
		}
		var err error
		session, err = s.issue(ctx, tx, ws)
		return err
	})
	return session, err
}

// EnsureAdmin creates a user and Personal workspace if the username is free.
// Existing accounts gain admin rights without resetting their password.
func (s *Store) EnsureAdmin(ctx context.Context, username, password string) (bool, error) {
	// Reserve the configured name even if another admin deletes the account.
	s.bootstrap = username
	hash, err := HashPassword(password)
	if err != nil {
		return false, err
	}
	created := false
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var id string
		err := tx.QueryRow(ctx, `INSERT INTO users (username, password_hash,is_admin) VALUES ($1, $2,true)
			ON CONFLICT (username) DO NOTHING RETURNING id`, username, hash).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			_, err = tx.Exec(ctx, "UPDATE users SET is_admin=true WHERE username=$1", username)
			return err
		}
		if err != nil {
			return err
		}
		created = true
		_, err = tx.Exec(ctx, "INSERT INTO workspaces (kind, owner_id) VALUES ('personal', $1)", id)
		return err
	})
	return created, err
}

func (s *Store) Login(ctx context.Context, username, password string) (Session, error) {
	ws := Workspace{Kind: Personal, Username: username}
	var passwordHash []byte
	err := s.pool.QueryRow(ctx, `SELECT u.id, u.password_hash, w.id
		FROM users u JOIN workspaces w ON w.owner_id = u.id WHERE u.username = $1 AND NOT u.disabled`, username).
		Scan(&ws.UserID, &passwordHash, &ws.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		_ = bcrypt.CompareHashAndPassword(s.dummyHash, []byte(password))
		return Session{}, errCredentials
	}
	if err != nil {
		return Session{}, err
	}
	if bcrypt.CompareHashAndPassword(passwordHash, []byte(password)) != nil {
		return Session{}, errCredentials
	}
	var session Session
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, "UPDATE users SET last_login_at=now() WHERE id=$1 AND NOT disabled AND password_hash=$2", ws.UserID, passwordHash)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return errCredentials
		}
		if _, err := tx.Exec(ctx, "DELETE FROM sessions WHERE expires_at <= now()"); err != nil {
			return err
		}
		session, err = s.issue(ctx, tx, ws)
		return err
	})
	return session, err
}

func (s *Store) issue(ctx context.Context, tx pgx.Tx, ws Workspace) (Session, error) {
	var random [32]byte
	if _, err := rand.Read(random[:]); err != nil {
		return Session{}, err
	}
	hash := s.sessionHash(sha256.Sum256(random[:]))
	session := Session{Token: base64.RawURLEncoding.EncodeToString(random[:]), Workspace: ws}
	client, _ := ctx.Value(sessionClientKey{}).(sessionClient)
	err := tx.QueryRow(ctx, `INSERT INTO sessions (token_hash, user_id, expires_at, client_ip, user_agent)
		VALUES ($1, $2, now() + $3::integer * interval '1 second', $4, $5) RETURNING expires_at`,
		hash, ws.UserID, int32(sessionTTL/time.Second), client.ip, client.agent).Scan(&session.ExpiresAt)
	return session, err
}

func (s *Store) sessionHash(hash [32]byte) []byte {
	if len(s.secret) == 0 {
		return hash[:]
	}
	mac := hmac.New(sha256.New, s.secret)
	mac.Write(hash[:])
	return mac.Sum(nil)
}

func (s *Store) Resolve(ctx context.Context, hash [32]byte) (Workspace, error) {
	ws := Workspace{Kind: Personal}
	n, _ := ctx.Value(networkKey{}).(network)
	ip := ""
	if n.ip.IsValid() {
		ip = n.ip.String()
	}
	// Accept legacy SHA-256 digests until expiry. Keep activity writes conditional
	// in the same statement so polling needs only one database round trip.
	err := s.pool.QueryRow(ctx, `WITH active AS (
        SELECT s.id, w.id AS workspace_id, u.id AS user_id, u.username, u.display_name, u.is_admin
        FROM sessions s
        JOIN users u ON u.id = s.user_id JOIN workspaces w ON w.owner_id = u.id
        WHERE s.token_hash IN ($1, $2) AND NOT u.disabled AND s.expires_at > now()
    ), touched AS (
        UPDATE sessions s SET last_seen_at = now(), client_ip = $3
        FROM active a WHERE s.id = a.id
          AND (s.client_ip <> $3 OR s.last_seen_at < now() - interval '2 minutes')
    )
    SELECT id, workspace_id, user_id, username, display_name, is_admin FROM active`,
		s.sessionHash(hash), hash[:], ip).Scan(
		&ws.SessionID, &ws.ID, &ws.UserID, &ws.Username, &ws.DisplayName, &ws.IsAdmin)
	if errors.Is(err, pgx.ErrNoRows) {
		return Workspace{}, errCredentials
	}
	return ws, err
}

func (s *Store) Revoke(ctx context.Context, hash [32]byte) error {
	_, err := s.pool.Exec(ctx, "DELETE FROM sessions WHERE token_hash IN ($1, $2)", s.sessionHash(hash), hash[:])
	return err
}
