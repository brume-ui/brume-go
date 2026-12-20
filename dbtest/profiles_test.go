package dbtest

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"image"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/brume-ui/brume-go"
	"github.com/brume-ui/brume-go/auth"
	"github.com/brume-ui/brume-go/form"
	"github.com/brume-ui/brume-go/grid"
	"github.com/brume-ui/brume-go/source"
	"github.com/brume-ui/brume-go/source/sqlsource"
)

type profileLogin string

func (l profileLogin) Attempt(ctx context.Context, login, password string) (auth.User, error) {
	if login != "user@example.org" || password != string(l) {
		return nil, auth.ErrInvalidCredentials
	}
	return l.Find(ctx, "1")
}
func (l profileLogin) Find(ctx context.Context, id string) (auth.User, error) {
	p, ok := brume.ProfileFrom(ctx)
	if !ok || p.Name() != string(l) || id != "1" {
		return nil, auth.ErrUserNotFound
	}
	return parityUser{}, nil
}

type profileItems struct{ src source.DataSource }

func (p profileItems) Source(*http.Request) source.DataSource { return p.src }
func (profileItems) Grid(_ *http.Request, g *grid.Grid) error {
	g.ID("shared").Column("name", "Name")
	return nil
}
func (profileItems) Form(_ *http.Request, f *form.Form) error {
	f.Steps()
	f.Section("Details", func(f *form.Form) { f.Text("name", "Name").Required() })
	f.Section("Photo", func(f *form.Form) { f.Image("cover", "Cover") })
	return nil
}

type profileBrowser struct {
	http.Handler
	http.CookieJar
}

const profileHost = "https://shop.example.org"

func (b profileBrowser) send(t *testing.T, method, path, content, body string, status int) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, profileHost+path, strings.NewReader(body))
	r.Header.Set("Content-Type", content)
	r.Header.Set("Accept", "application/json")
	if strings.HasSuffix(path, "/login") || strings.HasSuffix(path, "/items") {
		r.Header.Set("X-Inertia", "true")
	} else {
		r.Header.Set("X-Brume-Form", "1")
	}
	for _, c := range b.Cookies(r.URL) {
		r.AddCookie(c)
		if c.Name == "XSRF-TOKEN" {
			r.Header.Set("X-XSRF-TOKEN", c.Value)
		}
	}
	w := httptest.NewRecorder()
	b.ServeHTTP(w, r)
	b.SetCookies(r.URL, w.Result().Cookies())
	if w.Code != status {
		t.Fatalf("%s %s got %d want %d %.500s", method, path, w.Code, status, w.Body.String())
	}
	return w
}
func (b profileBrowser) json(t *testing.T, method, path, body string, status int) string {
	t.Helper()
	return b.send(t, method, path, "application/json", body, status).Body.String()
}
func profileDB(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	db.SetMaxOpenConns(1)
	return db
}
func TestProfiles(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	var configs []brume.ProfileConfig
	for _, name := range []string{"east", "west"} {
		db := profileDB(t, filepath.Join(dir, name+".db"))
		if _, err := db.Exec("CREATE TABLE items(id INTEGER PRIMARY KEY, name TEXT, cover TEXT);INSERT INTO items(id,name) VALUES(1,'original')"); err != nil {
			t.Fatal(err)
		}
		configs = append(configs, brume.ProfileConfig{Name: name, DB: db, Dialect: sqlsource.SQLite, Owners: []string{"1"}, Config: brume.Config{Prefix: "/ops/" + name, Auth: profileLogin(name), Secret: []byte(strings.Repeat(name, 8)), SecureCookies: true}})
	}
	ps, err := brume.NewProfiles(ctx, dir, configs...)
	if err != nil {
		t.Fatal(err)
	}
	jar, _ := cookiejar.New(nil)
	browser := profileBrowser{ps, jar}
	var tokens, previews [2]string
	var photos [2][]byte
	cache := map[string]string{}
	for i, c := range configs {
		p, _ := ps.Lookup(c.Name)
		p.Admin.Resource("/items", "Items", profileItems{p.Source("items")}, brume.PermissionKey("items"))
		cache[p.CacheKey("items:1")] = c.Name
		if _, err := c.DB.Exec("INSERT INTO brume_settings(name,value) VALUES('shop',?)", c.Name); err != nil {
			t.Fatal(err)
		}
		prefix := c.Config.Prefix
		browser.json(t, "GET", prefix+"/login", "", 200)
		browser.json(t, "POST", prefix+"/login", `{"username":"user@example.org","password":"`+c.Name+`"}`, 303)
		path := prefix + "/items/1"
		browser.json(t, "PUT", path+"/_brume/draft", `{"step":"section-1","values":{"name":"draft-`+c.Name+`"}}`, 200)
		var photo, body bytes.Buffer
		img := image.NewGray(image.Rect(0, 0, 1, 1))
		img.Pix[0] = byte(i * 255)
		if err := png.Encode(&photo, img); err != nil {
			t.Fatal(err)
		}
		photos[i] = photo.Bytes()
		writer := multipart.NewWriter(&body)
		writer.WriteField("field", "cover")
		file, err := writer.CreateFormFile("file", "cover.png")
		if err != nil {
			t.Fatal(err)
		}
		file.Write(photos[i])
		writer.Close()
		up := browser.send(t, "POST", path+"/_brume/upload", writer.FormDataContentType(), body.String(), 200)
		var metadata struct{ Token, PreviewURL string }
		if err := json.Unmarshal(up.Body.Bytes(), &metadata); err != nil || metadata.Token == "" || metadata.PreviewURL == "" {
			t.Fatal(up.Body.String())
		}
		tokens[i], previews[i] = metadata.Token, metadata.PreviewURL
	}
	for i, c := range configs {
		other := configs[1-i]
		prefix := c.Config.Prefix
		p, _ := ps.Lookup(c.Name)
		if v, err := p.Management.Setting(ctx, "shop"); err != nil || v != c.Name || cache[p.CacheKey("items:1")] != c.Name {
			t.Fatalf("settings or cache %s %v", v, err)
		}
		browser.json(t, "GET", prefix+"/manage/settings/1/edit", "", 200)
		if grid := browser.json(t, "GET", prefix+"/items", "", 200); !strings.Contains(grid, c.Name+":shared") {
			t.Fatalf("grid %.1000s", grid)
		}
		if page := browser.json(t, "GET", prefix+"/items/1/edit", "", 200); !strings.Contains(page, "draft-"+c.Name) || !strings.Contains(page, "brume."+c.Name+".items") {
			t.Fatalf("draft %.1500s", page)
		}
		browser.json(t, "GET", strings.Replace(previews[1-i], other.Config.Prefix, prefix, 1), "", 404)
		browser.json(t, "PUT", prefix+"/items/1", `{"values":{"name":"foreign","cover":{"token":"`+tokens[1-i]+`"}}}`, 422)
	}
	t.Run("parallel", func(t *testing.T) {
		for i, c := range configs {
			t.Run(c.Name, func(t *testing.T) {
				t.Parallel()
				prefix := c.Config.Prefix
				path := prefix + "/items/1"
				browser.json(t, "PUT", path, `{"values":{"name":"saved-`+c.Name+`","cover":{"token":"`+tokens[i]+`"}}}`, 200)
				page := browser.json(t, "GET", path+"/edit", "", 200)
				var result struct {
					Page struct {
						Values struct {
							Name  string
							Cover struct{ URL string }
						}
					}
				}
				if err := json.Unmarshal([]byte(page), &result); err != nil || result.Page.Values.Name != "saved-"+c.Name || strings.Contains(page, "draft-"+c.Name) {
					t.Fatalf("readback %v %.1500s", err, page)
				}
				link := result.Page.Values.Cover.URL
				if !strings.HasPrefix(link, prefix+"/_brume/files/") {
					t.Fatalf("file %.1500s", page)
				}
				w := browser.send(t, "GET", link, "", "", 200)
				if w.Header().Get("Cache-Control") != "private, no-store" || !bytes.Equal(w.Body.Bytes(), photos[i]) {
					t.Fatal("private file headers or body")
				}
				browser.json(t, "GET", strings.Replace(link, prefix, configs[1-i].Config.Prefix, 1), "", 404)
			})
		}
	})
	a, b := configs[0], configs[1]
	from, _ := url.Parse(profileHost + a.Config.Prefix + "/items")
	to, _ := url.Parse(profileHost + b.Config.Prefix + "/items")
	wrongCSRF, _ := cookiejar.New(nil)
	wrongCSRF.SetCookies(to, jar.Cookies(to))
	for _, c := range jar.Cookies(from) {
		if c.Name == "XSRF-TOKEN" {
			wrongCSRF.SetCookies(to, []*http.Cookie{c})
		}
		if c.Name == "brume_west_session" {
			t.Fatal("wrong cookie path")
		}
	}
	profileBrowser{ps, wrongCSRF}.json(t, "PUT", b.Config.Prefix+"/items/1", `{"values":{"name":"bad"}}`, 419)
	forged, _ := cookiejar.New(nil)
	copied := false
	for _, c := range jar.Cookies(from) {
		if c.Name == "brume_east_session" {
			c.Name = "brume_west_session"
			copied = true
		}
		forged.SetCookies(to, []*http.Cookie{c})
	}
	if !copied {
		t.Fatal("missing east cookie")
	}
	profileBrowser{ps, forged}.json(t, "GET", b.Config.Prefix+"/items/1/edit", "", 401)
	east, _ := ps.Lookup("east")
	west, _ := ps.Lookup("west")
	east.Admin.Resource("/foreign", "Foreign", profileItems{west.Source("items")}, brume.PermissionKey("items"))
	browser.json(t, "GET", a.Config.Prefix+"/foreign/1/edit", "", 500)
	if _, err := brume.NewProfiles(ctx, dir, configs...); err != nil {
		t.Fatal(err)
	}
	alias := profileDB(t, filepath.Join(dir, "east.db"))
	for name, change := range map[string]func(*brume.ProfileConfig){
		"alias":     func(c *brume.ProfileConfig) { c.DB = alias },
		"same pool": func(c *brume.ProfileConfig) { c.DB = a.DB },
		"nested":    func(c *brume.ProfileConfig) { c.Config.Prefix = a.Config.Prefix + "/nested" },
		"name":      func(c *brume.ProfileConfig) { c.Name = "../east" },
		"secret":    func(c *brume.ProfileConfig) { c.Config.Secret = a.Config.Secret },
		"rebind":    func(c *brume.ProfileConfig) { c.Config.Prefix = "/ops/new" },
		"auth":      func(c *brume.ProfileConfig) { c.Config.Auth = nil },
	} {
		c := b
		change(&c)
		if _, err := brume.NewProfiles(ctx, dir, a, c); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}
