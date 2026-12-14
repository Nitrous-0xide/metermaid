// Package store persists MeterMaid accounts and quota snapshots in SQLite.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"github.com/nitrous/metermaid/internal/domain"
)

var (
	// ErrNotFound is returned when an account does not exist.
	ErrNotFound = errors.New("account not found")
	// ErrConflict is returned when an account vendor/label pair already exists.
	ErrConflict = errors.New("account already exists")
)

const dbTimeFormat = "2006-01-02T15:04:05.000000000Z"

const schema = `
CREATE TABLE IF NOT EXISTS accounts (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	vendor TEXT NOT NULL,
	label TEXT NOT NULL,
	spend_cap_usd_per_day REAL NOT NULL DEFAULT 0,
	created_at TEXT NOT NULL,
	UNIQUE(vendor, label)
);

CREATE TABLE IF NOT EXISTS quota_snapshots (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	account_id INTEGER NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
	window_name TEXT NOT NULL,
	unit TEXT NOT NULL DEFAULT 'tokens',
	used REAL NOT NULL,
	limit_value REAL NOT NULL,
	starts_at TEXT NOT NULL,
	resets_at TEXT NOT NULL,
	cost_usd_today REAL NOT NULL DEFAULT 0,
	fetched_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_snapshots_account_window
	ON quota_snapshots(account_id, window_name, fetched_at DESC);
CREATE INDEX IF NOT EXISTS idx_snapshots_account_fetched
	ON quota_snapshots(account_id, fetched_at DESC);
`

// Store wraps the local SQLite database.
type Store struct {
	db *sql.DB
}

// Snapshot is one stored quota observation for a single window.
type Snapshot struct {
	ID           int64
	AccountID    int64
	Window       domain.QuotaWindow
	CostTodayUSD float64
	FetchedAt    time.Time
}

// Open opens (creating if needed) the SQLite database at path and applies the
// schema. Use ":memory:" for an ephemeral database.
func Open(path string) (*Store, error) {
	if strings.TrimSpace(path) == "" {
		return nil, fmt.Errorf("database path is required")
	}
	if path != ":memory:" && !strings.HasPrefix(path, "file:") {
		dir := filepath.Dir(path)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, fmt.Errorf("create database directory: %w", err)
		}
	}

	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("open sqlite database: %w", err)
	}
	// A single connection keeps :memory: databases consistent and avoids
	// write-lock contention for a local single-user daemon.
	db.SetMaxOpenConns(1)

	if _, err := db.Exec(`PRAGMA foreign_keys = ON;`); err != nil {
		db.Close()
		return nil, fmt.Errorf("enable foreign keys: %w", err)
	}
	if _, err := db.Exec(`PRAGMA busy_timeout = 5000;`); err != nil {
		db.Close()
		return nil, fmt.Errorf("set busy timeout: %w", err)
	}
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("apply schema: %w", err)
	}

	// Local database files only need to be readable by the current user.
	if path != ":memory:" && !strings.HasPrefix(path, "file:") {
		_ = os.Chmod(path, 0o600)
	}

	return &Store{db: db}, nil
}

// Close releases the database connection.
func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

// CreateAccount inserts a new account. It returns ErrConflict if the
// vendor/label pair already exists.
func (s *Store) CreateAccount(ctx context.Context, vendor domain.Vendor, label string, capUSD float64) (domain.ProviderAccount, error) {
	label = strings.TrimSpace(label)
	acct := domain.ProviderAccount{
		Vendor:   vendor,
		Label:    label,
		SpendCap: domain.SpendCap{DailyUSD: capUSD},
	}
	if err := acct.Validate(); err != nil {
		return domain.ProviderAccount{}, err
	}

	now := time.Now().UTC()
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO accounts (vendor, label, spend_cap_usd_per_day, created_at)
		VALUES (?, ?, ?, ?)
		ON CONFLICT(vendor, label) DO NOTHING`,
		string(vendor), label, capUSD, formatDBTime(now),
	)
	if err != nil {
		return domain.ProviderAccount{}, fmt.Errorf("insert account: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return domain.ProviderAccount{}, fmt.Errorf("check inserted account: %w", err)
	}
	if affected == 0 {
		return domain.ProviderAccount{}, ErrConflict
	}
	return s.GetAccount(ctx, vendor, label)
}

// UpsertAccount creates an account or updates its spend cap if it exists.
func (s *Store) UpsertAccount(ctx context.Context, vendor domain.Vendor, label string, capUSD float64) (domain.ProviderAccount, error) {
	label = strings.TrimSpace(label)
	acct := domain.ProviderAccount{
		Vendor:   vendor,
		Label:    label,
		SpendCap: domain.SpendCap{DailyUSD: capUSD},
	}
	if err := acct.Validate(); err != nil {
		return domain.ProviderAccount{}, err
	}

	now := time.Now().UTC()
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO accounts (vendor, label, spend_cap_usd_per_day, created_at)
		VALUES (?, ?, ?, ?)
		ON CONFLICT(vendor, label) DO UPDATE SET
			spend_cap_usd_per_day = excluded.spend_cap_usd_per_day`,
		string(vendor), label, capUSD, formatDBTime(now),
	)
	if err != nil {
		return domain.ProviderAccount{}, fmt.Errorf("upsert account: %w", err)
	}
	return s.GetAccount(ctx, vendor, label)
}

// SetSpendCap updates the daily USD cap for an existing account. Setting the
// cap to zero disables it.
func (s *Store) SetSpendCap(ctx context.Context, vendor domain.Vendor, label string, capUSD float64) error {
	if capUSD < 0 || capUSD != capUSD || capUSD > 1e12 {
		return fmt.Errorf("spend cap must be zero or greater")
	}
	res, err := s.db.ExecContext(ctx, `
		UPDATE accounts SET spend_cap_usd_per_day = ?
		WHERE vendor = ? AND label = ?`,
		capUSD, string(vendor), strings.TrimSpace(label),
	)
	if err != nil {
		return fmt.Errorf("update spend cap: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("check spend cap update: %w", err)
	}
	if affected == 0 {
		return ErrNotFound
	}
	return nil
}

// GetAccount loads one account with its latest quota windows.
func (s *Store) GetAccount(ctx context.Context, vendor domain.Vendor, label string) (domain.ProviderAccount, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, vendor, label, spend_cap_usd_per_day, created_at
		FROM accounts WHERE vendor = ? AND label = ?`,
		string(vendor), strings.TrimSpace(label),
	)
	acct, err := scanAccount(row)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.ProviderAccount{}, ErrNotFound
	}
	if err != nil {
		return domain.ProviderAccount{}, fmt.Errorf("load account: %w", err)
	}
	if err := s.hydrateAccount(ctx, &acct); err != nil {
		return domain.ProviderAccount{}, err
	}
	return acct, nil
}

// ListAccounts returns all accounts ordered by vendor then label, hydrated
// with their latest quota windows and today's spend.
func (s *Store) ListAccounts(ctx context.Context) ([]domain.ProviderAccount, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, vendor, label, spend_cap_usd_per_day, created_at
		FROM accounts ORDER BY vendor, label`)
	if err != nil {
		return nil, fmt.Errorf("list accounts: %w", err)
	}
	var accounts []domain.ProviderAccount
	for rows.Next() {
		acct, err := scanAccount(rows)
		if err != nil {
			rows.Close()
			return nil, fmt.Errorf("scan account: %w", err)
		}
		accounts = append(accounts, acct)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list accounts: %w", err)
	}
	for i := range accounts {
		if err := s.hydrateAccount(ctx, &accounts[i]); err != nil {
			return nil, err
		}
	}
	return accounts, nil
}

// DeleteAccount removes an account and all of its snapshots.
func (s *Store) DeleteAccount(ctx context.Context, vendor domain.Vendor, label string) error {
	res, err := s.db.ExecContext(ctx, `
		DELETE FROM accounts WHERE vendor = ? AND label = ?`,
		string(vendor), strings.TrimSpace(label),
	)
	if err != nil {
		return fmt.Errorf("delete account: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("check deleted account: %w", err)
	}
	if affected == 0 {
		return ErrNotFound
	}
	return nil
}

// Reset removes all accounts and snapshots.
func (s *Store) Reset(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM accounts`); err != nil {
		return fmt.Errorf("reset store: %w", err)
	}
	return nil
}

// SaveSnapshot records a quota observation (all windows share fetchedAt).
func (s *Store) SaveSnapshot(ctx context.Context, accountID int64, fetchedAt time.Time, costTodayUSD float64, windows []domain.QuotaWindow) error {
	if len(windows) == 0 {
		return fmt.Errorf("snapshot must contain at least one quota window")
	}
	if costTodayUSD < 0 || costTodayUSD != costTodayUSD {
		return fmt.Errorf("today's spend must be zero or greater")
	}
	if fetchedAt.IsZero() {
		fetchedAt = time.Now().UTC()
	}
	fetchedAt = fetchedAt.UTC()
	for _, w := range windows {
		if err := w.Validate(); err != nil {
			return err
		}
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin snapshot transaction: %w", err)
	}
	defer tx.Rollback()

	for _, w := range windows {
		var startsAt string
		if !w.StartsAt.IsZero() {
			startsAt = formatDBTime(w.StartsAt)
		}
		unit := w.Unit
		if unit == "" {
			unit = "tokens"
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO quota_snapshots
				(account_id, window_name, unit, used, limit_value, starts_at, resets_at, cost_usd_today, fetched_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			accountID, w.Name, unit, w.Used, w.Limit, startsAt,
			formatDBTime(w.ResetsAt), costTodayUSD, formatDBTime(fetchedAt),
		); err != nil {
			return fmt.Errorf("insert quota snapshot: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit snapshot: %w", err)
	}
	return nil
}

// History returns stored snapshots for one window in chronological order.
func (s *Store) History(ctx context.Context, accountID int64, windowName string) ([]Snapshot, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, account_id, window_name, unit, used, limit_value, starts_at, resets_at, cost_usd_today, fetched_at
		FROM quota_snapshots
		WHERE account_id = ? AND window_name = ?
		ORDER BY fetched_at ASC, id ASC`,
		accountID, windowName,
	)
	if err != nil {
		return nil, fmt.Errorf("query snapshot history: %w", err)
	}
	defer rows.Close()

	var snapshots []Snapshot
	for rows.Next() {
		snap, err := scanSnapshot(rows)
		if err != nil {
			return nil, fmt.Errorf("scan snapshot: %w", err)
		}
		snapshots = append(snapshots, snap)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("query snapshot history: %w", err)
	}
	return snapshots, nil
}

func (s *Store) hydrateAccount(ctx context.Context, acct *domain.ProviderAccount) error {
	rows, err := s.db.QueryContext(ctx, `
		SELECT window_name, unit, used, limit_value, starts_at, resets_at
		FROM quota_snapshots q
		WHERE q.account_id = ?
		  AND q.id = (
			SELECT q2.id FROM quota_snapshots q2
			WHERE q2.account_id = q.account_id AND q2.window_name = q.window_name
			ORDER BY q2.fetched_at DESC, q2.id DESC
			LIMIT 1
		  )
		ORDER BY CASE window_name WHEN '5h' THEN 0 WHEN 'monthly' THEN 1 ELSE 2 END, window_name`,
		acct.ID,
	)
	if err != nil {
		return fmt.Errorf("load latest windows: %w", err)
	}
	for rows.Next() {
		win, err := scanWindow(rows)
		if err != nil {
			rows.Close()
			return fmt.Errorf("scan latest window: %w", err)
		}
		acct.Windows = append(acct.Windows, win)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("load latest windows: %w", err)
	}

	err = s.db.QueryRowContext(ctx, `
		SELECT cost_usd_today FROM quota_snapshots
		WHERE account_id = ?
		ORDER BY fetched_at DESC, id DESC
		LIMIT 1`,
		acct.ID,
	).Scan(&acct.SpendTodayUSD)
	if errors.Is(err, sql.ErrNoRows) {
		acct.SpendTodayUSD = 0
		return nil
	}
	if err != nil {
		return fmt.Errorf("load latest spend: %w", err)
	}
	return nil
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanAccount(row rowScanner) (domain.ProviderAccount, error) {
	var acct domain.ProviderAccount
	var vendor, createdAt string
	if err := row.Scan(&acct.ID, &vendor, &acct.Label, &acct.SpendCap.DailyUSD, &createdAt); err != nil {
		return domain.ProviderAccount{}, err
	}
	acct.Vendor = domain.Vendor(vendor)
	created, err := parseDBTime(createdAt)
	if err != nil {
		return domain.ProviderAccount{}, fmt.Errorf("parse created_at: %w", err)
	}
	acct.CreatedAt = created
	return acct, nil
}

func scanWindow(row rowScanner) (domain.QuotaWindow, error) {
	var w domain.QuotaWindow
	var startsAt, resetsAt string
	if err := row.Scan(&w.Name, &w.Unit, &w.Used, &w.Limit, &startsAt, &resetsAt); err != nil {
		return domain.QuotaWindow{}, err
	}
	start, err := parseOptionalDBTime(startsAt)
	if err != nil {
		return domain.QuotaWindow{}, fmt.Errorf("parse starts_at: %w", err)
	}
	reset, err := parseDBTime(resetsAt)
	if err != nil {
		return domain.QuotaWindow{}, fmt.Errorf("parse resets_at: %w", err)
	}
	w.StartsAt = start
	w.ResetsAt = reset
	return w, nil
}

func scanSnapshot(row rowScanner) (Snapshot, error) {
	var snap Snapshot
	var startsAt, resetsAt, fetchedAt string
	if err := row.Scan(
		&snap.ID, &snap.AccountID, &snap.Window.Name, &snap.Window.Unit,
		&snap.Window.Used, &snap.Window.Limit, &startsAt, &resetsAt,
		&snap.CostTodayUSD, &fetchedAt,
	); err != nil {
		return Snapshot{}, err
	}
	start, err := parseOptionalDBTime(startsAt)
	if err != nil {
		return Snapshot{}, err
	}
	reset, err := parseDBTime(resetsAt)
	if err != nil {
		return Snapshot{}, err
	}
	fetched, err := parseDBTime(fetchedAt)
	if err != nil {
		return Snapshot{}, err
	}
	snap.Window.StartsAt = start
	snap.Window.ResetsAt = reset
	snap.FetchedAt = fetched
	return snap, nil
}

func formatDBTime(t time.Time) string {
	return t.UTC().Format(dbTimeFormat)
}

func parseDBTime(raw string) (time.Time, error) {
	if raw == "" {
		return time.Time{}, fmt.Errorf("empty timestamp")
	}
	t, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		return time.Time{}, err
	}
	return t.UTC(), nil
}

func parseOptionalDBTime(raw string) (time.Time, error) {
	if raw == "" {
		return time.Time{}, nil
	}
	return parseDBTime(raw)
}
