package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const allFeatures = "model,show,locale,seed,action"

func makeArgs(dir string, apply bool) []string {
	args := []string{"-out", dir, "-with", allFeatures}
	if apply {
		args = append(args, "-apply")
	}
	return append(args, "admin", "Products", "name:text:required", "price:number")
}

func TestScaffold(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	var out bytes.Buffer
	if err := run(makeArgs("src/admin", false), &out); err != nil || strings.Count(out.String(), "CREATE ") != 6 || !strings.Contains(out.String(), "+type ProductsModel struct") {
		t.Fatal(err, out.String())
	}
	if _, err := os.Stat("src"); !os.IsNotExist(err) {
		t.Fatal("preview wrote files")
	}
	if err := run(makeArgs("src/admin", true), io.Discard); err != nil {
		t.Fatal(err)
	}
	file := "src/admin/products_show.go"
	before, _ := os.Stat(file)
	out.Reset()
	if err := run(makeArgs("src/admin", true), &out); err != nil || strings.Count(out.String(), "UNCHANGED ") != 6 {
		t.Fatal(err, out.String())
	}
	after, _ := os.Stat(file)
	if !before.ModTime().Equal(after.ModTime()) {
		t.Fatal("rewritten identical file")
	}
	if err := os.WriteFile(file, []byte("// hand-written"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove("src/admin/products_action.go"); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := run(makeArgs("src/admin", false), &out); err != nil || !strings.Contains(out.String(), "-// hand-written") || !strings.Contains(out.String(), "+func (r Products) Show") {
		t.Fatal(err, out.String())
	}
	if err := run(makeArgs("src/admin", true), io.Discard); err == nil {
		t.Fatal("conflict accepted")
	}
	if b, err := os.ReadFile(file); err != nil || string(b) != "// hand-written" {
		t.Fatal(err, string(b))
	}
	if _, err := os.Stat("src/admin/products_action.go"); !os.IsNotExist(err) {
		t.Fatal("partial write")
	}
	out.Reset()
	if err := run([]string{"admin", "Products", "name:text"}, &out); err != nil || !strings.HasPrefix(out.String(), "package admin") {
		t.Fatal(err)
	}
}

func TestScaffoldUnsafe(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	if err := os.Mkdir("target", 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("target", "link"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("missing", "target/products_show.go"); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"../escape", "sub/../escape", dir, "link", "link/nested", "target", "C:\\escape"} {
		for _, apply := range []bool{false, true} {
			if err := run(makeArgs(path, apply), io.Discard); err == nil {
				t.Fatal("accepted", path, apply)
			}
		}
	}
	if files, _ := os.ReadDir("target"); len(files) != 1 {
		t.Fatal(files)
	}
	for _, args := range [][]string{
		{"-out", "src", "admin", "../Products", "name:text"},
		{"-out", "src", "admin", "Products", "bad-key:text"},
		{"-out", "src", "-with", "model", "admin", "Products", "first_name:text", "firstName:text"},
		{"-out", "src", "-with", "bad", "admin", "Products", "name:text"},
		{"-apply", "admin", "Products", "name:text"},
	} {
		if err := run(args, io.Discard); err == nil {
			t.Fatal(args)
		}
	}
}

func TestScaffoldRuntime(t *testing.T) {
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	runtimeTest, err := os.ReadFile("testdata/scaffold_test.go")
	if err != nil {
		t.Fatal(err)
	}
	mod, err := os.ReadFile("../../go.mod")
	if err != nil {
		t.Fatal(err)
	}
	sum, err := os.ReadFile("../../go.sum")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	t.Chdir(dir)
	write := func(path string, data []byte) {
		if err := os.WriteFile(path, data, 0644); err != nil {
			t.Fatal(err)
		}
	}
	mod = bytes.Replace(mod, []byte("module github.com/brume-ui/brume-go"), []byte("module example.org/scaffold"), 1)
	write("go.mod", append(mod, fmt.Appendf(nil, "\nrequire github.com/brume-ui/brume-go v0.0.0\nreplace github.com/brume-ui/brume-go => %q\n", root)...))
	write("go.sum", sum)
	if err := run(makeArgs("admin", true), io.Discard); err != nil {
		t.Fatal(err)
	}
	write("admin/runtime_test.go", runtimeTest)
	for _, option := range []string{"", "model", "show", "locale", "seed", "action"} {
		if err := run([]string{"-apply", "-out", "only" + option, "-with", option, "admin", "Products", "name:text", "price:number", "active:bool", "started:date"}, io.Discard); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command("go", "test", "-mod=readonly", "-count=1", "./...")
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOPROXY=off", "GOTOOLCHAIN=local")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%s\n%s", err, out)
	}
}
