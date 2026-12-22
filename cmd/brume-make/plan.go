package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Walk from the working directory one component at a time. Reject even
// in-tree symlinks. Keep operations relative to an open directory handle.
func destination(dir string, create bool) (*os.Root, error) {
	if !filepath.IsLocal(dir) || strings.ContainsAny(dir, "\\:\n\r\x00") {
		return nil, fmt.Errorf("unsafe output path %q", dir)
	}
	for _, part := range strings.Split(dir, "/") {
		if part == ".." {
			return nil, fmt.Errorf("output path cannot contain %q", "..")
		}
	}
	root, err := os.OpenRoot(".")
	if err != nil {
		return nil, err
	}
	for _, part := range strings.Split(filepath.Clean(dir), string(os.PathSeparator)) {
		if part == "." {
			continue
		}
		info, err := root.Lstat(part)
		if errors.Is(err, fs.ErrNotExist) {
			if !create {
				root.Close()
				return nil, nil
			}
			if err = root.Mkdir(part, 0755); err == nil {
				info, err = root.Lstat(part)
			}
		}
		if err != nil || !info.IsDir() {
			root.Close()
			return nil, fmt.Errorf("expected a real directory at %q", part)
		}
		child, err := root.OpenRoot(part)
		root.Close()
		if err != nil {
			return nil, err
		}
		current, err := child.Stat(".")
		if err != nil || !os.SameFile(info, current) {
			child.Close()
			return nil, fmt.Errorf("directory changed during preview %q", part)
		}
		root = child
	}
	return root, nil
}

func readExisting(root *os.Root, name string) ([]byte, error) {
	if root == nil {
		return nil, fs.ErrNotExist
	}
	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("refusing symlink or special file %q", name)
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if current, err := f.Stat(); err != nil || !os.SameFile(info, current) {
		return nil, fmt.Errorf("file changed during preview %q", name)
	}
	return io.ReadAll(f)
}

func plan(dir string, files map[string][]byte, apply bool, out io.Writer) error {
	root, err := destination(dir, false)
	if err != nil {
		return err
	}
	if root != nil {
		defer root.Close()
	}
	var pending []string
	var preview bytes.Buffer
	conflict := false
	for _, name := range slices.Sorted(maps.Keys(files)) {
		if !filepath.IsLocal(name) || name != filepath.Base(name) || !strings.HasSuffix(name, ".go") {
			return fmt.Errorf("unsafe output file %q", name)
		}
		path := filepath.Join(dir, name)
		want := files[name]
		old, err := readExisting(root, name)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			fmt.Fprintf(&preview, "CREATE %s\n", path)
			pending = append(pending, name)
		case err != nil:
			return err
		case bytes.Equal(old, want):
			fmt.Fprintf(&preview, "UNCHANGED %s\n", path)
			continue
		default:
			conflict = true
			fmt.Fprintf(&preview, "CONFLICT %s (kept)\n", path)
		}
		from := "a/" + path
		if err != nil {
			from = "/dev/null"
		}
		diff(&preview, from, "b/"+path, old, want)
	}
	if _, err := preview.WriteTo(out); err != nil {
		return err
	}
	if !apply {
		return nil
	}
	if conflict {
		return errors.New("conflicting files preserved; no files created")
	}
	if root == nil {
		root, err = destination(dir, true)
		if err != nil {
			return err
		}
		defer root.Close()
	}
	for _, name := range pending {
		f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
		if err != nil {
			return err
		}
		_, err = f.Write(files[name])
		closed := f.Close()
		if err != nil || closed != nil {
			return errors.Join(err, closed)
		}
	}
	return nil
}

// Show one hunk between the common prefix and suffix, with up to three
// lines of context on either side.
func diff(out *bytes.Buffer, from, to string, old, want []byte) {
	lines := func(data []byte) []string {
		v := strings.SplitAfter(string(data), "\n")
		if v[len(v)-1] == "" {
			v = v[:len(v)-1]
		}
		return v
	}
	before, after := lines(old), lines(want)
	prefix, suffix := 0, 0
	limit := min(len(before), len(after))
	for prefix < limit && before[prefix] == after[prefix] {
		prefix++
	}
	for prefix+suffix < limit && before[len(before)-1-suffix] == after[len(after)-1-suffix] {
		suffix++
	}
	skip, tail := max(0, prefix-3), max(0, suffix-3)
	n, m := len(before)-skip-tail, len(after)-skip-tail
	fmt.Fprintf(out, "--- %s\n+++ %s\n@@ -%d,%d +%d,%d @@\n", from, to, skip+min(1, n), n, skip+min(1, m), m)
	emit := func(sign string, v []string) {
		for _, line := range v {
			fmt.Fprintf(out, "%s%s", sign, line)
			if !strings.HasSuffix(line, "\n") {
				out.WriteString("\n\\ No newline at end of file\n")
			}
		}
	}
	emit(" ", before[skip:prefix])
	emit("-", before[prefix:len(before)-suffix])
	emit("+", after[prefix:len(after)-suffix])
	emit(" ", after[len(after)-suffix:len(after)-tail])
}
