package dbtest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"io"
	"io/fs"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/brume-ui/brume-go"
	"github.com/brume-ui/brume-go/auth"
	"github.com/brume-ui/brume-go/form"
	"github.com/brume-ui/brume-go/page"
	"github.com/brume-ui/brume-go/source"
	"github.com/brume-ui/brume-go/source/sqlsource"
	"github.com/brume-ui/brume-go/upload"
)

type privateItems struct {
	profileItems
	after func(source.Record) error
}

func (p privateItems) Form(r *http.Request, f *form.Form) error {
	if err := p.profileItems.Form(r, f); err != nil {
		return err
	}
	f.Saved(func(_ context.Context, row source.Record) (*page.Feedback, error) { return nil, p.after(row) })
	return nil
}

type unavailableDelete struct {
	upload.Local
	offline *bool
}

func (s unavailableDelete) Delete(ctx context.Context, key string) error {
	if *s.offline {
		return errors.New("object storage unavailable")
	}
	return s.Local.Delete(ctx, key)
}
func TestSharedPrivateUploads(t *testing.T) {
	ctx := context.Background()
	base := t.TempDir()
	root := filepath.Join(base, "vault")
	objects := filepath.Join(t.TempDir(), "independent-objects")
	if err := os.MkdirAll(objects, 0700); err != nil {
		t.Fatal(err)
	}
	database := filepath.Join(base, "ops.db")
	secret := bytes.Repeat([]byte{'a'}, 32)
	first, second := profileDB(t, database), profileDB(t, database)
	if _, err := first.Exec("CREATE TABLE items(id INTEGER PRIMARY KEY,name TEXT,cover TEXT); INSERT INTO items(id,name) VALUES(1,'old')"); err != nil {
		t.Fatal(err)
	}
	nodes := make([]*brume.Admin, 2)
	actor := "1"
	allowed := true
	reject := false
	offline := false
	archivedBeforeFailure := false
	var photo bytes.Buffer
	if err := png.Encode(&photo, image.NewGray(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	for i := range nodes {
		db := first
		if i == 1 {
			db = second
		}
		drafts := brume.SQLDraftStore{DB: db, Dialect: sqlsource.SQLite}
		if err := drafts.Migrate(ctx); err != nil {
			t.Fatal(err)
		}
		cfg := brume.Config{Secret: secret, LoginURL: "/signin", CurrentUser: func(*http.Request) (auth.User, bool) { return operationUser{id: actor}, actor != "" }, DraftStore: drafts, UploadTTL: time.Hour,
			PrivateUploads: &brume.PrivateUploads{Dir: root, Objects: unavailableDelete{upload.Local{Dir: objects, BaseURL: "https://private.invalid"}, &offline},
				CanDownload: func(ctx context.Context, u auth.User, path string) bool {
					var stored string
					return allowed && u.ID() == "1" && db.QueryRowContext(ctx, "SELECT cover FROM items WHERE id=1").Scan(&stored) == nil && stored == path
				},
				Validate: func(ctx context.Context, mime string, r io.Reader) error {
					data, err := io.ReadAll(r)
					if err != nil || reject || mime != "image/png" || !bytes.Equal(data, photo.Bytes()) {
						return errors.New("refused")
					}
					return nil
				},
			}}
		a, err := brume.New(cfg)
		if err != nil {
			t.Fatal(err)
		}
		nodes[i] = a
		a.Resource("/items", "Items", privateItems{profileItems{sqlsource.New(db, sqlsource.SQLite, "items")}, func(row source.Record) error {
			if row["name"] == "rollback" {
				key, _ := row["cover"].(string)
				data, err := os.ReadFile(filepath.Join(objects, key))
				archivedBeforeFailure = err == nil && bytes.Equal(data, photo.Bytes())
				return page.Invalid("name", "try again")
			}
			return nil
		}})
	}
	files := func(subdir string) []string {
		t.Helper()
		var paths []string
		if err := filepath.WalkDir(subdir, func(path string, entry fs.DirEntry, err error) error {
			if err == nil && !entry.IsDir() {
				paths = append(paths, path)
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return paths
	}
	jar, _ := cookiejar.New(nil)
	a, b := profileBrowser{nodes[0], jar}, profileBrowser{nodes[1], jar}
	const path = "/admin/items/1"
	a.json(t, "GET", path+"/edit", "", 200)
	type metadata struct {
		Token, PreviewURL string
		ExpiresAt         time.Time
	}
	send := func(data []byte, status int) metadata {
		t.Helper()
		var body bytes.Buffer
		m := multipart.NewWriter(&body)
		if err := m.WriteField("field", "cover"); err != nil {
			t.Fatal(err)
		}
		part, err := m.CreateFormFile("file", "photo.png")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := part.Write(data); err != nil {
			t.Fatal(err)
		}
		if err := m.Close(); err != nil {
			t.Fatal(err)
		}
		response := a.send(t, "POST", path+"/_brume/upload", m.FormDataContentType(), body.String(), status)
		var meta metadata
		if status == 200 {
			if err := json.Unmarshal(response.Body.Bytes(), &meta); err != nil || meta.Token == "" {
				t.Fatal(response.Body.String())
			}
		}
		return meta
	}
	send([]byte("<script>unsafe</script>"), 422)
	reject = true
	send(photo.Bytes(), 422)
	reject = false
	if len(files(filepath.Join(root, "upload-temp"))) != 0 {
		t.Fatal("rejected parts remain")
	}
	original := send(photo.Bytes(), 200)
	payload := func(name, token string) string {
		return `{"step":"section-1","values":{"name":"` + name + `","cover":{"token":"` + token + `"}}}`
	}
	actor = "2"
	b.json(t, "GET", original.PreviewURL, "", 404)
	b.json(t, "PUT", path, payload("wrong", original.Token), 422)
	actor = "1"
	b.json(t, "PUT", path+"/_brume/draft", payload("draft", original.Token), 200)
	var form struct {
		Page struct {
			Draft  struct{ Uploads map[string]metadata }
			Values struct{ Cover struct{ URL string } }
		}
	}
	edit := b.json(t, "GET", path+"/edit", "", 200)
	if err := json.Unmarshal([]byte(edit), &form); err != nil {
		t.Fatal(err)
	}
	renewed := form.Page.Draft.Uploads["cover"]
	if renewed.Token == original.Token || !renewed.ExpiresAt.After(original.ExpiresAt.Add(28*24*time.Hour)) {
		t.Fatalf("draft not renewed %.1000s", edit)
	}
	keys, _ := upload.NewTokens(secret)
	if _, err := keys.Open(original.Token, original.ExpiresAt); err == nil {
		t.Fatal("old expiry")
	}
	if _, err := keys.Open(renewed.Token, original.ExpiresAt); err != nil {
		t.Fatal("renewed expiry", err)
	}
	shared := upload.Temp{Dir: filepath.Join(root, "upload-temp")}
	if err := shared.Clean(original.ExpiresAt.Add(time.Minute), time.Hour); err != nil {
		t.Fatal(err)
	}
	if w := a.send(t, "GET", renewed.PreviewURL, "", "", 200); !bytes.Equal(w.Body.Bytes(), photo.Bytes()) {
		t.Fatal("preview")
	}
	b.json(t, "PUT", path, payload("rollback", renewed.Token), 422)
	if !archivedBeforeFailure || len(files(objects)) != 0 || len(files(filepath.Join(root, "upload-temp"))) != 1 {
		t.Fatal("missing archive rollback or claim release")
	}
	var name string
	if err := first.QueryRow("SELECT name FROM items WHERE id=1").Scan(&name); err != nil || name != "old" {
		t.Fatal("database rollback", err, name)
	}
	offline = true
	b.json(t, "PUT", path, payload("rollback", renewed.Token), 422)
	queue := filepath.Join(root, "delete-retry")
	if len(files(objects)) != 1 || len(files(queue)) != 1 {
		t.Fatal("failed delete not queued")
	}
	if err := nodes[0].CleanUploads(ctx); err == nil {
		t.Fatal("failed retry lost")
	}
	offline = false
	if err := nodes[0].CleanUploads(ctx); err != nil || len(files(queue)) != 0 || len(files(objects)) != 0 {
		t.Fatal("cross-node deletion retry", err)
	}
	b.json(t, "PUT", path, payload("saved", renewed.Token), 200)
	if len(files(objects)) != 1 || len(files(filepath.Join(root, "upload-temp"))) != 0 {
		t.Fatal("incorrect committed objects")
	}
	a.json(t, "PUT", path, payload("replay", original.Token), 422)
	edit = a.json(t, "GET", path+"/edit", "", 200)
	if err := json.Unmarshal([]byte(edit), &form); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(edit, "private.invalid") {
		t.Fatal("leaked backend URL")
	}
	if _, err := os.Stat(filepath.Join(root, "files")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("unexpected fallback directory")
	}
	url := form.Page.Values.Cover.URL
	if !strings.HasPrefix(url, "/admin/_brume/files/") {
		t.Fatal("unexpected private link", url)
	}
	for _, node := range []profileBrowser{a, b} {
		w := node.send(t, "GET", url, "", "", 200)
		if w.Header().Get("Cache-Control") != "private, no-store" || !bytes.Equal(w.Body.Bytes(), photo.Bytes()) {
			t.Fatal("private delivery")
		}
	}
	actor = "2"
	b.json(t, "GET", url, "", 403)
	actor = ""
	a.json(t, "GET", url, "", 401)
	actor = "1"
	allowed = false
	a.json(t, "GET", url, "", 403)
	allowed = true
	a.json(t, "GET", "/admin/_brume/files/../ops.db", "", 404)
	corrupt := send(photo.Bytes(), 200)
	tmp := files(filepath.Join(root, "upload-temp"))[0]
	modified := bytes.Clone(photo.Bytes())
	modified[len(modified)-1] ^= 1
	if err := os.WriteFile(tmp, modified, 0600); err != nil {
		t.Fatal(err)
	}
	b.json(t, "GET", corrupt.PreviewURL, "", 404)
	b.json(t, "PUT", path, payload("bad", corrupt.Token), 422)
	b.json(t, "PUT", path+"/_brume/draft", payload("tampered", corrupt.Token), 200)
	if edit := a.json(t, "GET", path+"/edit", "", 200); strings.Contains(edit, `"token":`) {
		t.Fatal("tampered attachment renewed")
	}
	old := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(tmp, old, old); err != nil {
		t.Fatal(err)
	}
	fresh := send(photo.Bytes(), 200)
	if err := nodes[1].CleanUploads(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(tmp); !errors.Is(err, fs.ErrNotExist) || len(files(objects)) != 1 || len(files(filepath.Join(root, "upload-temp"))) != 1 {
		t.Fatal("cleanup scope")
	}
	b.json(t, "GET", fresh.PreviewURL, "", 200)
	key := strings.TrimPrefix(url, "/admin/_brume/files/")
	if err := os.WriteFile(filepath.Join(queue, "forged.retry"), []byte(key), 0600); err != nil {
		t.Fatal(err)
	}
	if err := nodes[0].CleanUploads(ctx); err == nil {
		t.Fatal("forged marker accepted")
	}
	b.json(t, "GET", url, "", 200)
}
