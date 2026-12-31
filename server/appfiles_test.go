package main

import (
	"bufio"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAppUpload(t *testing.T) {
	f, c, h := fileServer(t)
	must(os.MkdirAll(filepath.Join(filepath.Dir(f.down), "save"), 0o700))
	f.app = &appDef{id: "kakao", name: "카카오톡", wine: true}
	mine, app := net.Pipe()
	go f.serve(app)
	in := bufio.NewReader(mine)
	send := func(s string) { mine.SetDeadline(time.Now().Add(5 * time.Second)); mine.Write([]byte(s + "\n")) }
	line := func() string { s, _ := in.ReadString('\n'); return strings.TrimSuffix(s, "\n") }
	wait := func() map[string]any {
		for range 200 {
			if m := next(c); m != nil {
				return m
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatal("브라우저에 묻지 않음")
		return nil
	}
	send("open\t1\t.png,*,a b")
	m := wait()
	if m["t"] != "pick" || m["app"] != "카카오톡" || m["accept"] != ".png" || m["multiple"] != true {
		t.Fatalf("%v", m)
	}
	url := "/api/uploads/" + m["id"].(string)
	for i, n := range []string{"a%3Ab.png", "A_B.png"} { // Windows에서는 같은 이름이 된다
		if w := call(h, "PUT", url+"?i="+string(rune('0'+i))+"&off=0&name="+n, "12", true); w.Code != 200 {
			t.Fatal(w.Code, w.Body)
		}
	}
	go call(h, "POST", url, `{"ok":true,"size":4}`, true)
	q := strings.Split(line(), "\t")
	if len(q) != 3 || q[0] != "ok" || filepath.Base(q[1]) != "a_b.png" || filepath.Base(q[2]) != "A_B (1).png" || filepath.Dir(q[1]) != filepath.Dir(q[2]) {
		t.Fatalf("%q", q)
	}
	if b, _ := os.ReadFile(q[2]); string(b) != "12" {
		t.Fatalf("%q", b)
	}
	wait() // pickend

	send("open\t0\t")
	go call(h, "POST", "/api/uploads/"+wait()["id"].(string), `{"here":true}`, true)
	if s := line(); s != "here" {
		t.Fatalf("%q", s)
	}
	wait()
	// 앱이 창을 닫으면 브라우저의 카드도 닫히고, 늦은 답이 다음 창에 들어가지 않는다.
	send("open\t0\t")
	id := wait()["id"]
	send("cancel")
	if m := wait(); m["t"] != "pickend" || m["id"] != id {
		t.Fatalf("%v", m)
	}
	send("save\t보고서.pdf")
	if s := line(); s != "ok\t"+filepath.Join(filepath.Dir(f.down), "save", "보고서.pdf") {
		t.Fatalf("%q", s)
	}
	send("open\t0\t")
	id = wait()["id"]
	mine.Close()
	if m := wait(); m["t"] != "pickend" || m["id"] != id {
		t.Fatalf("%v", m)
	}
}

func TestSaver(t *testing.T) {
	root, docs := t.TempDir(), t.TempDir()
	for _, d := range []string{"save", "down"} {
		must(os.MkdirAll(filepath.Join(root, d), 0o700))
	}
	open := map[string]bool{}
	v := &saver{root: root, from: []string{docs}, deep: 2, seen: map[string]saved{}, busy: func(map[string]bool) map[string]bool { return open }}
	write := func(p, s string) { must(os.MkdirAll(filepath.Dir(p), 0o700)); must(os.WriteFile(p, []byte(s), 0o600)) }
	kept := filepath.Join(docs, "받은 파일", "사진.jpg")
	write(kept, "photo")
	write(filepath.Join(docs, "바로 가기.lnk"), "x")
	write(filepath.Join(docs, "받는 중.tmp"), "x")
	write(filepath.Join(docs, "a/b/c/깊은 파일.txt"), "x")
	must(os.Symlink("/etc/passwd", filepath.Join(docs, "link.txt")))
	write(filepath.Join(root, "save", "큰 파일.zip"), "half")
	open[filepath.Join(root, "save", "큰 파일.zip")] = true
	now := time.Now()
	down := func() (out []string) {
		es, _ := os.ReadDir(filepath.Join(root, "down"))
		for _, e := range es {
			out = append(out, e.Name())
		}
		return
	}
	v.scan(now)
	v.scan(now.Add(time.Second))
	if d := down(); len(d) != 0 {
		t.Fatalf("너무 빨리 보냄 %v", d)
	}
	v.scan(now.Add(3 * time.Second))
	if d := down(); len(d) != 1 || d[0] != "사진.jpg" {
		t.Fatalf("%v", d)
	}
	if _, err := os.Stat(kept); err != nil {
		t.Fatal("앱이 저장한 원본이 사라짐")
	}
	clear(open)
	v.scan(now.Add(4 * time.Second))
	v.scan(now.Add(9 * time.Second))
	if d := down(); len(d) != 2 || d[1] != "큰 파일.zip" {
		t.Fatalf("%v", d)
	}
	if _, err := os.Stat(filepath.Join(root, "save", "큰 파일.zip")); err == nil {
		t.Fatal("옮긴 파일이 남음")
	}
}

func TestWriting(t *testing.T) {
	p := filepath.Join(t.TempDir(), "a")
	w, err := os.Create(p)
	must(err)
	if !writing(map[string]bool{p: true})[p] {
		t.Fatal("쓰는 중인 파일을 모름")
	}
	w.Close()
	r, _ := os.Open(p)
	defer r.Close()
	if writing(map[string]bool{p: true})[p] {
		t.Fatal("읽는 파일을 쓰는 중으로 봄")
	}
}
