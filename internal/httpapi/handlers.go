package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	qrcode "github.com/skip2/go-qrcode"

	"snip/internal/store"
)

var (
	codeRe  = regexp.MustCompile(`^[A-Za-z0-9_-]{1,32}$`)
	aliasRe = regexp.MustCompile(`^[A-Za-z0-9_-]{3,32}$`)

	// Path segments the frontend or API own, plus common probe targets.
	reservedAliases = map[string]bool{
		"api": true, "stats": true, "index": true, "assets": true,
		"static": true, "admin": true, "login": true, "signup": true,
		"health": true, "healthz": true, "favicon": true, "robots": true,
		"sitemap": true, "qr": true, "links": true, "404": true, "410": true,
	}
)

const (
	maxURLLength  = 2048
	maxExpiryDays = 365

	// One message for a wrong credential and a missing link, so the API cannot be
	// used to probe which codes exist.
	errNoSuchLink = "no such link (or it is not yours)"
)

type createRequest struct {
	URL              string `json:"url"`
	Alias            string `json:"alias"`
	ExpiresInMinutes int64  `json:"expires_in_minutes"`
	MaxClicks        int64  `json:"max_clicks"`
}

// updateRequest uses pointers to tell "leave unchanged" from a zero value.
type updateRequest struct {
	URL      *string `json:"url"`
	Disabled *bool   `json:"disabled"`
}

type linkResponse struct {
	*store.Link
	ShortURL   string `json:"short_url"`
	QRURL      string `json:"qr_url"`
	StatsURL   string `json:"stats_url"`
	AdminToken string `json:"admin_token,omitempty"`
	// Owned tells a signed-in user that the link is theirs to manage.
	Owned bool `json:"owned"`
}

func (s *Server) linkResponse(l *store.Link, includeToken bool) linkResponse {
	resp := linkResponse{
		Link:     l,
		ShortURL: s.cfg.BaseURL + "/" + l.Code,
		QRURL:    s.cfg.BaseURL + "/api/links/" + l.Code + "/qr",
		StatsURL: s.cfg.BaseURL + "/stats?c=" + url.QueryEscape(l.Code),
	}
	if includeToken {
		resp.AdminToken = l.AdminToken
	}
	return resp
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleCreateLink(w http.ResponseWriter, r *http.Request) {
	owner := s.userID(r)
	if s.auth != nil && owner == "" {
		writeError(w, http.StatusUnauthorized, "sign in to create links")
		return
	}

	var req createRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}

	target, err := s.validateTarget(req.URL)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	alias := strings.TrimSpace(req.Alias)
	if alias != "" {
		if !aliasRe.MatchString(alias) {
			writeError(w, http.StatusBadRequest,
				"alias must be 3-32 characters: letters, digits, - or _")
			return
		}
		if reservedAliases[strings.ToLower(alias)] {
			writeError(w, http.StatusBadRequest, "this alias is reserved")
			return
		}
	}

	if req.ExpiresInMinutes < 0 {
		writeError(w, http.StatusBadRequest, "expires_in_minutes must be positive")
		return
	}
	if req.ExpiresInMinutes > maxExpiryDays*24*60 {
		writeError(w, http.StatusBadRequest, "expiry can be at most 365 days")
		return
	}
	if req.MaxClicks < 0 {
		writeError(w, http.StatusBadRequest, "max_clicks must be positive")
		return
	}
	// Zero means "not set" for both limits.
	var expiresAt *time.Time
	if req.ExpiresInMinutes > 0 {
		t := time.Now().Add(time.Duration(req.ExpiresInMinutes) * time.Minute)
		expiresAt = &t
	}
	var maxClicks *int64
	if req.MaxClicks > 0 {
		maxClicks = &req.MaxClicks
	}

	link, err := s.st.CreateLink(r.Context(), target, alias, owner, expiresAt, maxClicks)
	if errors.Is(err, store.ErrAliasTaken) {
		writeError(w, http.StatusConflict, "that alias is already taken")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not create link")
		return
	}
	// A just-created code may sit in the cache as a negative entry from a
	// lookup made moments ago — drop it so the link works immediately.
	s.cache.Invalidate(link.Code)
	resp := s.linkResponse(link, true)
	resp.Owned = owner != ""
	writeJSON(w, http.StatusCreated, resp)
}

// handleListLinks returns the signed-in user's own links, newest first.
func (s *Server) handleListLinks(w http.ResponseWriter, r *http.Request) {
	owner := s.userID(r)
	if owner == "" {
		writeError(w, http.StatusUnauthorized, "sign in to see your links")
		return
	}
	links, err := s.st.ListLinks(r.Context(), owner)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not load links")
		return
	}
	resp := make([]linkResponse, len(links))
	for i := range links {
		resp[i] = s.linkResponse(&links[i], false)
		resp[i].Owned = true
	}
	writeJSON(w, http.StatusOK, map[string]any{"links": resp})
}

// validateTarget accepts only public http(s) URLs and refuses self-referential
// links (shortening the shortener would make redirect loops).
func (s *Server) validateTarget(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", fmt.Errorf("url is required")
	}
	if len(raw) > maxURLLength {
		return "", fmt.Errorf("url is too long (max %d characters)", maxURLLength)
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("that does not look like a valid URL")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", fmt.Errorf("only http and https URLs are supported")
	}
	host := strings.ToLower(u.Hostname())
	if host == "localhost" || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") {
		return "", fmt.Errorf("that host cannot be shortened")
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		if addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast() || addr.IsUnspecified() {
			return "", fmt.Errorf("private and loopback addresses cannot be shortened")
		}
	}
	if base, err := url.Parse(s.cfg.BaseURL); err == nil && base.Host != "" &&
		strings.EqualFold(u.Host, base.Host) {
		return "", fmt.Errorf("cannot shorten a link that points at this service")
	}
	return u.String(), nil
}

func (s *Server) handleGetLink(w http.ResponseWriter, r *http.Request) {
	link, ok := s.lookupFresh(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, s.linkResponse(link, false))
}

func (s *Server) handleStats(w http.ResponseWriter, r *http.Request) {
	link, ok := s.lookupFresh(w, r)
	if !ok {
		return
	}
	stats, err := s.st.LinkStats(r.Context(), link.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not load stats")
		return
	}
	resp := s.linkResponse(link, false)
	resp.Owned = link.OwnerID != "" && link.OwnerID == s.userID(r)
	writeJSON(w, http.StatusOK, map[string]any{
		"link":  resp,
		"stats": stats,
	})
}

func (s *Server) handleQR(w http.ResponseWriter, r *http.Request) {
	link, ok := s.lookup(w, r)
	if !ok {
		return
	}
	size := 512
	if v := r.URL.Query().Get("size"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 64 || n > 2048 {
			writeError(w, http.StatusBadRequest, "size must be between 64 and 2048")
			return
		}
		size = n
	}
	// The image is a pure function of code and size, so a revalidation can be
	// answered without rendering it again.
	etag := fmt.Sprintf(`"%s-%d"`, link.Code, size)
	cacheable := func() {
		w.Header().Set("ETag", etag)
		w.Header().Set("Cache-Control", "public, max-age=86400")
	}
	if r.Header.Get("If-None-Match") == etag {
		cacheable()
		w.WriteHeader(http.StatusNotModified)
		return
	}
	png, err := qrcode.Encode(s.cfg.BaseURL+"/"+link.Code, qrcode.Medium, size)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not render QR code")
		return
	}
	cacheable()
	w.Header().Set("Content-Type", "image/png")
	w.Write(png)
}

// credential collects what the caller can prove ownership with: the admin
// token handed out at creation, a signed-in session, or both. It writes the
// 401 itself when there is neither.
func (s *Server) credential(w http.ResponseWriter, r *http.Request) (store.Credential, bool) {
	cred := store.Credential{
		AdminToken: r.Header.Get("X-Admin-Token"),
		UserID:     s.userID(r),
	}
	if cred == (store.Credential{}) {
		writeError(w, http.StatusUnauthorized, "sign in as the owner or send an X-Admin-Token header")
		return cred, false
	}
	return cred, true
}

// handleUpdateLink lets the owner switch a link off and on or point it at a
// new destination without changing the short code.
func (s *Server) handleUpdateLink(w http.ResponseWriter, r *http.Request) {
	code := chi.URLParam(r, "code")
	cred, ok := s.credential(w, r)
	if !ok {
		return
	}
	var req updateRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if req.URL == nil && req.Disabled == nil {
		writeError(w, http.StatusBadRequest, "nothing to update: send url and/or disabled")
		return
	}
	patch := store.LinkPatch{Disabled: req.Disabled}
	if req.URL != nil {
		target, err := s.validateTarget(*req.URL)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		patch.TargetURL = &target
	}

	link, err := s.st.UpdateLink(r.Context(), code, cred, patch)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, errNoSuchLink)
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not update link")
		return
	}
	s.cache.Invalidate(code)
	resp := s.linkResponse(link, false)
	resp.Owned = link.OwnerID != "" && link.OwnerID == cred.UserID
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleDeleteLink(w http.ResponseWriter, r *http.Request) {
	code := chi.URLParam(r, "code")
	cred, ok := s.credential(w, r)
	if !ok {
		return
	}
	err := s.st.DeleteLink(r.Context(), code, cred)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, errNoSuchLink)
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not delete link")
		return
	}
	s.cache.Invalidate(code)
	w.WriteHeader(http.StatusNoContent)
}

// lookup resolves {code} through the cache and writes the 404 for the caller.
// Redirect-adjacent endpoints (QR) use this; anything showing counters to a
// human uses lookupFresh so numbers aren't up to a cache-TTL stale.
func (s *Server) lookup(w http.ResponseWriter, r *http.Request) (*store.Link, bool) {
	return s.resolve(w, r, s.cache.Get)
}

func (s *Server) lookupFresh(w http.ResponseWriter, r *http.Request) (*store.Link, bool) {
	return s.resolve(w, r, s.st.GetLinkByCode)
}

func (s *Server) resolve(w http.ResponseWriter, r *http.Request,
	get func(context.Context, string) (*store.Link, error)) (*store.Link, bool) {
	code := chi.URLParam(r, "code")
	if !codeRe.MatchString(code) {
		writeError(w, http.StatusNotFound, "unknown link")
		return nil, false
	}
	link, err := get(r.Context(), code)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "unknown link")
		return nil, false
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "lookup failed")
		return nil, false
	}
	return link, true
}

func (s *Server) handleRedirect(w http.ResponseWriter, r *http.Request, code string) {
	link, err := s.cache.Get(r.Context(), code)
	if errors.Is(err, store.ErrNotFound) {
		s.serveNotFoundPage(w)
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "lookup failed")
		return
	}
	if link.Disabled ||
		(link.ExpiresAt != nil && time.Now().After(*link.ExpiresAt)) ||
		(link.MaxClicks != nil && link.ClickCount >= *link.MaxClicks) {
		s.serveGonePage(w)
		return
	}

	// Crawlers, link-preview fetchers and HEAD probes get the redirect but are
	// not counted: a chat app unfurling the link must not use up a click of a
	// max_clicks link, or show up as a visitor.
	device, browser := parseUserAgent(r.UserAgent())
	if r.Method == http.MethodGet && device != deviceBot {
		s.recorder.Record(store.Click{
			LinkID:   link.ID,
			Code:     link.Code,
			At:       time.Now().UTC(),
			Referrer: refererHost(r.Referer()),
			Device:   device,
			Browser:  browser,
			Country:  countryOf(r),
			IPHash:   s.visitorHash(clientIP(r)),
		})
	}

	// 302 (not 301) so browsers keep coming back: cached permanent redirects
	// would bypass analytics, expiry, and max-click checks entirely.
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, link.TargetURL, http.StatusFound)
}

// refererHost keeps only the host — full referrer URLs can carry junk and
// blow up cardinality in analytics.
func refererHost(ref string) string {
	if ref == "" {
		return ""
	}
	u, err := url.Parse(ref)
	if err != nil || u.Host == "" {
		return ""
	}
	return strings.ToLower(u.Host)
}

// countryOf reads the visitor country from CDN headers when present
// (Cloudflare, Vercel, Fly). Empty otherwise.
func countryOf(r *http.Request) string {
	for _, h := range []string{"CF-IPCountry", "X-Vercel-IP-Country", "Fly-Client-IP-Country"} {
		if v := r.Header.Get(h); v != "" && v != "XX" {
			return strings.ToUpper(v)
		}
	}
	return ""
}

const deviceBot = "Bot"

// botMarkers are lower-case user-agent fragments of clients that are not
// people: crawlers, command-line tools, and the fetchers chat apps use to
// build link previews (several of which don't call themselves bots).
var botMarkers = []string{
	"bot", "crawl", "spider", "slurp", "preview",
	"facebookexternalhit", "whatsapp",
	"curl", "wget", "python-requests", "go-http-client", "headlesschrome",
}

// parseUserAgent is intentionally tiny: analytics needs broad buckets, not a
// full UA database.
func parseUserAgent(ua string) (device, browser string) {
	if ua == "" {
		return "Unknown", "Unknown"
	}
	l := strings.ToLower(ua)
	for _, marker := range botMarkers {
		if strings.Contains(l, marker) {
			return deviceBot, deviceBot
		}
	}
	switch {
	case strings.Contains(l, "ipad") || strings.Contains(l, "tablet"):
		device = "Tablet"
	case strings.Contains(l, "mobi") || strings.Contains(l, "iphone") ||
		strings.Contains(l, "android"):
		device = "Mobile"
	default:
		device = "Desktop"
	}
	switch {
	case strings.Contains(l, "edg/"):
		browser = "Edge"
	case strings.Contains(l, "opr/") || strings.Contains(l, "opera"):
		browser = "Opera"
	case strings.Contains(l, "samsungbrowser"):
		browser = "Samsung Internet"
	case strings.Contains(l, "firefox/"):
		browser = "Firefox"
	case strings.Contains(l, "chrome/") || strings.Contains(l, "crios/"):
		browser = "Chrome"
	case strings.Contains(l, "safari/"):
		browser = "Safari"
	default:
		browser = "Other"
	}
	return device, browser
}

const errorPage = `<!doctype html>
<html lang="en"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>%s · Snip</title>
<style>
  body{margin:0;min-height:100vh;display:grid;place-items:center;
       background:#09090b;color:#fafafa;font-family:ui-sans-serif,system-ui,sans-serif}
  main{text-align:center;padding:2rem}
  h1{font-size:4rem;margin:0 0 .5rem;letter-spacing:-.05em}
  p{color:#a1a1aa;margin:0 0 1.5rem}
  a{color:#fafafa;border:1px solid #3f3f46;border-radius:.5rem;
    padding:.5rem 1rem;text-decoration:none}
  a:hover{background:#18181b}
</style></head>
<body><main><h1>%s</h1><p>%s</p><a href="/">Shorten a link</a></main></body></html>`

func (s *Server) serveNotFoundPage(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusNotFound)
	fmt.Fprintf(w, errorPage, "Not found", "404", "This short link does not exist.")
}

func (s *Server) serveGonePage(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusGone)
	fmt.Fprintf(w, errorPage, "Link unavailable", "410",
		"This short link has expired, reached its click limit, or was switched off.")
}
