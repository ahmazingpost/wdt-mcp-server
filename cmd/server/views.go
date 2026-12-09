package main

import (
	"html/template"
	"log"
	"net/http"
	"time"
)

type navItem struct {
	Key, Path, Label string
}

var navItems = []navItem{
	{"dashboard", "/", "Dashboard"},
	{"sites", "/sites", "Sites"},
	{"auth", "/auth", "Authentication"},
	{"tools", "/tools", "Tools"},
	{"settings", "/settings", "Settings"},
	{"logs", "/logs", "Logs"},
}

var funcs = template.FuncMap{
	"ts": func(t time.Time) string {
		if t.IsZero() {
			return "never"
		}
		return t.Local().Format("2 Jan 15:04")
	},
}

// render draws a page inside the admin layout (menu, log out button).
func (a *App) render(w http.ResponseWriter, r *http.Request, page, active string, data map[string]any) {
	if data == nil {
		data = map[string]any{}
	}
	data["Active"] = active
	data["CSRF"] = a.csrfToken(r)
	data["Version"] = version
	data["Nav"] = navItems
	if _, ok := data["Msg"]; !ok {
		data["Msg"] = r.URL.Query().Get("msg")
	}
	t, err := template.New("page").Funcs(funcs).Parse(layoutHTML + pages[page])
	if err != nil {
		http.Error(w, "template error: "+err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if err := t.ExecuteTemplate(w, "layout", data); err != nil {
		log.Printf("render %s: %v", page, err)
	}
}

// renderPlain draws a page without the menu (login, setup, messages).
func (a *App) renderPlain(w http.ResponseWriter, page string, data map[string]any) {
	if data == nil {
		data = map[string]any{}
	}
	t, err := template.New("page").Funcs(funcs).Parse(plainHTML + pages[page])
	if err != nil {
		http.Error(w, "template error: "+err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if err := t.ExecuteTemplate(w, "plain", data); err != nil {
		log.Printf("render %s: %v", page, err)
	}
}

const css = `*{box-sizing:border-box}body{margin:0;font-family:system-ui,-apple-system,sans-serif;background:#f3f4f6;color:#111827;font-size:15px}
header{background:#111827;color:#fff;padding:12px 16px;display:flex;gap:10px;align-items:center}header form{margin-left:auto}header .sub{color:#9ca3af;font-size:12px}
nav{display:flex;overflow-x:auto;background:#fff;border-bottom:1px solid #e5e7eb}nav a{padding:12px 14px;color:#4b5563;text-decoration:none;white-space:nowrap;border-bottom:3px solid transparent}nav a.on{color:#111827;font-weight:600;border-bottom-color:#2563eb}
main{max-width:980px;margin:0 auto;padding:14px}main.narrow{max-width:420px;margin-top:40px}
h1{font-size:22px;margin:6px 0 12px}h2{font-size:17px;margin:20px 0 8px}h3{margin:0 0 8px;font-size:15px}
.cards{display:grid;grid-template-columns:repeat(auto-fit,minmax(250px,1fr));gap:12px}
.card{background:#fff;border-radius:10px;padding:14px;box-shadow:0 1px 3px rgba(0,0,0,.1);margin-bottom:12px}
.big{font-size:30px;font-weight:700;margin:4px 0}.sub{color:#6b7280;font-size:13px}.err{color:#b91c1c}
.note{background:#dbeafe;border-radius:8px;padding:10px;margin-bottom:12px}
table{width:100%;border-collapse:collapse;background:#fff;border-radius:10px;overflow:hidden}td,th{padding:8px 10px;border-bottom:1px solid #f3f4f6;text-align:left;font-size:14px;vertical-align:top;word-break:break-word}
button,.btn{border:1px solid #d1d5db;background:#fff;border-radius:8px;padding:8px 12px;font-size:14px;cursor:pointer;color:#111827;text-decoration:none;display:inline-block}
button.primary{background:#2563eb;border-color:#2563eb;color:#fff}button.danger{color:#b91c1c;border-color:#fecaca}button.link{background:none;border:0;color:#d1d5db}
form.inline{display:inline-block;margin:2px}form.stack label{display:block;margin:8px 0;font-size:14px}
input,select{display:block;width:100%;font:inherit;padding:8px;border:1px solid #d1d5db;border-radius:8px;margin-top:4px}
.chip{display:inline-block;padding:1px 8px;border-radius:99px;font-size:12px;background:#e5e7eb}.chip.ok{background:#d1fae5}.chip.warn{background:#fef3c7}.chip.fail{background:#fee2e2}
code{background:#f3f4f6;padding:1px 5px;border-radius:4px;word-break:break-all}`

const layoutHTML = `{{define "layout"}}<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><meta name="robots" content="noindex"><title>WDT MCP Server</title>
<style>` + css + `</style></head><body>
<header><b>WDT MCP Server</b> <span class="sub">v{{.Version}}</span>
<form method="post" action="/logout" class="inline"><input type="hidden" name="_csrf" value="{{.CSRF}}"><button class="link">Log out</button></form></header>
<nav>{{range .Nav}}<a href="{{.Path}}" class="{{if eq .Key $.Active}}on{{end}}">{{.Label}}</a>{{end}}</nav>
<main>{{if .Msg}}<div class="note">{{.Msg}}</div>{{end}}{{template "content" .}}</main>
</body></html>{{end}}`

const plainHTML = `{{define "plain"}}<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><meta name="robots" content="noindex"><title>WDT MCP Server</title>
<style>` + css + `</style></head><body><main class="narrow"><h2>WDT MCP Server</h2>{{template "content" .}}</main></body></html>{{end}}`

var pages = map[string]string{
	"dashboard": `{{define "content"}}
<h1>Dashboard</h1>
<div class="cards">
<div class="card"><h3>Sites</h3><p class="big">{{.SiteCount}}</p><p>{{.SitesOK}} healthy, {{.SitesProblem}} not checked or need attention</p><p><a class="btn" href="/sites">Manage sites</a></p></div>
<div class="card"><h3>Server</h3><p>Version {{.Version}} &middot; {{.GoVersion}}</p><p>Running for {{.Uptime}}</p><p>Public address: {{if .PublicURL}}{{.PublicURL}}{{else}}not set yet (Settings){{end}}</p></div>
<div class="card"><h3>Claude connector</h3><p><span class="chip warn">not active yet</span></p><p class="sub">The MCP endpoint and the GitHub or Google sign-in are added in the next step.</p></div>
</div>
<h2>Recent activity</h2>
<table><thead><tr><th>Time</th><th>Level</th><th>Message</th></tr></thead><tbody>
{{range .Logs}}<tr><td>{{ts .At}}</td><td>{{.Level}}</td><td>{{.Msg}}</td></tr>{{else}}<tr><td colspan="3">Nothing yet.</td></tr>{{end}}
</tbody></table>
{{end}}`,

	"sites": `{{define "content"}}
<h1>Sites</h1>
<table><thead><tr><th>Name</th><th>Address</th><th>Login</th><th>Last check</th><th></th></tr></thead><tbody>
{{range .Sites}}<tr>
<td>{{.Name}}</td><td>{{.URL}}</td><td>{{.User}}</td>
<td>{{if .LastCheck}}<span class="chip {{.LastCheck.Overall}}">{{.LastCheck.Overall}}</span> {{ts .LastCheck.At}}{{else}}not checked{{end}}</td>
<td><form method="post" action="/sites/check" class="inline"><input type="hidden" name="_csrf" value="{{$.CSRF}}"><input type="hidden" name="id" value="{{.ID}}"><button>Check connection</button></form>
<form method="post" action="/sites/delete" class="inline" onsubmit="return confirm('Remove this site?')"><input type="hidden" name="_csrf" value="{{$.CSRF}}"><input type="hidden" name="id" value="{{.ID}}"><button class="danger">Remove</button></form></td>
</tr>{{else}}<tr><td colspan="5">No sites yet. Add one below.</td></tr>{{end}}
</tbody></table>
{{if .Detail}}{{if .Detail.LastCheck}}<h2>Last check: {{.Detail.Name}}</h2>
<table><thead><tr><th>Check</th><th>Result</th><th>Details</th></tr></thead><tbody>
{{range .Detail.LastCheck.Items}}<tr><td>{{.Label}}</td><td><span class="chip {{.Status}}">{{.Status}}</span></td><td>{{.Detail}}</td></tr>{{end}}
</tbody></table>{{end}}{{end}}
<h2>Add a site</h2>
<form method="post" action="/sites/add" class="stack card">
<input type="hidden" name="_csrf" value="{{.CSRF}}">
<label>Name<input name="name" placeholder="My site" required></label>
<label>Site address<input name="url" placeholder="https://example.com" required></label>
<label>WordPress username<input name="user" required></label>
<label>Application Password<input type="password" name="pass" autocomplete="off" required></label>
<p class="sub">Create it in WordPress under Users, Profile, Application Passwords. The connector plugin will do this for you in a later step.</p>
<button class="primary">Add site</button>
</form>
{{end}}`,

	"auth": `{{define "content"}}
<h1>Authentication</h1>
<p class="sub">How Claude signs in to this server. These settings are saved now and become active when the MCP endpoint is added. Only the account you enter here can connect Claude.</p>
<div class="cards">
<div class="card"><h3>GitHub</h3>
<form method="post" action="/auth/save" class="stack"><input type="hidden" name="_csrf" value="{{.CSRF}}"><input type="hidden" name="provider" value="github">
<label>Client ID<input name="client_id" value="{{.GitHub.ClientID}}" autocomplete="off"></label>
<label>Client secret<input type="password" name="secret" autocomplete="new-password" placeholder="{{if .HasGitHubSecret}}Saved (leave blank to keep){{end}}"></label>
<label>Allowed GitHub username<input name="allowed" value="{{.GitHub.Allowed}}"></label>
<p class="sub">Callback address to register on GitHub:<br><code>{{.GitHubCB}}</code></p>
<button class="primary">Save GitHub</button></form></div>
<div class="card"><h3>Google</h3>
<form method="post" action="/auth/save" class="stack"><input type="hidden" name="_csrf" value="{{.CSRF}}"><input type="hidden" name="provider" value="google">
<label>Client ID<input name="client_id" value="{{.Google.ClientID}}" autocomplete="off"></label>
<label>Client secret<input type="password" name="secret" autocomplete="new-password" placeholder="{{if .HasGoogleSecret}}Saved (leave blank to keep){{end}}"></label>
<label>Allowed Google address<input name="allowed" value="{{.Google.Allowed}}"></label>
<p class="sub">Redirect address to register on Google:<br><code>{{.GoogleCB}}</code></p>
<button class="primary">Save Google</button></form></div>
</div>
{{end}}`,

	"tools": `{{define "content"}}
<h1>Tools</h1>
<p class="sub">The tool groups planned for Claude. The permission you choose is saved now and enforced once the MCP endpoint is added.</p>
<form method="post" action="/tools/save" class="card stack"><input type="hidden" name="_csrf" value="{{.CSRF}}">
<label>Reads (look at posts, images, health and logs)<select name="reads"><option value="allow" {{if eq (index .Perms "reads") "allow"}}selected{{end}}>Allow</option><option value="ask" {{if eq (index .Perms "reads") "ask"}}selected{{end}}>Ask me first</option><option value="block" {{if eq (index .Perms "reads") "block"}}selected{{end}}>Block</option></select></label>
<label>Writes (create and edit posts, settings, brands, hashtags)<select name="writes"><option value="allow" {{if eq (index .Perms "writes") "allow"}}selected{{end}}>Allow</option><option value="ask" {{if eq (index .Perms "writes") "ask"}}selected{{end}}>Ask me first</option><option value="block" {{if eq (index .Perms "writes") "block"}}selected{{end}}>Block</option></select></label>
<label>Dangerous (publish, approve, delete, change plugins)<select name="dangerous"><option value="allow" {{if eq (index .Perms "dangerous") "allow"}}selected{{end}}>Allow</option><option value="ask" {{if eq (index .Perms "dangerous") "ask"}}selected{{end}}>Ask me first</option><option value="block" {{if eq (index .Perms "dangerous") "block"}}selected{{end}}>Block</option></select></label>
<button class="primary">Save permissions</button></form>
<div class="cards">
<div class="card"><h3>Reads</h3><p class="sub">get_overview, list_images, view_image, plan_slots, list_posts, get_post, get_activity_log, get_health, site_health, list_sites</p></div>
<div class="card"><h3>Writes</h3><p class="sub">create_posts, update_post, reschedule_post, autofill_queue, update_settings, manage_brands, manage_hashtag_sets, manage_approval_links</p></div>
<div class="card"><h3>Dangerous</h3><p class="sub">approve_posts, post_now, retry_post, delete_post, image_action, folder_action, run_poster</p></div>
</div>
{{end}}`,

	"settings": `{{define "content"}}
<h1>Settings</h1>
<form method="post" action="/settings/save" class="card stack"><input type="hidden" name="_csrf" value="{{.CSRF}}">
<label>Public address of this server<input name="public_url" value="{{.PublicURL}}" placeholder="https://your-server.example.com"></label>
<label>Admin session length (hours)<input name="hours" value="{{.Hours}}"></label>
<button class="primary">Save</button></form>
<form method="post" action="/settings/password" class="card stack"><input type="hidden" name="_csrf" value="{{.CSRF}}"><h3>Change admin password</h3>
<label>Current password<input type="password" name="current" autocomplete="current-password"></label>
<label>New password (at least 10 characters)<input type="password" name="new" autocomplete="new-password"></label>
<label>New password again<input type="password" name="new2" autocomplete="new-password"></label>
<button class="primary">Change password</button></form>
<div class="card"><h3>About</h3><p>Data folder: <code>{{.DataDir}}</code></p><p class="sub">Back up this folder to keep your sites and settings. The file secret.key decrypts the saved passwords.</p></div>
{{end}}`,

	"logs": `{{define "content"}}
<h1>Logs</h1>
<table><thead><tr><th>Time</th><th>Level</th><th>Message</th></tr></thead><tbody>
{{range .Logs}}<tr><td>{{ts .At}}</td><td>{{.Level}}</td><td>{{.Msg}}</td></tr>{{else}}<tr><td colspan="3">Nothing yet.</td></tr>{{end}}
</tbody></table>
{{end}}`,

	"login": `{{define "content"}}
<h1>Sign in</h1>
{{if .Error}}<p class="err">{{.Error}}</p>{{end}}
<form method="post" action="/login" class="stack card"><label>Password<input type="password" name="password" autofocus autocomplete="current-password"></label><button class="primary">Sign in</button></form>
{{end}}`,

	"setup": `{{define "content"}}
<h1>Create the admin password</h1>
<p class="sub">First-time setup. This password protects the whole server.</p>
{{if .Error}}<p class="err">{{.Error}}</p>{{end}}
<form method="post" action="/setup" class="stack card"><label>Password (at least 10 characters)<input type="password" name="password" autofocus autocomplete="new-password"></label><label>Password again<input type="password" name="password2" autocomplete="new-password"></label><button class="primary">Create password</button></form>
{{end}}`,

	"message": `{{define "content"}}<h1>{{.Title}}</h1><p>{{.Text}}</p>{{end}}`,
}
