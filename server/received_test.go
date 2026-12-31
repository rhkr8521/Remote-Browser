package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReceived(t *testing.T) {
	docs, out := t.TempDir(), t.TempDir()
	write := func(p string) string {
		must(os.MkdirAll(filepath.Dir(p), 0o700))
		must(os.WriteFile(p, []byte("1234"), 0o600))
		return p
	}
	r := &received{docs, func(string) bool { return true }, func(map[string]bool) map[string]bool { return nil }}
	if r.folder() != docs || r.count() != "0 0" || r.clear() != 0 {
		t.Fatal("받은 파일이 없을 때")
	}
	in := filepath.Join(docs, "카카오톡 받은 파일")
	gone := []string{write(filepath.Join(in, "사진.jpg")), write(filepath.Join(in, "모음", "문서.pdf"))}
	unsent, open := write(filepath.Join(in, "아직.zip")), write(filepath.Join(in, "쓰는 중.zip"))
	keep := []string{unsent, open, write(filepath.Join(docs, "내 문서.txt")), write(filepath.Join(docs, "다른 폴더", "a.txt")), write(filepath.Join(in, "받는 중.tmp")), write(filepath.Join(out, "밖.txt"))}
	must(os.Symlink(out, filepath.Join(in, "link")))
	must(os.Symlink(out, filepath.Join(docs, "카카오톡 link")))
	r.sent = func(p string) bool { return p != unsent }
	r.busy = func(map[string]bool) map[string]bool { return map[string]bool{open: true} }
	if r.folder() != in || r.count() != "3 12" {
		t.Fatalf("%s %s", r.folder(), r.count())
	}
	if n := r.clear(); n != 2 {
		t.Fatalf("%d개를 지움", n)
	}
	for _, p := range gone {
		if _, err := os.Stat(p); err == nil {
			t.Error("남음", p)
		}
	}
	for _, p := range keep {
		if _, err := os.Stat(p); err != nil {
			t.Error("지우면 안 되는 파일", p)
		}
	}
}
