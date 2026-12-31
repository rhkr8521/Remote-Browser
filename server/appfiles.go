package main

import (
	"bufio"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
)

// 앱(Claude, 카카오톡)의 파일도 Chrome처럼 사용자의 브라우저와 주고받는다. 앱마다 아래 폴더를 따로 쓴다(entrypoint.sh).
//
//	up    사용자가 고른 파일. 서버가 쓰고 앱은 읽기만 한다
//	save  앱이 저장하는 중인 파일
//	down  다 저장해서 보낼 파일
//
// 앱이 파일 선택 창을 띄우면 Claude는 데스크톱 포털(runAppPortal), 카카오톡은 Wine 도우미(ime/rb-files.c)가
// 소켓으로 서버에 묻는다. 줄마다 하나씩 주고받는다.
//
//	open<탭>여러 개면 1<탭>확장자들, save<탭>이름, cancel → ok<탭>경로..., none(취소), here(원래 창에서 고르기)
func (a *appDef) filesSocket() string { return a.shared("files.sock") }

func (s *Server) startAppFiles(a *appDef, root string) error {
	f, err := newFiles(s, filepath.Join(root, a.id), func(name string) { a.ask("POST", "/sent", name) })
	if err != nil {
		return err
	}
	f.app = a
	ln, err := listenUnix(a.filesSocket())
	if err != nil {
		return err
	}
	s.files = append(s.files, f)
	go f.run()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go f.serve(c)
		}
	}()
	return nil
}

// serve는 앱 쪽 연결 하나를 맡는다. 파일 선택 창은 한 번에 하나만 뜬다.
func (f *Files) serve(c net.Conn) {
	defer c.Close()
	var mu sync.Mutex
	var turn int   // 취소한 뒤 늦게 온 답이 다음 창에 들어가지 않게 한다
	var open *pick // 답을 기다리는 창
	reply := func(n int, line string) {
		mu.Lock()
		defer mu.Unlock()
		if n == turn {
			open = nil
			c.SetWriteDeadline(time.Now().Add(10 * time.Second))
			io.WriteString(c, line+"\n")
		}
	}
	begin := func() (int, *pick) {
		mu.Lock()
		defer mu.Unlock()
		old := open
		turn, open = turn+1, nil
		return turn, old
	}
	in := bufio.NewReaderSize(c, 16<<10)
	for {
		line, err := in.ReadString('\n')
		n, old := begin()
		if old != nil {
			f.cancel(old)
		}
		if err != nil {
			return
		}
		switch q := strings.Split(strings.TrimRight(line, "\r\n"), "\t"); q[0] {
		case "open":
			var accept []string
			if len(q) > 2 {
				accept = cleanAccept(q[2])
			}
			k := f.ask(len(q) > 1 && q[1] == "1", false, accept, func(paths []string, here bool) {
				switch {
				case here:
					reply(n, "here")
				case len(paths) == 0:
					reply(n, "none")
				default:
					reply(n, "ok\t"+strings.Join(paths, "\t"))
				}
			})
			mu.Lock()
			if n == turn {
				open = k
			}
			mu.Unlock()
		case "save":
			if len(q) < 2 {
				q = append(q, "")
			}
			reply(n, "ok\t"+f.saveName(q[1]))
		}
	}
}

// cleanAccept는 앱이 알려 준 확장자만 남긴다.
func cleanAccept(s string) (out []string) {
	for _, x := range strings.Split(strings.ToLower(s), ",") {
		if len(x) > 1 && len(x) < 100 && (x[0] == '.' || strings.Contains(x, "/")) && !strings.ContainsAny(x, "*?<>\"' ") || strings.HasSuffix(x, "/*") {
			out = append(out, x)
		}
	}
	return out
}

/* ---------- 앱 사용자로 도는 쪽 ---------- */

// saver는 앱이 저장을 끝낸 파일을 down으로 옮긴다. 앱이 스스로 정한 폴더에 저장한 파일은 그대로 두고 복사한다.
type saver struct {
	root string
	from []string // 살펴볼 폴더
	deep int      // 그 안의 몇 단계 폴더까지 볼지
	mu   sync.Mutex
	seen map[string]saved
	busy func(files map[string]bool) map[string]bool
}

type saved struct {
	size  int64
	mod   time.Time
	since time.Time
	sent  bool
	kept  bool // 보내지 못했다
}

func newSaver(a *appDef, root, home string) *saver {
	v := &saver{root: root, seen: map[string]saved{}, busy: writing}
	if a.wine {
		user := wineHome(home)
		v.from, v.deep = []string{filepath.Join(user, "Documents"), filepath.Join(user, "Downloads"), filepath.Join(user, "Desktop"), filepath.Join(user, "Pictures")}, 3
	} else {
		v.from = []string{filepath.Join(home, "Downloads")}
	}
	return v
}

func (v *saver) run() {
	v.mu.Lock()
	for _, f := range v.list() { // 전부터 있던 파일은 보내지 않는다
		f.sent = true
		v.seen[f.path] = f.saved
	}
	v.mu.Unlock()
	for now := range time.Tick(time.Second) {
		v.scan(now)
	}
}

type foundFile struct {
	path string
	saved
}

func skipSaved(name string) bool {
	low := strings.ToLower(name)
	if unfinished(name) || strings.HasPrefix(name, "~") {
		return true
	}
	return slices.Contains([]string{".tmp", ".part", ".partial", ".download", ".lnk", ".url", ".ini", ".desktop"}, filepath.Ext(low))
}

func (v *saver) list() (out []foundFile) {
	add := func(dir string, deep int) {
		filepath.WalkDir(dir, func(p string, e fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if e.IsDir() {
				rel, _ := filepath.Rel(dir, p)
				if rel != "." && (strings.HasPrefix(e.Name(), ".") || strings.Count(rel, "/") >= deep) {
					return fs.SkipDir
				}
				return nil
			}
			if st, err := e.Info(); err == nil && st.Mode().IsRegular() && !skipSaved(e.Name()) {
				out = append(out, foundFile{p, saved{size: st.Size(), mod: st.ModTime()}})
			}
			return nil
		})
	}
	add(filepath.Join(v.root, "save"), 0)
	for _, dir := range v.from {
		add(dir, v.deep)
	}
	return out
}

// passed는 내 PC로 넘긴 뒤로 바뀌지 않은 파일인지 본다.
func (v *saver) passed(p string) bool {
	st, err := os.Lstat(p)
	v.mu.Lock()
	defer v.mu.Unlock()
	s := v.seen[p]
	return err == nil && s.sent && !s.kept && s.size == st.Size() && s.mod.Equal(st.ModTime())
}

func (v *saver) scan(now time.Time) {
	v.mu.Lock()
	found, ready := map[string]bool{}, map[string]bool{}
	for _, f := range v.list() {
		found[f.path] = true
		old, ok := v.seen[f.path]
		if !ok || old.size != f.size || !old.mod.Equal(f.mod) {
			f.since = now
			v.seen[f.path] = f.saved
			continue
		}
		wait := 2 * time.Second
		if f.size == 0 {
			wait = 10 * time.Second
		}
		if !old.sent && now.Sub(old.since) >= wait {
			ready[f.path] = true
		}
	}
	for p := range v.seen {
		if !found[p] {
			delete(v.seen, p)
		}
	}
	v.mu.Unlock() // 큰 파일을 복사하는 동안 passed가 기다리지 않게 한다. seen은 여기서만 바꾼다
	if len(ready) == 0 {
		return
	}
	busy := v.busy(ready) // 인터넷이 느리면 받는 도중에 크기가 한참 그대로일 수 있다
	for p := range ready {
		if busy[p] {
			continue
		}
		err := v.pass(p)
		if err != nil {
			log.Printf(tr("파일을 보낼 수 없습니다: %v", "Could not pass on a file: %v"), err)
		}
		v.mu.Lock()
		if s, ok := v.seen[p]; ok {
			s.sent, s.kept = true, err != nil
			v.seen[p] = s
		}
		v.mu.Unlock()
	}
}

func (v *saver) pass(p string) error {
	down := filepath.Join(v.root, "down")
	name := freeName(filepath.Base(p), down)
	if filepath.Dir(p) == filepath.Join(v.root, "save") {
		if err := os.Chmod(p, 0o640); err != nil { // 서버가 그룹 권한으로 읽는다
			return err
		}
		return os.Rename(p, name)
	}
	in, err := openPlain(p)
	if err != nil {
		return err
	}
	defer in.Close()
	st, err := in.Stat()
	if err != nil {
		return err
	}
	var disk syscall.Statfs_t
	if syscall.Statfs(down, &disk) == nil && disk.Bavail*uint64(disk.Bsize) < minFree+uint64(st.Size()) {
		return syscall.ENOSPC
	}
	half := filepath.Join(down, "."+newID())
	out, err := os.OpenFile(half, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o640)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if e := out.Close(); err == nil {
		err = e
	}
	if err == nil {
		err = os.Rename(half, name)
	}
	if err != nil {
		os.Remove(half)
	}
	return err
}

// writing은 어떤 프로그램이 아직 쓰려고 열어 둔 파일을 찾는다. 같은 사용자의 프로그램만 보인다.
func writing(files map[string]bool) map[string]bool {
	out := map[string]bool{}
	fds, _ := filepath.Glob("/proc/[0-9]*/fd/*")
	for _, fd := range fds {
		p, err := os.Readlink(fd)
		if err != nil || !files[p] {
			continue
		}
		info, _ := os.ReadFile(filepath.Join(filepath.Dir(filepath.Dir(fd)), "fdinfo", filepath.Base(fd)))
		var flags uint64
		if _, rest, ok := strings.Cut(string(info), "flags:"); ok {
			fmt.Sscanf(rest, "%o", &flags)
		}
		if flags&syscall.O_ACCMODE != syscall.O_RDONLY {
			out[p] = true
		}
	}
	return out
}
