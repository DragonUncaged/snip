package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
)

// fakeAuth maps session tokens to user IDs.
type fakeAuth map[string]string

func (f fakeAuth) UserID(_ context.Context, token string) (string, error) {
	if id, ok := f[token]; ok {
		return id, nil
	}
	return "", errors.New("bad token")
}

var (
	asAlice = []string{"Authorization", "Bearer alice-session"}
	asBob   = []string{"Authorization", "Bearer bob-session"}
	forged  = []string{"Authorization", "Bearer forged"}
)

func newAccountsEnv(t *testing.T) *env {
	return newEnvWithAuth(t, fakeAuth{"alice-session": "user_alice", "bob-session": "user_bob"})
}

type ownedLink struct {
	linkBody
	Owned bool `json:"owned"`
}

func (e *env) createAs(t *testing.T, who []string) ownedLink {
	t.Helper()
	w := e.do(http.MethodPost, "/api/links", `{"url":"https://example.com"}`, who...)
	wantStatus(t, w, http.StatusCreated)
	return decode[ownedLink](t, w)
}

func TestCreateNeedsASignedInUser(t *testing.T) {
	e := newAccountsEnv(t)
	const body = `{"url":"https://example.com"}`

	wantStatus(t, e.do(http.MethodPost, "/api/links", body), http.StatusUnauthorized)
	wantStatus(t, e.do(http.MethodPost, "/api/links", body, forged...), http.StatusUnauthorized)
	wantStatus(t, e.do(http.MethodPost, "/api/links", body, "Authorization", "alice-session"), http.StatusUnauthorized)

	link := e.createAs(t, asAlice)
	if !link.Owned {
		t.Error("a new link should be owned by its creator")
	}
	// Visitors never need an account.
	wantStatus(t, e.do(http.MethodGet, "/"+link.Code, ""), http.StatusFound)
	wantStatus(t, e.do(http.MethodGet, "/api/links/"+link.Code+"/qr", ""), http.StatusOK)
}

func TestListLinksShowsOnlyYourOwn(t *testing.T) {
	e := newAccountsEnv(t)
	alices := e.createAs(t, asAlice)
	e.createAs(t, asBob)

	wantStatus(t, e.do(http.MethodGet, "/api/links", ""), http.StatusUnauthorized)
	wantStatus(t, e.do(http.MethodGet, "/api/links", "", forged...), http.StatusUnauthorized)

	w := e.do(http.MethodGet, "/api/links", "", asAlice...)
	wantStatus(t, w, http.StatusOK)
	if strings.Contains(w.Body.String(), "admin_token") {
		t.Error("the list leaks admin tokens")
	}
	got := decode[struct{ Links []ownedLink }](t, w).Links
	if len(got) != 1 || got[0].Code != alices.Code || !got[0].Owned {
		t.Errorf("links = %+v, want only %s", got, alices.Code)
	}
}

func TestOwnerManagesWithoutTheAdminToken(t *testing.T) {
	e := newAccountsEnv(t)
	link := e.createAs(t, asAlice)
	path := "/api/links/" + link.Code

	for name, who := range map[string][]string{"bob": asBob, "a wrong token": {"X-Admin-Token", "wrong"}} {
		if c := e.do(http.MethodPatch, path, `{"disabled":true}`, who...).Code; c != http.StatusNotFound {
			t.Errorf("PATCH as %s: %d, want 404", name, c)
		}
		if c := e.do(http.MethodDelete, path, "", who...).Code; c != http.StatusNotFound {
			t.Errorf("DELETE as %s: %d, want 404", name, c)
		}
	}
	wantStatus(t, e.do(http.MethodDelete, path, "", forged...), http.StatusUnauthorized)

	w := e.do(http.MethodPatch, path, `{"disabled":true}`, asAlice...)
	wantStatus(t, w, http.StatusOK)
	if !decode[ownedLink](t, w).Owned {
		t.Error("the owner's update response should say owned")
	}
	// The admin token still works on its own, for scripts and shared control.
	wantStatus(t, e.do(http.MethodPatch, path, `{"disabled":false}`, "X-Admin-Token", link.AdminToken), http.StatusOK)
	wantStatus(t, e.do(http.MethodDelete, path, "", asAlice...), http.StatusNoContent)
}

func TestStatsSayWhetherTheLinkIsYours(t *testing.T) {
	e := newAccountsEnv(t)
	link := e.createAs(t, asAlice)
	for name, c := range map[string]struct {
		who  []string
		want bool
	}{"owner": {asAlice, true}, "someone else": {asBob, false}, "nobody": {nil, false}, "forged": {forged, false}} {
		w := e.do(http.MethodGet, "/api/links/"+link.Code+"/stats", "", c.who...)
		wantStatus(t, w, http.StatusOK)
		if got := decode[struct{ Link ownedLink }](t, w).Link.Owned; got != c.want {
			t.Errorf("%s: owned = %v, want %v", name, got, c.want)
		}
	}
}

func TestSessionTokensAreIgnoredWhenAccountsAreOff(t *testing.T) {
	e := newEnv(t)
	link := e.createAs(t, asAlice)
	if link.Owned {
		t.Error("nothing can be owned while accounts are off")
	}
	wantStatus(t, e.do(http.MethodGet, "/api/links", "", asAlice...), http.StatusUnauthorized)
	wantStatus(t, e.do(http.MethodDelete, "/api/links/"+link.Code, "", asAlice...), http.StatusUnauthorized)
}
