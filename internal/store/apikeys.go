package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/google/uuid"
)

const (
	rawKeyPrefix     = "oct_"
	keyPrefixLen     = 12
	bootstrapKeyName = "superadmin"
)

// hashAPIKey returns the hex SHA-256 of a raw API key.
func hashAPIKey(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func generateRawKey() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b) // crypto/rand.Read never returns an error.
	return rawKeyPrefix + base64.RawURLEncoding.EncodeToString(b)
}

func keyPrefix(raw string) string {
	if len(raw) <= keyPrefixLen {
		return raw
	}
	return raw[:keyPrefixLen]
}

// CreateAPIKey creates a key and returns it with the raw secret, which is
// shown once and stored only as a SHA-256 hash. pool_scoped keys need at
// least one permission; permission PoolID may be a pool id or name.
func (s *Store) CreateAPIKey(ctx context.Context, name, role string, perms []APIKeyPermission) (APIKey, string, error) {
	raw := generateRawKey()
	var key APIKey
	err := s.withTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		id, err := s.insertAPIKey(ctx, tx, name, role, raw, perms)
		if err != nil {
			return err
		}
		key, err = getAPIKey(ctx, tx, id)
		return err
	})
	if err != nil {
		return APIKey{}, "", err
	}
	return key, raw, nil
}

func (s *Store) insertAPIKey(ctx context.Context, tx *sql.Tx, name, role, raw string, perms []APIKeyPermission) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", fmt.Errorf("%w: key name is required", ErrInvalid)
	}
	var existing int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM api_keys WHERE LOWER(name) = LOWER(?)`, name).Scan(&existing); err != nil {
		return "", fmt.Errorf("check api key name: %w", err)
	}
	if existing > 0 {
		return "", fmt.Errorf("%w: key name %q already exists", ErrConflict, name)
	}
	switch role {
	case RoleFullAccess:
		perms = nil
	case RolePoolScoped:
		if len(perms) == 0 {
			return "", fmt.Errorf("%w: pool_scoped keys need at least one pool permission", ErrInvalid)
		}
	default:
		return "", fmt.Errorf("%w: role %q", ErrInvalid, role)
	}
	for _, p := range perms {
		if !p.CanRead && !p.CanWrite {
			return "", fmt.Errorf("%w: pool permission must grant read or write access", ErrInvalid)
		}
	}
	id := uuid.NewString()
	_, err := tx.ExecContext(ctx, `INSERT INTO api_keys (id, name, key_prefix, key_hash, role, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		id, name, keyPrefix(raw), hashAPIKey(raw), role, s.now().UnixNano())
	if err != nil {
		return "", fmt.Errorf("insert api key: %w", err)
	}
	for _, p := range perms {
		pool, err := getPool(ctx, tx, p.PoolID)
		if err != nil {
			return "", err
		}
		_, err = tx.ExecContext(ctx, `INSERT OR REPLACE INTO api_key_permissions (api_key_id, pool_id, can_read, can_write) VALUES (?, ?, ?, ?)`,
			id, pool.ID, boolInt(p.CanRead), boolInt(p.CanWrite))
		if err != nil {
			return "", fmt.Errorf("insert api key permission: %w", err)
		}
	}
	return id, nil
}

// EnsureBootstrapKey guarantees an initial full_access key. With a non-empty
// raw key it is registered (once) as the "superadmin" key and "" is returned.
// With an empty raw key a key is generated and returned only when no
// full_access key exists yet; otherwise "" is returned.
func (s *Store) EnsureBootstrapKey(ctx context.Context, raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	var generated string
	err := s.withTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var n int
		query, arg := `SELECT COUNT(*) FROM api_keys WHERE key_hash = ?`, any(hashAPIKey(raw))
		if raw == "" {
			query, arg = `SELECT COUNT(*) FROM api_keys WHERE role = ?`, RoleFullAccess
		}
		if err := tx.QueryRowContext(ctx, query, arg).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return nil
		}
		key := raw
		if key == "" {
			key = generateRawKey()
			generated = key
		}
		name, err := nextBootstrapKeyName(ctx, tx)
		if err != nil {
			return err
		}
		_, err = s.insertAPIKey(ctx, tx, name, RoleFullAccess, key, nil)
		return err
	})
	return generated, err
}

func nextBootstrapKeyName(ctx context.Context, q querier) (string, error) {
	name := bootstrapKeyName
	for i := 2; ; i++ {
		var n int
		if err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM api_keys WHERE LOWER(name) = LOWER(?)`, name).Scan(&n); err != nil {
			return "", err
		}
		if n == 0 {
			return name, nil
		}
		name = fmt.Sprintf("%s-%d", bootstrapKeyName, i)
	}
}

// AuthenticateAPIKey resolves a raw key, throttles last_used_at updates, and
// returns the key with its permissions. Unknown keys yield ErrNotFound.
func (s *Store) AuthenticateAPIKey(ctx context.Context, raw string) (APIKey, error) {
	if err := ctx.Err(); err != nil {
		return APIKey{}, err
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return APIKey{}, fmt.Errorf("api key: %w", ErrNotFound)
	}
	qCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), authQueryTimeout)
	defer cancel()

	key, err := getAPIKeyByHash(qCtx, s.db, hashAPIKey(raw))
	if err != nil {
		return APIKey{}, err
	}
	if err := s.touchLastUsed(qCtx, &key); err != nil {
		return APIKey{}, err
	}
	return key, nil
}

func (s *Store) touchLastUsed(ctx context.Context, key *APIKey) error {
	now := s.now()
	s.lastUsedMu.Lock()
	last, ok := s.lastUsed[key.ID]
	if !ok && key.LastUsedAt != nil {
		last = *key.LastUsedAt
		ok = true
	}
	if ok && now.Sub(last) < lastUsedThrottle {
		s.lastUsed[key.ID] = last
		s.lastUsedMu.Unlock()
		if key.LastUsedAt == nil {
			key.LastUsedAt = new(last)
		}
		return nil
	}
	s.lastUsedMu.Unlock()

	if _, err := s.db.ExecContext(ctx, `UPDATE api_keys SET last_used_at = ? WHERE id = ?`, toNanos(now), key.ID); err != nil {
		return fmt.Errorf("update api key last_used_at: %w", err)
	}
	s.lastUsedMu.Lock()
	if prev, exists := s.lastUsed[key.ID]; !exists || now.After(prev) {
		s.lastUsed[key.ID] = now
	}
	s.lastUsedMu.Unlock()
	key.LastUsedAt = new(now)
	return nil
}

func scanAPIKey(row interface{ Scan(...any) error }) (APIKey, error) {
	var k APIKey
	var lastUsed sql.NullInt64
	var created int64
	if err := row.Scan(&k.ID, &k.Name, &k.KeyPrefix, &k.Role, &lastUsed, &created); err != nil {
		return APIKey{}, err
	}
	k.LastUsedAt = fromNullNanos(lastUsed)
	k.CreatedAt = fromNanos(created)
	k.Permissions = []APIKeyPermission{}
	return k, nil
}

func getAPIKey(ctx context.Context, q querier, id string) (APIKey, error) {
	k, err := scanAPIKey(q.QueryRowContext(ctx, `SELECT id, name, key_prefix, role, last_used_at, created_at FROM api_keys WHERE id = ?`, id))
	if err != nil {
		return APIKey{}, notFound(err, "api key "+id)
	}
	return loadAPIKeyPermissions(ctx, q, k)
}

func getAPIKeyByHash(ctx context.Context, q querier, keyHash string) (APIKey, error) {
	k, err := scanAPIKey(q.QueryRowContext(ctx, `SELECT id, name, key_prefix, role, last_used_at, created_at FROM api_keys WHERE key_hash = ?`, keyHash))
	if err != nil {
		return APIKey{}, notFound(err, "api key")
	}
	return loadAPIKeyPermissions(ctx, q, k)
}

func loadAPIKeyPermissions(ctx context.Context, q querier, k APIKey) (APIKey, error) {
	rows, err := q.QueryContext(ctx, `SELECT p.id, p.name, kp.can_read, kp.can_write FROM api_key_permissions kp
		JOIN pools p ON p.id = kp.pool_id WHERE kp.api_key_id = ? ORDER BY p.name`, k.ID)
	if err != nil {
		return APIKey{}, err
	}
	defer closeQuietly(rows)
	for rows.Next() {
		var p APIKeyPermission
		if err := rows.Scan(&p.PoolID, &p.PoolName, &p.CanRead, &p.CanWrite); err != nil {
			return APIKey{}, err
		}
		k.Permissions = append(k.Permissions, p)
	}
	return k, rows.Err()
}

// GetAPIKey returns one key with its permissions.
func (s *Store) GetAPIKey(ctx context.Context, id string) (APIKey, error) {
	return getAPIKey(ctx, s.db, id)
}

// ListAPIKeys returns all keys ordered by creation time.
func (s *Store) ListAPIKeys(ctx context.Context) ([]APIKey, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, key_prefix, role, last_used_at, created_at FROM api_keys ORDER BY created_at, id`)
	if err != nil {
		return nil, err
	}
	defer closeQuietly(rows)
	keys := []APIKey{}
	idxByID := map[string]int{}
	for rows.Next() {
		k, err := scanAPIKey(rows)
		if err != nil {
			return nil, err
		}
		idxByID[k.ID] = len(keys)
		keys = append(keys, k)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(keys) == 0 {
		return keys, nil
	}
	permRows, err := s.db.QueryContext(ctx, `SELECT kp.api_key_id, p.id, p.name, kp.can_read, kp.can_write
		FROM api_key_permissions kp JOIN pools p ON p.id = kp.pool_id ORDER BY p.name`)
	if err != nil {
		return nil, err
	}
	defer closeQuietly(permRows)
	for permRows.Next() {
		var keyID string
		var p APIKeyPermission
		if err := permRows.Scan(&keyID, &p.PoolID, &p.PoolName, &p.CanRead, &p.CanWrite); err != nil {
			return nil, err
		}
		if idx, ok := idxByID[keyID]; ok {
			keys[idx].Permissions = append(keys[idx].Permissions, p)
		}
	}
	return keys, permRows.Err()
}

// DeleteAPIKey revokes a key. The last full_access key cannot be deleted
// (ErrConflict) to avoid locking administrators out.
func (s *Store) DeleteAPIKey(ctx context.Context, id string) error {
	err := s.withTx(ctx, func(ctx context.Context, tx *sql.Tx) error {
		k, err := getAPIKey(ctx, tx, id)
		if err != nil {
			return err
		}
		if k.Role == RoleFullAccess {
			var n int
			if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM api_keys WHERE role = ?`, RoleFullAccess).Scan(&n); err != nil {
				return err
			}
			if n <= 1 {
				return fmt.Errorf("%w: cannot delete the last full_access key", ErrConflict)
			}
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM api_keys WHERE id = ?`, id)
		return err
	})
	if err == nil {
		s.lastUsedMu.Lock()
		delete(s.lastUsed, id)
		s.lastUsedMu.Unlock()
	}
	return err
}
