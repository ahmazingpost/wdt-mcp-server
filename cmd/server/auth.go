package main

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const pbkdfIter = 100000

// pbkdf2SHA256 is the standard PBKDF2 key derivation using HMAC-SHA256.
func pbkdf2SHA256(password, salt []byte, iter, keyLen int) []byte {
	prf := hmac.New(sha256.New, password)
	hashLen := prf.Size()
	numBlocks := (keyLen + hashLen - 1) / hashLen
	var buf [4]byte
	dk := make([]byte, 0, numBlocks*hashLen)
	u := make([]byte, hashLen)
	for block := 1; block <= numBlocks; block++ {
		prf.Reset()
		prf.Write(salt)
		buf[0] = byte(block >> 24)
		buf[1] = byte(block >> 16)
		buf[2] = byte(block >> 8)
		buf[3] = byte(block)
		prf.Write(buf[:4])
		dk = prf.Sum(dk)
		t := dk[len(dk)-hashLen:]
		copy(u, t)
		for n := 2; n <= iter; n++ {
			prf.Reset()
			prf.Write(u)
			u = u[:0]
			u = prf.Sum(u)
			for x := range u {
				t[x] ^= u[x]
			}
		}
	}
	return dk[:keyLen]
}

func hashPassword(pw string, salt []byte) string {
	return base64.RawURLEncoding.EncodeToString(pbkdf2SHA256([]byte(pw), salt, pbkdfIter, 32))
}

func (a *App) setPassword(pw string) error {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return err
	}
	h := hashPassword(pw, salt)
	return a.store.update(func(st *State) {
		st.AdminSalt = base64.RawURLEncoding.EncodeToString(salt)
		st.AdminHash = h
	})
}

func (a *App) checkPassword(pw string) bool {
	st := a.store.snapshot()
	if st.AdminHash == "" {
		return false
	}
	salt, err := base64.RawURLEncoding.DecodeString(st.AdminSalt)
	if err != nil {
		return false
	}
	got := hashPassword(pw, salt)
	return subtle.ConstantTimeCompare([]byte(got), []byte(st.AdminHash)) == 1
}

func (a *App) sign(msg string) string {
	st := a.store.snapshot()
	key, _ := base64.RawURLEncoding.DecodeString(st.SessionKey)
	m := hmac.New(sha256.New, key)
	m.Write([]byte(msg))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

func (a *App) sessionHours() int {
	h := a.store.snapshot().Settings.SessionHours
	if h <= 0 {
		h = 12
	}
	return h
}

func (a *App) newSessionValue() string {
	exp := strconv.FormatInt(time.Now().Add(time.Duration(a.sessionHours())*time.Hour).Unix(), 10)
	return exp + "." + a.sign("s|"+exp)
}

func (a *App) validSession(v string) bool {
	parts := strings.SplitN(v, ".", 2)
	if len(parts) != 2 {
		return false
	}
	exp, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || time.Now().Unix() > exp {
		return false
	}
	return hmac.Equal([]byte(parts[1]), []byte(a.sign("s|"+parts[0])))
}

func sessionValue(r *http.Request) string {
	c, err := r.Cookie("wdt_sid")
	if err != nil {
		return ""
	}
	return c.Value
}

func (a *App) csrfToken(r *http.Request) string {
	return a.sign("c|" + sessionValue(r))
}

func (a *App) setSession(w http.ResponseWriter, r *http.Request) {
	secure := r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https"
	http.SetCookie(w, &http.Cookie{
		Name:     "wdt_sid",
		Value:    a.newSessionValue(),
		Path:     "/",
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   a.sessionHours() * 3600,
	})
}

// requireAuth sends visitors to setup or login and checks the form token on every POST.
func (a *App) requireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		st := a.store.snapshot()
		if st.AdminHash == "" {
			http.Redirect(w, r, "/setup", http.StatusSeeOther)
			return
		}
		if !a.validSession(sessionValue(r)) {
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		if r.Method == http.MethodPost {
			if err := r.ParseForm(); err != nil {
				http.Error(w, "Bad request.", http.StatusBadRequest)
				return
			}
			if !hmac.Equal([]byte(r.PostForm.Get("_csrf")), []byte(a.csrfToken(r))) {
				http.Error(w, "The form expired. Go back, reload the page and try again.", http.StatusForbidden)
				return
			}
		}
		next(w, r)
	}
}

func clientIP(r *http.Request) string {
	if v := r.Header.Get("CF-Connecting-IP"); v != "" {
		return v
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// isLocalDirect is true only when the request came straight from this phone, not through the tunnel.
func isLocalDirect(r *http.Request) bool {
	if r.Header.Get("CF-Connecting-IP") != "" || r.Header.Get("X-Forwarded-For") != "" {
		return false
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func (a *App) tooManyLogins(ip string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	cut := time.Now().Add(-10 * time.Minute)
	kept := make([]time.Time, 0, len(a.logins[ip]))
	for _, t := range a.logins[ip] {
		if t.After(cut) {
			kept = append(kept, t)
		}
	}
	a.logins[ip] = kept
	return len(kept) >= 10
}

func (a *App) noteLoginFail(ip string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.logins[ip] = append(a.logins[ip], time.Now())
}

func (a *App) handleSetup(w http.ResponseWriter, r *http.Request) {
	if a.store.snapshot().AdminHash != "" {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	if !isLocalDirect(r) {
		a.renderPlain(w, "message", map[string]any{
			"Title": "First-time setup",
			"Text":  "Open this page on the phone itself at http://" + a.addr + " to create the admin password. It is not allowed through the public address.",
		})
		return
	}
	if r.Method == http.MethodPost {
		_ = r.ParseForm()
		pw := r.PostForm.Get("password")
		if len(pw) < 10 {
			a.renderPlain(w, "setup", map[string]any{"Error": "Use at least 10 characters."})
			return
		}
		if pw != r.PostForm.Get("password2") {
			a.renderPlain(w, "setup", map[string]any{"Error": "The two passwords do not match."})
			return
		}
		if err := a.setPassword(pw); err != nil {
			a.renderPlain(w, "setup", map[string]any{"Error": "Could not save the password: " + err.Error()})
			return
		}
		a.store.logf("info", "The admin password was created.")
		a.setSession(w, r)
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	a.renderPlain(w, "setup", map[string]any{})
}

func (a *App) handleLogin(w http.ResponseWriter, r *http.Request) {
	if a.store.snapshot().AdminHash == "" {
		http.Redirect(w, r, "/setup", http.StatusSeeOther)
		return
	}
	if r.Method == http.MethodPost {
		ip := clientIP(r)
		if a.tooManyLogins(ip) {
			a.renderPlain(w, "login", map[string]any{"Error": "Too many attempts. Wait ten minutes and try again."})
			return
		}
		_ = r.ParseForm()
		if a.checkPassword(r.PostForm.Get("password")) {
			a.setSession(w, r)
			a.store.logf("info", "The admin signed in from %s.", ip)
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
		a.noteLoginFail(ip)
		a.store.logf("warn", "A failed admin sign-in from %s.", ip)
		a.renderPlain(w, "login", map[string]any{"Error": "Wrong password."})
		return
	}
	a.renderPlain(w, "login", map[string]any{})
}

func (a *App) handleLogout(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{Name: "wdt_sid", Value: "", Path: "/", MaxAge: -1})
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}
