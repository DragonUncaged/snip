package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"snip/internal/base62"
	"snip/internal/cache"
	"snip/internal/config"
	"snip/internal/store"
)

const (
	testBase = "https://snip.test"
	chromeUA = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
)

// memStore is an in-memory LinkStore. Links are held and returned by value so
// callers never share a pointer with the store, like rows from a real query.
type memStore struct {
	mu     sync.Mutex
	nextID int64
	links  map[string]store.Link
}

func (m *memStore) CreateLink(_ context.Context, target, alias, ownerID string, expiresAt *time.Time, maxClicks *int64) (*store.Link, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.nextID++
	code := alias
	if code == "" {
		code = base62.Encode(uint64(m.nextID))
	} else if _, taken := m.links[code]; taken {
		return nil, store.ErrAliasTaken
	}
	l := store.Link{
		ID:         m.nextID,
		Code:       code,
		IsCustom:   alias != "",
		TargetURL:  target,
		AdminToken: "token-" + code,
		CreatedAt:  time.Now(),
		ExpiresAt:  expiresAt,
		MaxClicks:  maxClicks,
		OwnerID:    ownerID,
	}
	m.links[code] = l
	return &l, nil
}

func (m *memStore) GetLinkByCode(_ context.Context, code string) (*store.Link, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	l, ok := m.links[code]
	if !ok {
		return nil, store.ErrNotFound
	}
	return &l, nil
}

func (m *memStore) ListLinks(_ context.Context, ownerID string) ([]store.Link, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []store.Link{}
	for _, l := range m.links {
		if l.OwnerID == ownerID {
			out = append(out, l)
		}
	}
	return out, nil
}

// mayManage mirrors the WHERE clause of the real store.
func mayManage(l store.Link, cred store.Credential) bool {
	return (cred.AdminToken != "" && l.AdminToken == cred.AdminToken) ||
		(cred.UserID != "" && l.OwnerID == cred.UserID)
}

func (m *memStore) UpdateLink(_ context.Context, code string, cred store.Credential, p store.LinkPatch) (*store.Link, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	l, ok := m.links[code]
	if !ok || !mayManage(l, cred) {
		return nil, store.ErrNotFound
	}
	if p.TargetURL != nil {
		l.TargetURL = *p.TargetURL
	}
	if p.Disabled != nil {
		l.Disabled = *p.Disabled
	}
	m.links[code] = l
	return &l, nil
}

func (m *memStore) DeleteLink(_ context.Context, code string, cred store.Credential) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	l, ok := m.links[code]
	if !ok || !mayManage(l, cred) {
		return store.ErrNotFound
	}
	delete(m.links, code)
	return nil
}

func (m *memStore) LinkStats(_ context.Context, _ int64) (*store.Stats, error) {
	return &store.Stats{TotalClicks: 3, UniqueVisitors: 2}, nil
}

// seed stores a link in whatever state the test needs.
func (m *memStore) seed(l store.Link) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.nextID++
	l.ID = m.nextID
	l.AdminToken = "token-" + l.Code
	m.links[l.Code] = l
}

type memRecorder struct {
	mu     sync.Mutex
	clicks []store.Click
}

func (r *memRecorder) Record(c store.Click) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.clicks = append(r.clicks, c)
}

func (r *memRecorder) all() []store.Click {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]store.Click(nil), r.clicks...)
}

type env struct {
	h   http.Handler
	st  *memStore
	rec *memRecorder
}

func newEnv(t *testing.T) *env {
	t.Helper()
	return newEnvWithAuth(t, nil)
}

func newEnvWithAuth(t *testing.T, auth Authenticator) *env {
	t.Helper()
	st := &memStore{links: map[string]store.Link{}}
	rec := &memRecorder{}
	web := fstest.MapFS{
		"index.html":          {Data: []byte("<title>home</title>")},
		"stats.html":          {Data: []byte("<title>stats</title>")},
		"_next/static/app.js": {Data: []byte("console.log(1)")},
	}
	cfg := &config.Config{Port: "8080", BaseURL: testBase, HashSecret: "test-secret"}
	srv := New(cfg, st, cache.New(100, time.Minute, st.GetLinkByCode), rec, web, auth)
	return &env{h: srv.Handler(), st: st, rec: rec}
}

// do sends one request. Headers are passed as name, value pairs.
func (e *env) do(method, path, body string, headers ...string) *httptest.ResponseRecorder {
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, rd)
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, req)
	return w
}

type linkBody struct {
	Code       string `json:"code"`
	IsCustom   bool   `json:"is_custom"`
	TargetURL  string `json:"target_url"`
	ShortURL   string `json:"short_url"`
	QRURL      string `json:"qr_url"`
	StatsURL   string `json:"stats_url"`
	AdminToken string `json:"admin_token"`
}

func decode[T any](t *testing.T, w *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
		t.Fatalf("decoding %q: %v", w.Body.String(), err)
	}
	return v
}

func (e *env) create(t *testing.T, body string) linkBody {
	t.Helper()
	w := e.do(http.MethodPost, "/api/links", body)
	if w.Code != http.StatusCreated {
		t.Fatalf("create %s: status %d, body %s", body, w.Code, w.Body)
	}
	return decode[linkBody](t, w)
}

func wantStatus(t *testing.T, w *httptest.ResponseRecorder, want int) {
	t.Helper()
	if w.Code != want {
		t.Fatalf("status = %d, want %d (body %s)", w.Code, want, w.Body)
	}
}

func TestCreateThenRedirect(t *testing.T) {
	e := newEnv(t)
	link := e.create(t, `{"url":"example.com/path?q=1"}`)

	if link.TargetURL != "https://example.com/path?q=1" {
		t.Errorf("target_url = %q, want the https:// default applied", link.TargetURL)
	}
	if link.ShortURL != testBase+"/"+link.Code {
		t.Errorf("short_url = %q", link.ShortURL)
	}
	if link.QRURL != testBase+"/api/links/"+link.Code+"/qr" {
		t.Errorf("qr_url = %q", link.QRURL)
	}
	if link.AdminToken == "" {
		t.Error("creation must return the admin token")
	}

	w := e.do(http.MethodGet, "/"+link.Code, "",
		"User-Agent", chromeUA,
		"Referer", "https://News.Example.org/item?id=1",
		"CF-IPCountry", "in")
	wantStatus(t, w, http.StatusFound)
	if loc := w.Header().Get("Location"); loc != link.TargetURL {
		t.Errorf("Location = %q, want %q", loc, link.TargetURL)
	}
	if cc := w.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", cc)
	}

	clicks := e.rec.all()
	if len(clicks) != 1 {
		t.Fatalf("recorded %d clicks, want 1", len(clicks))
	}
	c := clicks[0]
	if c.Code != link.Code || c.Device != "Desktop" || c.Browser != "Chrome" ||
		c.Referrer != "news.example.org" || c.Country != "IN" {
		t.Errorf("click = %+v", c)
	}
	if c.IPHash == "" || strings.Contains(c.IPHash, "192.0.2.1") {
		t.Errorf("ip hash = %q, want a non-empty hash that hides the address", c.IPHash)
	}
}

func TestCreateRejectsBadInput(t *testing.T) {
	cases := map[string]string{
		"not json":           `nope`,
		"missing url":        `{}`,
		"non-http scheme":    `{"url":"ftp://example.com/file"}`,
		"localhost":          `{"url":"http://localhost:3000"}`,
		"loopback v4":        `{"url":"http://127.0.0.1/admin"}`,
		"loopback v6":        `{"url":"http://[::1]/"}`,
		"private range":      `{"url":"http://10.1.2.3/"}`,
		"points at itself":   `{"url":"https://snip.test/abc"}`,
		"url too long":       `{"url":"https://example.com/` + strings.Repeat("a", maxURLLength) + `"}`,
		"alias too short":    `{"url":"https://example.com","alias":"ab"}`,
		"alias bad chars":    `{"url":"https://example.com","alias":"has space"}`,
		"alias reserved":     `{"url":"https://example.com","alias":"API"}`,
		"negative clicks":    `{"url":"https://example.com","max_clicks":-1}`,
		"negative expiry":    `{"url":"https://example.com","expires_in_minutes":-5}`,
		"expiry over a year": `{"url":"https://example.com","expires_in_minutes":600000}`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			w := e.do(http.MethodPost, "/api/links", body)
			wantStatus(t, w, http.StatusBadRequest)
			if msg := decode[map[string]string](t, w)["error"]; msg == "" {
				t.Error("400 without an error message")
			}
		})
	}
}

func TestCustomAlias(t *testing.T) {
	e := newEnv(t)

	// Looking the alias up first leaves a negative cache entry behind; creating
	// the link has to clear it.
	wantStatus(t, e.do(http.MethodGet, "/launch", ""), http.StatusNotFound)

	link := e.create(t, `{"url":"https://example.com","alias":"launch"}`)
	if link.Code != "launch" || !link.IsCustom {
		t.Errorf("link = %+v, want the custom alias", link)
	}
	wantStatus(t, e.do(http.MethodGet, "/launch", ""), http.StatusFound)

	w := e.do(http.MethodPost, "/api/links", `{"url":"https://example.org","alias":"launch"}`)
	wantStatus(t, w, http.StatusConflict)
}

func TestRedirectForDeadLinks(t *testing.T) {
	e := newEnv(t)
	past := time.Now().Add(-time.Hour)
	limit := int64(2)
	e.st.seed(store.Link{Code: "expired", TargetURL: "https://example.com", ExpiresAt: &past})
	e.st.seed(store.Link{Code: "disabled", TargetURL: "https://example.com", Disabled: true})
	e.st.seed(store.Link{Code: "used-up", TargetURL: "https://example.com", MaxClicks: &limit, ClickCount: 2})

	for _, code := range []string{"expired", "disabled", "used-up"} {
		wantStatus(t, e.do(http.MethodGet, "/"+code, ""), http.StatusGone)
	}

	w := e.do(http.MethodGet, "/nothing-here", "")
	wantStatus(t, w, http.StatusNotFound)
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("404 Content-Type = %q, want the HTML error page", ct)
	}

	if n := len(e.rec.all()); n != 0 {
		t.Errorf("recorded %d clicks for links that did not redirect", n)
	}
}

func TestBotsAndHeadRequestsAreNotCounted(t *testing.T) {
	e := newEnv(t)
	link := e.create(t, `{"url":"https://example.com"}`)

	previewers := []string{
		"WhatsApp/2.23.20.0 A",
		"facebookexternalhit/1.1 (+http://www.facebook.com/externalhit_uatext.php)",
		"Slackbot-LinkExpanding 1.0 (+https://api.slack.com/robots)",
		"curl/8.7.1",
	}
	for _, ua := range previewers {
		wantStatus(t, e.do(http.MethodGet, "/"+link.Code, "", "User-Agent", ua), http.StatusFound)
	}
	wantStatus(t, e.do(http.MethodHead, "/"+link.Code, "", "User-Agent", chromeUA), http.StatusFound)
	if n := len(e.rec.all()); n != 0 {
		t.Fatalf("recorded %d clicks from previews and HEAD probes, want 0", n)
	}

	wantStatus(t, e.do(http.MethodGet, "/"+link.Code, "", "User-Agent", chromeUA), http.StatusFound)
	if n := len(e.rec.all()); n != 1 {
		t.Errorf("recorded %d clicks for one real visit, want 1", n)
	}
}

func TestLinkMetadataAndStats(t *testing.T) {
	e := newEnv(t)
	link := e.create(t, `{"url":"https://example.com"}`)

	w := e.do(http.MethodGet, "/api/links/"+link.Code, "")
	wantStatus(t, w, http.StatusOK)
	if strings.Contains(w.Body.String(), link.AdminToken) {
		t.Error("metadata leaks the admin token")
	}

	w = e.do(http.MethodGet, "/api/links/"+link.Code+"/stats", "")
	wantStatus(t, w, http.StatusOK)
	got := decode[struct {
		Link  linkBody    `json:"link"`
		Stats store.Stats `json:"stats"`
	}](t, w)
	if got.Link.Code != link.Code || got.Stats.TotalClicks != 3 {
		t.Errorf("stats response = %+v", got)
	}
	if strings.Contains(w.Body.String(), link.AdminToken) {
		t.Error("stats leak the admin token")
	}

	wantStatus(t, e.do(http.MethodGet, "/api/links/missing/stats", ""), http.StatusNotFound)
}

func TestDeleteNeedsTheAdminToken(t *testing.T) {
	e := newEnv(t)
	link := e.create(t, `{"url":"https://example.com"}`)
	path := "/api/links/" + link.Code

	// Warm the cache so the delete has something to invalidate.
	wantStatus(t, e.do(http.MethodGet, "/"+link.Code, ""), http.StatusFound)

	wantStatus(t, e.do(http.MethodDelete, path, ""), http.StatusUnauthorized)
	wantStatus(t, e.do(http.MethodDelete, path, "", "X-Admin-Token", "wrong"), http.StatusNotFound)
	wantStatus(t, e.do(http.MethodGet, "/"+link.Code, ""), http.StatusFound)

	wantStatus(t, e.do(http.MethodDelete, path, "", "X-Admin-Token", link.AdminToken), http.StatusNoContent)
	wantStatus(t, e.do(http.MethodGet, path, ""), http.StatusNotFound)
	wantStatus(t, e.do(http.MethodGet, "/"+link.Code, ""), http.StatusNotFound)
}

func TestUpdateLink(t *testing.T) {
	e := newEnv(t)
	link := e.create(t, `{"url":"https://example.com"}`)
	path := "/api/links/" + link.Code
	owner := []string{"X-Admin-Token", link.AdminToken}

	wantStatus(t, e.do(http.MethodPatch, path, `{"disabled":true}`), http.StatusUnauthorized)
	wantStatus(t, e.do(http.MethodPatch, path, `{"disabled":true}`, "X-Admin-Token", "wrong"), http.StatusNotFound)
	wantStatus(t, e.do(http.MethodPatch, path, `{}`, owner...), http.StatusBadRequest)
	wantStatus(t, e.do(http.MethodPatch, path, `{"url":"http://localhost/"}`, owner...), http.StatusBadRequest)

	// Nothing above may have changed the link; this also warms the cache.
	wantStatus(t, e.do(http.MethodGet, "/"+link.Code, ""), http.StatusFound)

	w := e.do(http.MethodPatch, path, `{"disabled":true}`, owner...)
	wantStatus(t, w, http.StatusOK)
	if strings.Contains(w.Body.String(), link.AdminToken) {
		t.Error("update response leaks the admin token")
	}
	got := decode[struct {
		Disabled  bool   `json:"disabled"`
		TargetURL string `json:"target_url"`
	}](t, w)
	if !got.Disabled || got.TargetURL != "https://example.com" {
		t.Errorf("after disabling: %+v, want disabled with the destination untouched", got)
	}
	wantStatus(t, e.do(http.MethodGet, "/"+link.Code, ""), http.StatusGone)

	w = e.do(http.MethodPatch, path, `{"disabled":false,"url":"example.org/new"}`, owner...)
	wantStatus(t, w, http.StatusOK)
	w = e.do(http.MethodGet, "/"+link.Code, "")
	wantStatus(t, w, http.StatusFound)
	if loc := w.Header().Get("Location"); loc != "https://example.org/new" {
		t.Errorf("Location = %q, want the new destination", loc)
	}
}

func TestQRCode(t *testing.T) {
	e := newEnv(t)
	link := e.create(t, `{"url":"https://example.com"}`)
	path := "/api/links/" + link.Code + "/qr"

	w := e.do(http.MethodGet, path+"?size=128", "")
	wantStatus(t, w, http.StatusOK)
	if ct := w.Header().Get("Content-Type"); ct != "image/png" {
		t.Errorf("Content-Type = %q", ct)
	}
	if !strings.HasPrefix(w.Body.String(), "\x89PNG") {
		t.Error("body is not a PNG")
	}
	etag := w.Header().Get("ETag")
	if etag == "" {
		t.Fatal("no ETag")
	}

	w = e.do(http.MethodGet, path+"?size=128", "", "If-None-Match", etag)
	wantStatus(t, w, http.StatusNotModified)
	if w.Body.Len() != 0 {
		t.Error("304 carries a body")
	}
	if w.Header().Get("ETag") != etag || w.Header().Get("Cache-Control") == "" {
		t.Errorf("304 headers = %v, want ETag and Cache-Control", w.Header())
	}

	// A different size is a different image.
	wantStatus(t, e.do(http.MethodGet, path+"?size=256", "", "If-None-Match", etag), http.StatusOK)
	wantStatus(t, e.do(http.MethodGet, path+"?size=10", ""), http.StatusBadRequest)
	wantStatus(t, e.do(http.MethodGet, "/api/links/missing/qr", ""), http.StatusNotFound)
}

func TestFrontendFilesWinOverShortCodes(t *testing.T) {
	e := newEnv(t)

	w := e.do(http.MethodGet, "/", "")
	wantStatus(t, w, http.StatusOK)
	if !strings.Contains(w.Body.String(), "home") {
		t.Errorf("/ served %q", w.Body)
	}

	// "stats" is a valid code shape, but stats.html exists in the export.
	w = e.do(http.MethodGet, "/stats", "")
	wantStatus(t, w, http.StatusOK)
	if !strings.Contains(w.Body.String(), "stats") {
		t.Errorf("/stats served %q", w.Body)
	}

	w = e.do(http.MethodGet, "/_next/static/app.js", "")
	wantStatus(t, w, http.StatusOK)
	if cc := w.Header().Get("Cache-Control"); !strings.Contains(cc, "immutable") {
		t.Errorf("hashed asset Cache-Control = %q", cc)
	}

	wantStatus(t, e.do(http.MethodGet, "/no/such/page", ""), http.StatusNotFound)
	wantStatus(t, e.do(http.MethodPost, "/", ""), http.StatusMethodNotAllowed)
}

func TestSecurityHeadersOnEveryResponse(t *testing.T) {
	e := newEnv(t)
	link := e.create(t, `{"url":"https://example.com"}`)

	for _, path := range []string{"/", "/stats", "/api/healthz", "/" + link.Code, "/missing"} {
		h := e.do(http.MethodGet, path, "").Header()
		if h.Get("X-Frame-Options") != "DENY" || h.Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("GET %s: headers %v", path, h)
		}
	}
}

func TestHealth(t *testing.T) {
	w := newEnv(t).do(http.MethodGet, "/api/healthz", "")
	wantStatus(t, w, http.StatusOK)
	if got := decode[map[string]string](t, w)["status"]; got != "ok" {
		t.Errorf("status = %q", got)
	}
}

func TestCreateIsRateLimitedPerIP(t *testing.T) {
	e := newEnv(t)
	for i := 0; i < 10; i++ {
		e.create(t, `{"url":"https://example.com"}`)
	}
	w := e.do(http.MethodPost, "/api/links", `{"url":"https://example.com"}`)
	wantStatus(t, w, http.StatusTooManyRequests)
	if w.Header().Get("Retry-After") == "" {
		t.Error("429 without Retry-After")
	}
	// Reads have their own, much larger budget.
	wantStatus(t, e.do(http.MethodGet, "/api/healthz", ""), http.StatusOK)
}

func TestParseUserAgent(t *testing.T) {
	cases := []struct {
		ua, device, browser string
	}{
		{"", "Unknown", "Unknown"},
		{chromeUA, "Desktop", "Chrome"},
		{"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36 Edg/131.0.0.0", "Desktop", "Edge"},
		{"Mozilla/5.0 (X11; Linux x86_64; rv:133.0) Gecko/20100101 Firefox/133.0", "Desktop", "Firefox"},
		{"Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Mobile/15E148 Safari/604.1", "Mobile", "Safari"},
		{"Mozilla/5.0 (Linux; Android 15; Pixel 9) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Mobile Safari/537.36", "Mobile", "Chrome"},
		{"Mozilla/5.0 (iPad; CPU OS 18_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Mobile/15E148 Safari/604.1", "Tablet", "Safari"},
		{"curl/8.7.1", "Bot", "Bot"},
		{"WhatsApp/2.23.20.0 A", "Bot", "Bot"},
		{"facebookexternalhit/1.1 (+http://www.facebook.com/externalhit_uatext.php)", "Bot", "Bot"},
		{"Mozilla/5.0 (compatible; Googlebot/2.1; +http://www.google.com/bot.html)", "Bot", "Bot"},
	}
	for _, c := range cases {
		device, browser := parseUserAgent(c.ua)
		if device != c.device || browser != c.browser {
			t.Errorf("parseUserAgent(%q) = %s/%s, want %s/%s", c.ua, device, browser, c.device, c.browser)
		}
	}
}

func TestRefererHost(t *testing.T) {
	cases := map[string]string{
		"":                               "",
		"https://News.Example.org/a?b=c": "news.example.org",
		"not a url":                      "",
	}
	for in, want := range cases {
		if got := refererHost(in); got != want {
			t.Errorf("refererHost(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestVisitorHash(t *testing.T) {
	s := &Server{cfg: &config.Config{HashSecret: "a"}}
	other := &Server{cfg: &config.Config{HashSecret: "b"}}

	h := s.visitorHash("203.0.113.9")
	if h != s.visitorHash("203.0.113.9") {
		t.Error("same visitor, same day should hash the same")
	}
	if h == s.visitorHash("203.0.113.10") {
		t.Error("different visitors share a hash")
	}
	if h == other.visitorHash("203.0.113.9") {
		t.Error("hash does not depend on the secret")
	}
}

func TestIPLimiterKeepsABucketPerAddress(t *testing.T) {
	// The refill rate is far too slow to matter within the test.
	l := newIPLimiter(0.001, 3)
	for i := 0; i < 3; i++ {
		if !l.allow("198.51.100.1") {
			t.Fatalf("request %d was limited inside the burst", i+1)
		}
	}
	if l.allow("198.51.100.1") {
		t.Error("request past the burst was allowed")
	}
	if !l.allow("198.51.100.2") {
		t.Error("a second address was limited by the first one's traffic")
	}
}
