// Package httpapi wires the HTTP surface: JSON API under /api, short-code
// redirects at the root, and the embedded frontend for everything else.
package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"snip/internal/cache"
	"snip/internal/config"
	"snip/internal/store"
)

// LinkStore is the persistence the HTTP layer needs. *store.Store is the real
// implementation; tests substitute an in-memory one.
type LinkStore interface {
	CreateLink(ctx context.Context, target, alias, ownerID string, expiresAt *time.Time, maxClicks *int64) (*store.Link, error)
	GetLinkByCode(ctx context.Context, code string) (*store.Link, error)
	ListLinks(ctx context.Context, ownerID string) ([]store.Link, error)
	UpdateLink(ctx context.Context, code string, cred store.Credential, patch store.LinkPatch) (*store.Link, error)
	DeleteLink(ctx context.Context, code string, cred store.Credential) error
	LinkStats(ctx context.Context, linkID int64) (*store.Stats, error)
}

// ClickRecorder receives one event per redirect. It must not block.
type ClickRecorder interface {
	Record(store.Click)
}

// Authenticator turns a session token into the user it belongs to.
type Authenticator interface {
	UserID(ctx context.Context, token string) (string, error)
}

type Server struct {
	cfg      *config.Config
	st       LinkStore
	cache    *cache.Cache
	recorder ClickRecorder
	web      fs.FS
	auth     Authenticator // nil when accounts are off
}

// New builds the server. auth may be nil, which turns accounts off: anyone can
// create links, and they are managed by admin token alone.
func New(cfg *config.Config, st LinkStore, c *cache.Cache, rec ClickRecorder, web fs.FS, auth Authenticator) *Server {
	return &Server{cfg: cfg, st: st, cache: c, recorder: rec, web: web, auth: auth}
}

func (s *Server) Handler() http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.RealIP)
	r.Use(middleware.Recoverer)
	r.Use(secureHeaders)
	r.Use(middleware.Timeout(30 * time.Second))

	// Writes are throttled hard (link creation is the abuse magnet); reads
	// and redirects get a generous budget.
	writeLimit := newIPLimiter(10.0/60, 10) // 10/min, burst 10
	readLimit := newIPLimiter(50, 100)      // 50/s, burst 100
	r.Use(readLimit.middleware)

	r.Route("/api", func(r chi.Router) {
		r.Get("/healthz", s.handleHealth)
		r.With(writeLimit.middleware).Post("/links", s.handleCreateLink)
		r.Get("/links", s.handleListLinks)
		r.Get("/links/{code}", s.handleGetLink)
		r.Get("/links/{code}/stats", s.handleStats)
		r.Get("/links/{code}/qr", s.handleQR)
		r.With(writeLimit.middleware).Patch("/links/{code}", s.handleUpdateLink)
		r.With(writeLimit.middleware).Delete("/links/{code}", s.handleDeleteLink)
	})

	r.NotFound(s.handleRootOrRedirect)
	return r
}

// secureHeaders keeps other sites from framing the UI (the stats page can
// disable and delete links, so it must not be clickjackable) and browsers
// from guessing content types.
func secureHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		next.ServeHTTP(w, r)
	})
}

// handleRootOrRedirect serves the embedded frontend when the path matches an
// exported file, otherwise treats a single path segment as a short code.
func (s *Server) handleRootOrRedirect(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	p := strings.Trim(path.Clean(r.URL.Path), "/")
	if p == "" {
		s.serveStatic(w, r, "index.html")
		return
	}
	if s.tryServeStatic(w, r, p) {
		return
	}
	if !strings.Contains(p, "/") && codeRe.MatchString(p) {
		s.handleRedirect(w, r, p)
		return
	}
	s.serveNotFoundPage(w)
}

// tryServeStatic serves p, p+".html", or p/index.html from the embedded
// frontend, returning false when none exists.
func (s *Server) tryServeStatic(w http.ResponseWriter, r *http.Request, p string) bool {
	for _, candidate := range []string{p, p + ".html", p + "/index.html"} {
		if info, err := fs.Stat(s.web, candidate); err == nil && !info.IsDir() {
			s.serveStatic(w, r, candidate)
			return true
		}
	}
	return false
}

func (s *Server) serveStatic(w http.ResponseWriter, r *http.Request, name string) {
	if strings.HasPrefix(name, "_next/") {
		// Hashed immutable assets.
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	}
	http.ServeFileFS(w, r, s.web, name)
}

// userID returns the signed-in user behind a request, or "" when accounts are
// off, no session token was sent, or the token is not valid. The token comes
// from the Authorization header and never from a cookie, so other sites cannot
// make a browser act as its user.
func (s *Server) userID(r *http.Request) string {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if s.auth == nil || !ok {
		return ""
	}
	id, err := s.auth.UserID(r.Context(), token)
	if err != nil {
		slog.Warn("session token refused", "err", err)
		return ""
	}
	return id
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func clientIP(r *http.Request) string {
	// middleware.RealIP has already folded X-Forwarded-For into RemoteAddr.
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// visitorHash produces a privacy-preserving daily-rotating visitor ID: the
// raw IP never reaches the database.
func (s *Server) visitorHash(ip string) string {
	day := time.Now().UTC().Format("2006-01-02")
	sum := sha256.Sum256([]byte(s.cfg.HashSecret + "|" + day + "|" + ip))
	return hex.EncodeToString(sum[:6])
}
