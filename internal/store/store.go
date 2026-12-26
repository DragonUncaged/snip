// Package store is the single place that talks to Postgres. All tables live in
// the dedicated "shortener" schema.
package store

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"snip/internal/base62"
	"snip/migrations"
)

var (
	ErrNotFound   = errors.New("link not found")
	ErrAliasTaken = errors.New("alias already taken")
)

type Link struct {
	ID         int64      `json:"-"`
	Code       string     `json:"code"`
	IsCustom   bool       `json:"is_custom"`
	TargetURL  string     `json:"target_url"`
	AdminToken string     `json:"-"`
	CreatedAt  time.Time  `json:"created_at"`
	ExpiresAt  *time.Time `json:"expires_at,omitempty"`
	MaxClicks  *int64     `json:"max_clicks,omitempty"`
	ClickCount int64      `json:"click_count"`
	Disabled   bool       `json:"disabled"`
	// OwnerID is the Clerk user the link belongs to, empty for links made
	// without an account.
	OwnerID string `json:"-"`
}

// Credential is what a caller offers to prove a link is theirs. Either field
// is enough, and an empty one never matches.
type Credential struct {
	AdminToken string
	UserID     string
}

type Click struct {
	LinkID int64
	// Code is carried for cache invalidation after a flush; not persisted.
	Code     string
	At       time.Time
	Referrer string
	Device   string
	Browser  string
	Country  string
	IPHash   string
}

type Store struct {
	pool *pgxpool.Pool
}

func New(ctx context.Context, databaseURL string) (*Store, error) {
	cfg, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		return nil, err
	}
	// Small hosted databases have a modest connection budget — stay small. No
	// connection is held open when idle, so a serverless Postgres like Neon
	// can scale to zero.
	cfg.MaxConns = 6
	cfg.MinConns = 0
	cfg.MaxConnIdleTime = 5 * time.Minute
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	return &Store{pool: pool}, nil
}

func (s *Store) Close() { s.pool.Close() }

// migrationLock is an arbitrary key for the advisory lock Migrate takes.
const migrationLock = 7_364_501

// Migrate applies embedded migrations in filename order, all or nothing. Every
// statement is written to be idempotent, so re-running at each boot is safe.
// The lock makes instances that start together take turns; without it their
// schema changes can deadlock and take one of them down.
func (s *Store) Migrate(ctx context.Context) error {
	names, err := fs.Glob(migrations.FS, "*.sql")
	if err != nil {
		return err
	}
	sort.Strings(names)
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `select pg_advisory_xact_lock($1)`, migrationLock); err != nil {
			return err
		}
		for _, name := range names {
			sql, err := fs.ReadFile(migrations.FS, name)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, string(sql)); err != nil {
				return fmt.Errorf("migration %s: %w", name, err)
			}
		}
		return nil
	})
}

// EnsurePartitions creates the click partitions for this month and next.
func (s *Store) EnsurePartitions(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, `select shortener.ensure_click_partitions()`)
	return err
}

const linkColumns = `id, code, is_custom, target_url, admin_token, created_at,
	expires_at, max_clicks, click_count, disabled, coalesce(owner_id, '')`

func scanLink(row pgx.Row) (*Link, error) {
	var l Link
	err := row.Scan(&l.ID, &l.Code, &l.IsCustom, &l.TargetURL, &l.AdminToken,
		&l.CreatedAt, &l.ExpiresAt, &l.MaxClicks, &l.ClickCount, &l.Disabled, &l.OwnerID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &l, nil
}

// CreateLink inserts a link. With an alias the code is the alias; otherwise
// the row is inserted first and its identity ID is turned into a base62 code.
// A generated code can collide with a previously chosen custom alias; since
// the code is a pure function of the ID, the retry simply inserts again to
// draw a fresh ID. ownerID is empty for links made without an account.
func (s *Store) CreateLink(ctx context.Context, target, alias, ownerID string, expiresAt *time.Time, maxClicks *int64) (*Link, error) {
	token, err := randomToken()
	if err != nil {
		return nil, err
	}

	if alias != "" {
		row := s.pool.QueryRow(ctx, `
			insert into shortener.links (code, is_custom, target_url, admin_token, expires_at, max_clicks, owner_id)
			values ($1, true, $2, $3, $4, $5, $6)
			returning `+linkColumns,
			alias, target, token, expiresAt, maxClicks, nullable(ownerID))
		l, err := scanLink(row)
		if isUniqueViolation(err) {
			return nil, ErrAliasTaken
		}
		return l, err
	}

	for attempt := 0; attempt < 3; attempt++ {
		var l *Link
		err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
			// Placeholder code keeps the unique constraint satisfied until
			// the real code is derived from the assigned ID.
			var id int64
			if err := tx.QueryRow(ctx, `
				insert into shortener.links (code, is_custom, target_url, admin_token, expires_at, max_clicks, owner_id)
				values ('pending:' || gen_random_uuid(), false, $1, $2, $3, $4, $5)
				returning id`,
				target, token, expiresAt, maxClicks, nullable(ownerID)).Scan(&id); err != nil {
				return err
			}
			row := tx.QueryRow(ctx, `
				update shortener.links set code = $1 where id = $2
				returning `+linkColumns,
				base62.Encode(uint64(id)), id)
			var err error
			l, err = scanLink(row)
			return err
		})
		if err == nil {
			return l, nil
		}
		if !isUniqueViolation(err) {
			return nil, err
		}
	}
	return nil, fmt.Errorf("could not allocate a unique code: %w", err)
}

func (s *Store) GetLinkByCode(ctx context.Context, code string) (*Link, error) {
	row := s.pool.QueryRow(ctx,
		`select `+linkColumns+` from shortener.links where code = $1`, code)
	return scanLink(row)
}

// maxOwnedLinks caps one ListLinks call.
const maxOwnedLinks = 100

// ListLinks returns a user's most recent links, newest first.
func (s *Store) ListLinks(ctx context.Context, ownerID string) ([]Link, error) {
	rows, err := s.pool.Query(ctx, `
		select `+linkColumns+` from shortener.links
		where owner_id = $1 order by created_at desc limit $2`,
		ownerID, maxOwnedLinks)
	if err != nil {
		return nil, err
	}
	return collectRows[Link](rows, func(r pgx.Rows, v *Link) error {
		l, err := scanLink(r)
		if err != nil {
			return err
		}
		*v = *l
		return nil
	})
}

// LinkPatch holds the fields a link's owner may change. A nil field is left
// as it is.
type LinkPatch struct {
	TargetURL *string
	Disabled  *bool
}

// UpdateLink applies a patch if the credential matches. As with DeleteLink, a
// wrong credential and a missing link both come back as ErrNotFound.
func (s *Store) UpdateLink(ctx context.Context, code string, cred Credential, p LinkPatch) (*Link, error) {
	row := s.pool.QueryRow(ctx, `
		update shortener.links
		set target_url = coalesce($4, target_url),
		    disabled   = coalesce($5, disabled)
		where code = $1 and (admin_token = $2 or owner_id = $3)
		returning `+linkColumns,
		code, nullable(cred.AdminToken), nullable(cred.UserID), p.TargetURL, p.Disabled)
	return scanLink(row)
}

// DeleteLink removes a link if the credential matches. Click history goes with
// it via ON DELETE CASCADE.
func (s *Store) DeleteLink(ctx context.Context, code string, cred Credential) error {
	tag, err := s.pool.Exec(ctx,
		`delete from shortener.links
		 where code = $1 and (admin_token = $2 or owner_id = $3)`,
		code, nullable(cred.AdminToken), nullable(cred.UserID))
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// InsertClicks bulk-loads click events with COPY and folds the per-link
// totals into links.click_count in one statement.
func (s *Store) InsertClicks(ctx context.Context, clicks []Click) error {
	if len(clicks) == 0 {
		return nil
	}
	rows := make([][]any, len(clicks))
	counts := map[int64]int64{}
	for i, c := range clicks {
		rows[i] = []any{c.LinkID, c.At, nullable(c.Referrer), nullable(c.Device),
			nullable(c.Browser), nullable(c.Country), nullable(c.IPHash)}
		counts[c.LinkID]++
	}
	_, err := s.pool.CopyFrom(ctx,
		pgx.Identifier{"shortener", "link_clicks"},
		[]string{"link_id", "clicked_at", "referrer", "device", "browser", "country", "ip_hash"},
		pgx.CopyFromRows(rows))
	if err != nil {
		return err
	}

	ids := make([]int64, 0, len(counts))
	ns := make([]int64, 0, len(counts))
	for id, n := range counts {
		ids = append(ids, id)
		ns = append(ns, n)
	}
	_, err = s.pool.Exec(ctx, `
		update shortener.links l
		set click_count = l.click_count + v.n
		from (select unnest($1::bigint[]) as id, unnest($2::bigint[]) as n) v
		where l.id = v.id`, ids, ns)
	return err
}

type DayCount struct {
	Date   string `json:"date"`
	Clicks int64  `json:"clicks"`
}

type NameCount struct {
	Name  string `json:"name"`
	Count int64  `json:"count"`
}

type Stats struct {
	TotalClicks    int64       `json:"total_clicks"`
	UniqueVisitors int64       `json:"unique_visitors"`
	Series         []DayCount  `json:"series"`
	Referrers      []NameCount `json:"referrers"`
	Devices        []NameCount `json:"devices"`
	Browsers       []NameCount `json:"browsers"`
	Countries      []NameCount `json:"countries"`
}

// LinkStats aggregates click analytics for the last 30 days (series) plus
// all-time breakdowns capped at the top 8 per dimension.
func (s *Store) LinkStats(ctx context.Context, linkID int64) (*Stats, error) {
	st := &Stats{}

	err := s.pool.QueryRow(ctx, `
		select count(*), count(distinct ip_hash)
		from shortener.link_clicks where link_id = $1`, linkID).
		Scan(&st.TotalClicks, &st.UniqueVisitors)
	if err != nil {
		return nil, err
	}

	rows, err := s.pool.Query(ctx, `
		select to_char(d, 'YYYY-MM-DD'), coalesce(c.n, 0)
		from generate_series(
			date_trunc('day', now() at time zone 'utc') - interval '29 days',
			date_trunc('day', now() at time zone 'utc'),
			interval '1 day') d
		left join (
			select date_trunc('day', clicked_at at time zone 'utc') as day, count(*) as n
			from shortener.link_clicks
			where link_id = $1 and clicked_at > now() - interval '31 days'
			group by 1
		) c on c.day = d
		order by d`, linkID)
	if err != nil {
		return nil, err
	}
	st.Series, err = collectRows[DayCount](rows, func(r pgx.Rows, v *DayCount) error {
		return r.Scan(&v.Date, &v.Clicks)
	})
	if err != nil {
		return nil, err
	}

	for _, dim := range []struct {
		col  string
		dest *[]NameCount
	}{
		{"referrer", &st.Referrers},
		{"device", &st.Devices},
		{"browser", &st.Browsers},
		{"country", &st.Countries},
	} {
		rows, err := s.pool.Query(ctx, fmt.Sprintf(`
			select coalesce(%s, '(none)'), count(*) as n
			from shortener.link_clicks where link_id = $1
			group by 1 order by n desc limit 8`, dim.col), linkID)
		if err != nil {
			return nil, err
		}
		*dim.dest, err = collectRows[NameCount](rows, func(r pgx.Rows, v *NameCount) error {
			return r.Scan(&v.Name, &v.Count)
		})
		if err != nil {
			return nil, err
		}
	}
	return st, nil
}

func collectRows[T any](rows pgx.Rows, scan func(pgx.Rows, *T) error) ([]T, error) {
	defer rows.Close()
	out := []T{}
	for rows.Next() {
		var v T
		if err := scan(rows, &v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

func nullable(s string) *string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return &s
}

func randomToken() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
