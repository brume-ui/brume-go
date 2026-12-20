package brume

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/brume-ui/brume-go/auth"
	"github.com/brume-ui/brume-go/source"
	"github.com/brume-ui/brume-go/source/sqlsource"
	"github.com/brume-ui/brume-go/upload"
)

// ProfileConfig binds one administration path to a dedicated SQL database.
// Set Config.Prefix, Secret and authentication. Profiles sets the authorizer,
// session name, draft store, temporary uploads and private file storage.
type ProfileConfig struct {
	Name    string
	DB      *sql.DB
	Dialect sqlsource.Dialect
	Owners  []string
	Config  Config
}

// Profile is one isolated Admin and its management policy. The caller owns DB.
type Profile struct {
	Admin      *Admin
	Management *Management
	name       string
	db         *sql.DB
	dialect    sqlsource.Dialect
	files      http.Handler
}

func (p *Profile) Name() string { return p.name }
func (p *Profile) Source(table string, opts ...sqlsource.Option) *sqlsource.Source {
	return sqlsource.New(p.db, p.dialect, table, opts...)
}

// CacheKey namespaces host cache entries, including entries in shared caches.
func (p *Profile) CacheKey(key string) string { return "brume:" + p.name + ":" + key }

type profileContextKey struct{}

// ProfileFrom returns the profile chosen by the server for the request.
func ProfileFrom(ctx context.Context) (*Profile, bool) {
	p, ok := ctx.Value(profileContextKey{}).(*Profile)
	return p, ok
}

type Profiles struct{ profiles map[string]*Profile }

func (ps *Profiles) Lookup(name string) (*Profile, bool) { p, ok := ps.profiles[name]; return p, ok }

var profileName = regexp.MustCompile("^[a-z][a-z0-9_-]{0,47}$")
var profilePath = regexp.MustCompile("^(/[a-zA-Z0-9_-]+)+$")

// NewProfiles prepares a single-host handler with disjoint path prefixes.
// The private directory must be absolute, trusted and outside the web root.
func NewProfiles(ctx context.Context, dir string, configs ...ProfileConfig) (*Profiles, error) {
	if !filepath.IsAbs(dir) || len(configs) == 0 {
		return nil, errors.New("brume: profiles require an absolute private directory and at least one profile")
	}
	for i, c := range configs {
		cfg := c.Config
		if !profileName.MatchString(c.Name) || !profilePath.MatchString(cfg.Prefix) || len(cfg.Prefix) > 255 || len(cfg.Secret) < 32 || c.DB == nil || len(c.Owners) == 0 {
			return nil, fmt.Errorf("brume: invalid profile %q", c.Name)
		}
		for _, owner := range c.Owners {
			if strings.TrimSpace(owner) == "" {
				return nil, errors.New("brume: empty profile owner")
			}
		}
		if _, err := NewSQLManagementStore(c.DB, c.Dialect); err != nil {
			return nil, err
		}
		if _, err := New(cfg); err != nil {
			return nil, fmt.Errorf("brume: profile %s: %w", c.Name, err)
		}
		if cfg.Storage != nil || cfg.UploadTemp != "" || cfg.DraftStore != nil || cfg.DraftDir != "" || cfg.SessionCookieName != "" || cfg.Authorizer != nil {
			return nil, fmt.Errorf("brume: profile %q owns its storage, session name and authorization", c.Name)
		}
		for _, other := range configs[:i] {
			a, b := cfg.Prefix+"/", other.Config.Prefix+"/"
			if c.Name == other.Name || c.DB == other.DB || strings.HasPrefix(a, b) || strings.HasPrefix(b, a) || string(cfg.Secret) == string(other.Config.Secret) {
				return nil, errors.New("brume: profiles require distinct names, databases, secrets and non-overlapping paths")
			}
		}
	}
	ps := &Profiles{profiles: make(map[string]*Profile)}
	for _, c := range configs {
		p, err := buildProfile(ctx, dir, c)
		if err != nil {
			return nil, fmt.Errorf("brume: profile %s: %w", c.Name, err)
		}
		ps.profiles[c.Name] = p
	}
	return ps, nil
}

const profileFiles = "/_brume/files/"

func buildProfile(ctx context.Context, dir string, c ProfileConfig) (*Profile, error) {
	store, err := NewSQLManagementStore(c.DB, c.Dialect)
	if err != nil {
		return nil, err
	}
	base := filepath.Join(dir, c.Name)
	files := filepath.Join(base, "files")
	cfg := c.Config
	cfg.Secret = append([]byte(nil), cfg.Secret...)
	cfg.SessionCookieName = "brume_" + c.Name + "_session"
	cfg.UploadTemp = filepath.Join(base, "upload-temp")
	cfg.Storage = upload.Local{Dir: files, BaseURL: cfg.Prefix + strings.TrimSuffix(profileFiles, "/")}
	drafts := SQLDraftStore{DB: c.DB, Dialect: c.Dialect}
	cfg.DraftStore = drafts
	for _, path := range []string{base, files, cfg.UploadTemp} {
		if err := os.MkdirAll(path, 0700); err != nil {
			return nil, err
		}
		info, err := os.Lstat(path)
		if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			return nil, errors.New("profile storage must be a private directory")
		}
	}
	// An independent *sql.DB does not imply an independent database. Keep one
	// durable binding in the database and verify it again at each startup.
	if _, err := c.DB.ExecContext(ctx, "CREATE TABLE IF NOT EXISTS brume_profile (id INTEGER PRIMARY KEY, name VARCHAR(48) NOT NULL, prefix VARCHAR(255) NOT NULL)"); err != nil {
		return nil, err
	}
	stmt := "INSERT INTO brume_profile(id,name,prefix) VALUES(1,?,?)"
	if c.Dialect == sqlsource.MySQL {
		stmt += " ON DUPLICATE KEY UPDATE id=id"
	} else {
		stmt += " ON CONFLICT(id) DO NOTHING"
	}
	if _, err := c.DB.ExecContext(ctx, c.Dialect.Bind(stmt), c.Name, cfg.Prefix); err != nil {
		return nil, err
	}
	var name, prefix string
	if err := c.DB.QueryRowContext(ctx, "SELECT name,prefix FROM brume_profile WHERE id=1").Scan(&name, &prefix); err != nil {
		return nil, err
	}
	if name != c.Name || prefix != cfg.Prefix {
		return nil, errors.New("database bound to a different profile")
	}
	m, err := NewManagementWithStore(ctx, store, c.Owners...)
	if err != nil {
		return nil, err
	}
	if err := drafts.Migrate(ctx); err != nil {
		return nil, err
	}
	cfg.Authorizer = m
	a, err := New(cfg)
	if err != nil {
		return nil, err
	}
	p := &Profile{Admin: a, Management: m, name: c.Name, db: c.DB, dialect: c.Dialect}
	a.profile = p
	if err := m.Register(a); err != nil {
		return nil, err
	}
	p.files = a.RequireUser(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFrom(r.Context())
		if !m.Can(r.Context(), u, "profile_files", "view") {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		path := strings.TrimPrefix(r.URL.Path, a.prefix+profileFiles)
		if !upload.SafePath(path) {
			http.NotFound(w, r)
			return
		}
		f, err := os.OpenInRoot(files, path)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil || !info.Mode().IsRegular() {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		http.ServeContent(w, r, info.Name(), info.ModTime(), f)
	}))
	return p, nil
}

func (ps *Profiles) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	for _, p := range ps.profiles {
		if _, ok := p.Admin.within(r.URL.Path); ok {
			p.Admin.ServeHTTP(w, r)
			return
		}
	}
	http.NotFound(w, r)
}

func (p *Profile) accepts(src source.DataSource) bool {
	if wrapped, ok := src.(*managedSource); ok {
		src = wrapped.ManagementSource
	}
	bound, ok := src.(interface {
		UsesDatabase(*sql.DB, sqlsource.Dialect) bool
	})
	return ok && bound.UsesDatabase(p.db, p.dialect)
}

func (a *Admin) resourceSource(r *http.Request, rt *route) source.DataSource {
	src := rt.res.res.Source(r)
	if a.profile != nil && !a.profile.accepts(src) {
		return nil
	}
	return src
}
