package auth

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/geraldpeng6/yuntun-lite/internal/store"
)

func newStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func TestRotateThenVerify(t *testing.T) {
	st := newStore(t)
	code, err := RotateCode(st)
	if err != nil {
		t.Fatal(err)
	}
	if len(code) != 9 || code[4] != '-' {
		t.Fatalf("unexpected code shape %q", code)
	}
	ok, err := VerifyCode(st, strings.ToLower(code))
	if err != nil || !ok {
		t.Fatalf("code should verify case-insensitively: ok=%v err=%v", ok, err)
	}
	if ok, _ := VerifyCode(st, "AAAA-AAAA"); ok {
		t.Fatal("wrong code verified")
	}
}

func TestVerifyWithoutCode(t *testing.T) {
	st := newStore(t)
	ok, err := VerifyCode(st, "AAAA-AAAA")
	if err != nil || ok {
		t.Fatalf("no stored code must not verify: ok=%v err=%v", ok, err)
	}
}

func TestTicketIsSingleUse(t *testing.T) {
	st := newStore(t)
	tok, err := IssueTicket(st, "open-webui")
	if err != nil {
		t.Fatal(err)
	}
	if app, err := ConsumeTicket(st, tok); err != nil || app != "open-webui" {
		t.Fatalf("first consume: app=%q err=%v", app, err)
	}
	if _, err := ConsumeTicket(st, tok); err == nil {
		t.Fatal("second consume should fail")
	}
}

func TestSessionCookieAndAuth(t *testing.T) {
	st := newStore(t)
	if err := st.CreateSession("s1", "admin"); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	SetCookie(rec, "s1", true)
	res := rec.Result()
	cookie := res.Cookies()[0]
	if cookie.Name != CookieName || !cookie.HttpOnly || !cookie.Secure {
		t.Fatalf("bad cookie %+v", cookie)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/apps", nil)
	req.AddCookie(cookie)
	sid, err := Authenticate(st, req)
	if err != nil || sid != "s1" {
		t.Fatalf("auth failed: sid=%q err=%v", sid, err)
	}

	req2 := httptest.NewRequest(http.MethodGet, "/api/apps", nil)
	req2.AddCookie(&http.Cookie{Name: CookieName, Value: "nope"})
	if _, err := Authenticate(st, req2); err == nil {
		t.Fatal("unknown session accepted")
	}
}

func TestCodeIsStableAndAdoptable(t *testing.T) {
	st := newStore(t)
	first, err := Code(st)
	if err != nil || first == "" {
		t.Fatalf("code: %q %v", first, err)
	}
	again, _ := Code(st)
	if again != first {
		t.Fatalf("code rotated on read: %q != %q", again, first)
	}
	if err := AdoptCode(st, "abcd-efgh"); err != nil {
		t.Fatal(err)
	}
	if ok, _ := VerifyCode(st, "ABCD-EFGH"); !ok {
		t.Fatal("adopted code does not verify")
	}
	if got, _ := Code(st); got != "ABCD-EFGH" {
		t.Fatalf("adopted code not returned: %q", got)
	}
	if ok, _ := VerifyCode(st, first); ok {
		t.Fatal("old code still verifies after adopt")
	}
}
