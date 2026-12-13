// Command brume-demo serves a small Brume admin on chi with SQLite-backed
// accounts: admin / admin-password, and the disabled blocked / blocked-password.
//
//	go run . -demo                       # fixed demo secret, fresh database
//	BRUME_SECRET=... go run . -db app.db # your own secret and database file
//
// Uploaded 商品 and 欄位示範 images and files are stored in an uploads directory next to the
// database and served at /uploads/.
package main

import (
	"context"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	brume "github.com/brume-ui/brume-go"
	"github.com/brume-ui/brume-go/upload"
	"github.com/go-chi/chi/v5"
	_ "modernc.org/sqlite"
)

// demoSecret is used with -demo only. It is public: never use it for a real deployment.
const demoSecret = "brume-demo-secret-DO-NOT-USE-IN-PRODUCTION-0123456789"

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "brume-demo:", err)
		os.Exit(1)
	}
}

func run() error {
	addr := flag.String("addr", "127.0.0.1:8141", "listen address")
	dbPath := flag.String("db", "", "SQLite database file (default: a new file in a temporary directory)")
	demo := flag.Bool("demo", false, "use the fixed, public demo secret instead of BRUME_SECRET")
	flag.Parse()

	secret := []byte(os.Getenv("BRUME_SECRET"))
	if *demo {
		secret = []byte(demoSecret)
	} else if len(secret) < 32 {
		return errors.New("set BRUME_SECRET to at least 32 random bytes (or pass -demo to use the public demo secret)")
	}

	if *dbPath == "" {
		dir, err := os.MkdirTemp("", "brume-demo-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(dir)
		*dbPath = filepath.Join(dir, "demo.db")
	}
	db, err := sql.Open("sqlite", *dbPath)
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(1) // one writer; SQLite serializes anyway

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := migrate(ctx, db); err != nil {
		return err
	}
	if err := seedCatalog(ctx, db); err != nil {
		return err
	}

	uploads := filepath.Join(filepath.Dir(*dbPath), "uploads")
	admin, err := newAdmin(secret, db, upload.Local{Dir: uploads, BaseURL: "/uploads"})
	if err != nil {
		return err
	}
	go cleanUploads(ctx, admin)

	r := chi.NewRouter()
	r.Get("/", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/admin", http.StatusFound)
	})
	r.Handle("/admin", admin)
	r.Handle("/admin/*", admin)
	// The stored uploads, files only (no directory listings). nosniff keeps a browser from
	// reading a file as another type than the one it is served as.
	files := http.StripPrefix("/uploads/", http.FileServer(http.Dir(uploads)))
	r.Get("/uploads/*", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/") {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		files.ServeHTTP(w, r)
	})

	srv := &http.Server{Addr: *addr, Handler: r, ReadHeaderTimeout: 10 * time.Second}
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	slog.Info("brume-demo listening", "url", "http://"+*addr+"/admin", "db", *dbPath)

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return srv.Shutdown(shutdown)
}

// cleanUploads deletes expired upload temp files every hour until ctx ends.
func cleanUploads(ctx context.Context, admin *brume.Admin) {
	tick := time.NewTicker(time.Hour)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if err := admin.CleanUploads(ctx); err != nil {
				slog.Error("brume-demo: clean uploads", "err", err)
			}
		}
	}
}

func newAdmin(secret []byte, db *sql.DB, storage upload.Storage) (*brume.Admin, error) {
	admin, err := brume.New(brume.Config{
		Prefix:     "/admin",
		AppName:    "Brume Demo",
		Secret:     secret,
		Auth:       users{db: db},
		Authorizer: authorizer{},
		Storage:    storage,
	})
	if err != nil {
		return nil, err
	}

	admin.Page("/hello", "Hello", func(r *http.Request) (brume.PageNode, error) {
		return brume.Dashboard("Hello").
			Card("你好，Brume", "這是用 Go 註冊的自訂頁面。").
			Card("第二張卡片", "Dashboard 可以放好幾張卡片。"), nil
	})
	admin.Page("/secret", "機密頁", func(r *http.Request) (brume.PageNode, error) {
		return brume.Dashboard("機密頁").Card("只有 admin 看得到", "這個頁面需要 demo.secret 權限。"), nil
	}, brume.PermissionKey("demo.secret"))

	admin.Resource("/orders", "訂單", orderResource{db: db}, brume.PermissionKey("orders"))
	admin.Resource("/products", "商品", productResource{db: db}, brume.PermissionKey("products"))
	admin.Resource("/field-showcase", "欄位示範", showcaseResource{db: db}, brume.PermissionKey("field-showcase"))

	admin.Menu(
		brume.MenuItem{Title: "menu.dashboard", Icon: "layout-dashboard", URL: "/"},
		brume.MenuItem{Title: "資料", Icon: "database", Children: []brume.MenuItem{
			{Title: "訂單", Icon: "receipt", URL: "/orders"},
			{Title: "商品", Icon: "package", URL: "/products"},
			{Title: "欄位示範", Icon: "list-checks", URL: "/field-showcase"},
		}},
		brume.MenuItem{Title: "示範頁", Icon: "sparkles", Children: []brume.MenuItem{
			{Title: "Hello", Icon: "hand", URL: "/hello"},
			{Title: "機密頁", Icon: "lock", URL: "/secret"},
		}},
	)
	return admin, nil
}
