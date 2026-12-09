package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// App holds everything the pages need.
type App struct {
	store  *Store
	addr   string
	mu     sync.Mutex
	logins map[string][]time.Time
}

func (a *App) routes(mux *http.ServeMux) {
	mux.HandleFunc("/healthz", handleHealth)
	mux.HandleFunc("/setup", a.handleSetup)
	mux.HandleFunc("/login", a.handleLogin)
	mux.HandleFunc("/logout", a.post(a.handleLogout))

	mux.HandleFunc("/sites", a.requireAuth(a.handleSites))
	mux.HandleFunc("/sites/add", a.post(a.handleSiteAdd))
	mux.HandleFunc("/sites/check", a.post(a.handleSiteCheck))
	mux.HandleFunc("/sites/delete", a.post(a.handleSiteDelete))

	mux.HandleFunc("/auth", a.requireAuth(a.handleAuthPage))
	mux.HandleFunc("/auth/save", a.post(a.handleAuthSave))
	mux.HandleFunc("/tools", a.requireAuth(a.handleTools))
	mux.HandleFunc("/tools/save", a.post(a.handleToolsSave))
	mux.HandleFunc("/settings", a.requireAuth(a.handleSettings))
	mux.HandleFunc("/settings/save", a.post(a.handleSettingsSave))
	mux.HandleFunc("/settings/password", a.post(a.handlePassword))
	mux.HandleFunc("/logs", a.requireAuth(a.handleLogs))
	mux.HandleFunc("/", a.requireAuth(a.handleDashboard))
}

// post wraps a handler so it only accepts POST (the form token is checked by requireAuth).
func (a *App) post(h http.HandlerFunc) http.HandlerFunc {
	return a.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
		h(w, r)
	})
}

func handleHealth(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	fmt.Fprintf(w, `{"status":"ok","server":"wdt-mcp-server","version":%q}`, version)
}

func back(w http.ResponseWriter, r *http.Request, path, msg string) {
	if msg != "" {
		sep := "?"
		if strings.Contains(path, "?") {
			sep = "&"
		}
		path += sep + "msg=" + url.QueryEscape(msg)
	}
	http.Redirect(w, r, path, http.StatusSeeOther)
}

func latestLogs(logs []LogEntry, n int) []LogEntry {
	if len(logs) > n {
		logs = logs[len(logs)-n:]
	}
	out := make([]LogEntry, 0, len(logs))
	for i := len(logs) - 1; i >= 0; i-- {
		out = append(out, logs[i])
	}
	return out
}

/* ---------- dashboard and logs ---------- */

func (a *App) handleDashboard(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	st := a.store.snapshot()
	healthy, other := 0, 0
	for _, s := range st.Sites {
		if s.LastCheck != nil && s.LastCheck.Overall == "ok" {
			healthy++
		} else {
			other++
		}
	}
	a.render(w, r, "dashboard", "dashboard", map[string]any{
		"SiteCount":    len(st.Sites),
		"SitesOK":      healthy,
		"SitesProblem": other,
		"GoVersion":    runtime.Version(),
		"Uptime":       time.Since(startedAt).Round(time.Second).String(),
		"PublicURL":    st.Settings.PublicURL,
		"Logs":         latestLogs(st.Logs, 8),
	})
}

func (a *App) handleLogs(w http.ResponseWriter, r *http.Request) {
	st := a.store.snapshot()
	a.render(w, r, "logs", "logs", map[string]any{"Logs": latestLogs(st.Logs, 200)})
}

/* ---------- sites ---------- */

func (a *App) handleSites(w http.ResponseWriter, r *http.Request) {
	st := a.store.snapshot()
	var detail *Site
	if id := r.URL.Query().Get("id"); id != "" {
		for i := range st.Sites {
			if st.Sites[i].ID == id {
				detail = &st.Sites[i]
			}
		}
	}
	a.render(w, r, "sites", "sites", map[string]any{"Sites": st.Sites, "Detail": detail})
}

func (a *App) handleSiteAdd(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSpace(r.PostForm.Get("name"))
	raw := strings.TrimRight(strings.TrimSpace(r.PostForm.Get("url")), "/")
	user := strings.TrimSpace(r.PostForm.Get("user"))
	pass := strings.ReplaceAll(strings.TrimSpace(r.PostForm.Get("pass")), " ", "")
	if name == "" || raw == "" || user == "" || pass == "" {
		back(w, r, "/sites", "Please fill in every field.")
		return
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		back(w, r, "/sites", "The site address must start with https:// or http://")
		return
	}
	enc, err := a.store.encrypt(pass)
	if err != nil {
		back(w, r, "/sites", "Could not encrypt the password: "+err.Error())
		return
	}
	site := Site{ID: newID(), Name: name, URL: raw, User: user, PassEnc: enc, Added: time.Now()}
	_ = a.store.update(func(st *State) { st.Sites = append(st.Sites, site) })
	a.store.logf("info", "Added site %s (%s).", name, raw)
	back(w, r, "/sites?id="+url.QueryEscape(site.ID), "Site added. Press Check connection.")
}

func (a *App) handleSiteCheck(w http.ResponseWriter, r *http.Request) {
	id := r.PostForm.Get("id")
	var site Site
	found := false
	for _, s := range a.store.snapshot().Sites {
		if s.ID == id {
			site = s
			found = true
		}
	}
	if !found {
		back(w, r, "/sites", "Site not found.")
		return
	}
	pass, err := a.store.decrypt(site.PassEnc)
	if err != nil {
		back(w, r, "/sites", "Could not read the saved password: "+err.Error())
		return
	}
	res := runChecks(site, pass)
	_ = a.store.update(func(st *State) {
		for i := range st.Sites {
			if st.Sites[i].ID == id {
				c := res
				st.Sites[i].LastCheck = &c
			}
		}
	})
	a.store.logf("info", "Checked %s: %s.", site.Name, res.Overall)
	back(w, r, "/sites?id="+url.QueryEscape(id), "Check finished: "+res.Overall)
}

func (a *App) handleSiteDelete(w http.ResponseWriter, r *http.Request) {
	id := r.PostForm.Get("id")
	name := ""
	_ = a.store.update(func(st *State) {
		kept := make([]Site, 0, len(st.Sites))
		for _, s := range st.Sites {
			if s.ID == id {
				name = s.Name
				continue
			}
			kept = append(kept, s)
		}
		st.Sites = kept
	})
	a.store.logf("info", "Removed site %s.", name)
	back(w, r, "/sites", "Site removed.")
}

/* ---------- connection check ---------- */

func getJSON(client *http.Client, target, user, pass string) (map[string]any, int, error) {
	req, err := http.NewRequest("GET", target, nil)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("User-Agent", "WDT-MCP-Server/"+version)
	req.Header.Set("Accept", "application/json")
	if user != "" {
		req.SetBasicAuth(user, pass)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, resp.StatusCode, err
	}
	var out map[string]any
	if json.Unmarshal(body, &out) != nil {
		return nil, resp.StatusCode, nil
	}
	return out, resp.StatusCode, nil
}

func strList(v any) []string {
	arr, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(arr))
	for _, x := range arr {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func contains(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

// runChecks tests the site step by step: HTTPS, REST API, login, connector plugin and Social Hub.
func runChecks(site Site, password string) Check {
	res := Check{At: time.Now()}
	add := func(label, status, detail string) {
		res.Items = append(res.Items, CheckItem{Label: label, Status: status, Detail: detail})
	}
	client := &http.Client{Timeout: 15 * time.Second}
	base := strings.TrimRight(site.URL, "/")

	if strings.HasPrefix(base, "https://") {
		add("HTTPS", "ok", "The address uses HTTPS.")
	} else {
		add("HTTPS", "warn", "The address does not use HTTPS. Application Passwords normally need HTTPS.")
	}

	root, code, err := getJSON(client, base+"/wp-json/", "", "")
	restOK := false
	switch {
	case err != nil:
		add("WordPress REST API", "fail", "Could not reach the site: "+err.Error())
	case code == 200 && root != nil:
		restOK = true
		name, _ := root["name"].(string)
		add("WordPress REST API", "ok", "Reachable. Site name: "+name)
		spaces := strList(root["namespaces"])
		if contains(spaces, "wp/v2") {
			add("Core REST routes", "ok", "wp/v2 is available.")
		} else {
			add("Core REST routes", "warn", "wp/v2 was not listed.")
		}
	default:
		add("WordPress REST API", "fail", fmt.Sprintf("The site answered with HTTP %d. Turn on pretty permalinks in Settings, Permalinks.", code))
	}

	if !restOK {
		add("Login", "warn", "Skipped because the REST API could not be reached.")
	} else {
		me, code, err := getJSON(client, base+"/wp-json/wp/v2/users/me?context=edit", site.User, password)
		switch {
		case err != nil:
			add("Login", "fail", "The login request failed: "+err.Error())
		case code == 200 && me != nil:
			roles := strList(me["roles"])
			who, _ := me["name"].(string)
			if contains(roles, "administrator") {
				add("Login", "ok", "Signed in as "+who+" (administrator).")
			} else {
				add("Login", "warn", "Signed in as "+who+", but not as an administrator (roles: "+strings.Join(roles, ", ")+"). Some tools will be limited.")
			}
		case code == 401 || code == 403:
			add("Login", "fail", fmt.Sprintf("WordPress rejected the login (HTTP %d). Check the username and Application Password, and that Application Passwords are enabled.", code))
		default:
			add("Login", "fail", fmt.Sprintf("The login check answered with HTTP %d.", code))
		}

		hub, code, err := getJSON(client, base+"/wp-json/wdt-hub/v1/status", site.User, password)
		switch {
		case err != nil:
			add("Connector plugin", "warn", "Could not ask the plugin: "+err.Error())
		case code == 200 && hub != nil:
			pv, _ := hub["plugin_version"].(string)
			add("Connector plugin", "ok", "Installed, version "+pv+".")
			if sh, ok := hub["social_hub"].(map[string]any); ok {
				installed, _ := sh["installed"].(bool)
				readable, _ := sh["readable"].(bool)
				summary, _ := sh["summary"].(string)
				switch {
				case !installed:
					add("Social Hub plugin", "warn", "Not installed on this site.")
				case readable:
					add("Social Hub plugin", "ok", "Installed and readable. "+summary)
				default:
					add("Social Hub plugin", "warn", "Installed but not readable. "+summary)
				}
			}
		case code == 404:
			add("Connector plugin", "warn", "The connector plugin is not installed on this site yet. It is added in the next step.")
		default:
			add("Connector plugin", "warn", fmt.Sprintf("The plugin check answered with HTTP %d.", code))
		}
	}

	res.Overall = "ok"
	for _, it := range res.Items {
		if it.Status == "fail" {
			res.Overall = "fail"
			break
		}
		if it.Status == "warn" {
			res.Overall = "warn"
		}
	}
	return res
}

/* ---------- authentication, tools and settings pages ---------- */

func (a *App) handleAuthPage(w http.ResponseWriter, r *http.Request) {
	st := a.store.snapshot()
	base := strings.TrimRight(st.Settings.PublicURL, "/")
	a.render(w, r, "auth", "auth", map[string]any{
		"GitHub":          st.Settings.GitHub,
		"Google":          st.Settings.Google,
		"GitHubCB":        base + "/oauth/github/callback",
		"GoogleCB":        base + "/oauth/google/callback",
		"HasGitHubSecret": st.Settings.GitHub.SecretEnc != "",
		"HasGoogleSecret": st.Settings.Google.SecretEnc != "",
	})
}

func (a *App) handleAuthSave(w http.ResponseWriter, r *http.Request) {
	prov := r.PostForm.Get("provider")
	if prov != "github" && prov != "google" {
		back(w, r, "/auth", "Unknown provider.")
		return
	}
	id := strings.TrimSpace(r.PostForm.Get("client_id"))
	allowed := strings.TrimSpace(r.PostForm.Get("allowed"))
	secret := strings.TrimSpace(r.PostForm.Get("secret"))
	enc := ""
	if secret != "" {
		e, err := a.store.encrypt(secret)
		if err != nil {
			back(w, r, "/auth", "Could not encrypt the secret: "+err.Error())
			return
		}
		enc = e
	}
	_ = a.store.update(func(st *State) {
		p := &st.Settings.GitHub
		if prov == "google" {
			p = &st.Settings.Google
		}
		p.ClientID = id
		p.Allowed = allowed
		if enc != "" {
			p.SecretEnc = enc
		}
	})
	a.store.logf("info", "Saved the %s sign-in settings.", prov)
	back(w, r, "/auth", "Saved.")
}

func (a *App) handleTools(w http.ResponseWriter, r *http.Request) {
	st := a.store.snapshot()
	a.render(w, r, "tools", "tools", map[string]any{"Perms": st.Settings.Perms})
}

func (a *App) handleToolsSave(w http.ResponseWriter, r *http.Request) {
	ok := map[string]bool{"allow": true, "ask": true, "block": true}
	_ = a.store.update(func(st *State) {
		if st.Settings.Perms == nil {
			st.Settings.Perms = map[string]string{}
		}
		for _, k := range []string{"reads", "writes", "dangerous"} {
			if v := r.PostForm.Get(k); ok[v] {
				st.Settings.Perms[k] = v
			}
		}
	})
	a.store.logf("info", "Tool permissions were changed.")
	back(w, r, "/tools", "Saved.")
}

func (a *App) handleSettings(w http.ResponseWriter, r *http.Request) {
	st := a.store.snapshot()
	a.render(w, r, "settings", "settings", map[string]any{
		"PublicURL": st.Settings.PublicURL,
		"Hours":     st.Settings.SessionHours,
		"DataDir":   a.store.dir,
	})
}

func (a *App) handleSettingsSave(w http.ResponseWriter, r *http.Request) {
	pu := strings.TrimRight(strings.TrimSpace(r.PostForm.Get("public_url")), "/")
	if pu != "" && !strings.HasPrefix(pu, "https://") && !strings.HasPrefix(pu, "http://") {
		back(w, r, "/settings", "The public address must start with https://")
		return
	}
	hours, err := strconv.Atoi(strings.TrimSpace(r.PostForm.Get("hours")))
	if err != nil || hours < 1 || hours > 168 {
		hours = 12
	}
	_ = a.store.update(func(st *State) {
		st.Settings.PublicURL = pu
		st.Settings.SessionHours = hours
	})
	a.store.logf("info", "Settings were saved.")
	back(w, r, "/settings", "Saved.")
}

func (a *App) handlePassword(w http.ResponseWriter, r *http.Request) {
	cur := r.PostForm.Get("current")
	n1 := r.PostForm.Get("new")
	n2 := r.PostForm.Get("new2")
	if !a.checkPassword(cur) {
		back(w, r, "/settings", "The current password is wrong.")
		return
	}
	if len(n1) < 10 || n1 != n2 {
		back(w, r, "/settings", "The new password must match and have at least 10 characters.")
		return
	}
	if err := a.setPassword(n1); err != nil {
		back(w, r, "/settings", "Could not save the password: "+err.Error())
		return
	}
	a.store.logf("info", "The admin password was changed.")
	back(w, r, "/settings", "Password changed.")
}
