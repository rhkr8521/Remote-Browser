package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"
)

// 원격 Chrome의 다운로드는 down에 쌓이고, 다 받은 파일은 사용자의 브라우저로 보낸 뒤 지운다.
// Chrome이 파일을 고르려 하면(portal.go) 사용자의 브라우저에서 고른 파일을 up에 받아 넘긴다.
const (
	keepSent   = 10 * time.Minute   // 보내다 끊겨도 이어받을 수 있게 잠시 남긴다
	keepUnsent = 7 * 24 * time.Hour // 받을 사람이 접속하지 않은 파일
	keepUpload = 24 * time.Hour     // 웹페이지가 언제 읽을지 알 수 없다
	minFree    = 512 << 20          // 디스크를 끝까지 채우지 않는다
	maxChunk   = 32 << 20           // Cloudflare 등은 요청 하나의 크기를 제한한다
)

type Files struct {
	srv      *Server
	app      *appDef // nil이면 Chrome
	down, up string
	mark     func(name string) // 다시 시작해도 또 보내지 않게 표시한다. 파일의 주인은 Chrome 쪽이다

	mu    sync.Mutex
	seen  map[string]*download // 파일 이름별
	picks map[string]*pick
}

type download struct {
	name   string
	size   int64
	mod    time.Time
	since  time.Time // 이 크기와 시각이 된 때
	id     string    // 다 받아서 보낼 수 있으면 있다
	to     *Client
	active int
	sent   time.Time
}

// pick은 Chrome이 기다리는 파일 선택 하나다.
type pick struct {
	id       string
	to       *Client
	multiple bool
	dir      bool
	accept   string
	touched  time.Time
	paths    []string // 받은 순서
	sizes    map[string]int64
	answer   answerFunc
	flat     bool           // 고른 파일을 한 폴더에 모은다(앱)
	names    map[int]string // flat일 때 몇 번째 파일을 어떤 이름으로 받는지
	from     string         // 파일을 기다리는 앱의 이름. Chrome이면 비어 있다
}

// answerFunc는 고른 파일을 받는다. 없으면 취소이고, here면 서버에 있는 파일을 앱의 창에서 고르겠다는 뜻이다.
type answerFunc func(paths []string, here bool)

func newFiles(s *Server, root string, mark func(string)) (*Files, error) {
	f := &Files{srv: s, down: filepath.Join(root, "down"), up: filepath.Join(root, "up"), mark: mark, seen: map[string]*download{}, picks: map[string]*pick{}}
	_, err := os.ReadDir(f.up) // 폴더는 supervise.go가 비워서 만든다
	return f, err
}

func newID() string {
	b := make([]byte, 16)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func (f *Files) run() {
	for now := range time.Tick(500 * time.Millisecond) {
		f.scan(now)
	}
}

func unfinished(name string) bool {
	return strings.HasPrefix(name, ".") || strings.HasSuffix(name, ".crdownload") || strings.HasSuffix(name, ".crswap")
}

// scan은 다 받은 파일을 찾아 보내고, 기간이 지난 파일을 지운다.
func (f *Files) scan(now time.Time) {
	entries, _ := os.ReadDir(f.down)
	names := map[string]bool{}
	for _, e := range entries {
		names[e.Name()] = true
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for name := range f.seen {
		if !names[name] {
			delete(f.seen, name)
		}
	}
	for _, e := range entries {
		name := e.Name()
		st, err := e.Info()
		if err != nil {
			continue
		}
		file := filepath.Join(f.down, name)
		if unfinished(name) || !st.Mode().IsRegular() {
			if now.Sub(st.ModTime()) > keepUnsent {
				os.RemoveAll(file)
			}
			continue
		}
		d := f.seen[name]
		if d == nil && st.Mode()&0o200 == 0 { // 다시 시작하기 전에 이미 보낸 파일
			os.Remove(file)
			continue
		}
		if d == nil || d.size != st.Size() || !d.mod.Equal(st.ModTime()) {
			f.seen[name] = &download{name: name, size: st.Size(), mod: st.ModTime(), since: now}
			continue
		}
		wait := time.Second
		if d.size == 0 { // 내용을 쓰기 전에 빈 파일부터 만드는 경우가 있다
			wait = 10 * time.Second
		}
		if d.id == "" {
			if now.Sub(d.since) < wait || names[name+".crdownload"] || names[name+".crswap"] {
				continue
			}
			d.id = newID()
		}
		if d.active == 0 && (!d.sent.IsZero() && now.Sub(d.sent) > keepSent || now.Sub(d.since) > keepUnsent) {
			os.Remove(file)
			delete(f.seen, name)
			continue
		}
		if d.to != nil && d.active == 0 && !f.srv.connected(d.to) {
			d.to = nil
		}
		if d.to == nil && d.sent.IsZero() && d.active == 0 {
			if d.to = f.srv.lastUser(); d.to != nil {
				d.to.push(map[string]any{"t": "file", "id": d.id, "name": d.name, "size": d.size})
			}
		}
	}
	for _, p := range f.picks {
		if f.srv.connected(p.to) {
			continue
		}
		// 잠깐 끊겼다가 다시 접속하면 이어서 고르거나 올린다.
		if c := f.srv.sameLogin(p.to.token); c != nil {
			p.to = c
			c.push(p.message())
		} else if now.Sub(p.touched) > 30*time.Second {
			f.finish(p, nil)
		}
	}
	if old, _ := os.ReadDir(f.up); len(old) > 0 {
		for _, e := range old {
			if st, err := e.Info(); err == nil && f.picks[e.Name()] == nil && now.Sub(st.ModTime()) > keepUpload {
				os.RemoveAll(filepath.Join(f.up, e.Name()))
			}
		}
	}
}

// fileRoute는 번호로 Chrome과 앱 중 어느 쪽의 파일인지 찾는다.
func (s *Server) fileRoute(h func(*Files, http.ResponseWriter, *http.Request)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		for _, f := range s.files {
			if f.has(r.PathValue("id")) {
				h(f, w, r)
				return
			}
		}
		http.NotFound(w, r)
	}
}

func (f *Files) has(id string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.picks[id] != nil || f.byID(id) != nil
}

func (f *Files) byID(id string) *download {
	for _, d := range f.seen {
		if d.id != "" && d.id == id {
			return d
		}
	}
	return nil
}

// sentCounter는 파일의 끝까지 보냈는지 확인한다.
type sentCounter struct {
	http.ResponseWriter
	n int64
}

func (c *sentCounter) Write(b []byte) (int, error) {
	n, err := c.ResponseWriter.Write(b)
	c.n += int64(n)
	return n, err
}

// openPlain은 보통 파일만 연다. 이 폴더는 Chrome 쪽이 쓰므로, 뚫린 Chrome이 다른 파일을 가리키는 링크를 놓을 수 있다.
func openPlain(name string) (*os.File, error) {
	file, err := os.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	if st, err := file.Stat(); err != nil || !st.Mode().IsRegular() {
		file.Close()
		return nil, os.ErrInvalid
	}
	return file, nil
}

func (f *Files) get(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	d := f.byID(r.PathValue("id"))
	if d == nil {
		f.mu.Unlock()
		http.NotFound(w, r)
		return
	}
	d.active++
	f.mu.Unlock()
	c := &sentCounter{ResponseWriter: w}
	full := false
	if file, err := openPlain(filepath.Join(f.down, d.name)); err == nil {
		h := w.Header()
		h.Set("Content-Type", "application/octet-stream")
		h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": d.name}))
		http.ServeContent(c, r, "", d.mod, file)
		file.Close()
		var from int64
		fmt.Sscanf(h.Get("Content-Range"), "bytes %d-", &from) // 이어받기
		full = r.Method == "GET" && from+c.n == d.size && r.Context().Err() == nil
	} else {
		http.NotFound(w, r)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	d.active--
	if full && d.sent.IsZero() {
		d.sent = time.Now()
		f.mark(d.name)
		log.Printf(tr("파일 다운로드 (%s, %s)", "File downloaded (%s, %s)"), r.Header.Get(headWho), fileSize(d.size))
		f.srv.broadcast(map[string]any{"t": "filedone", "id": d.id})
	}
}

func (f *Files) discard(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if d := f.byID(r.PathValue("id")); d != nil {
		os.Remove(filepath.Join(f.down, d.name))
		delete(f.seen, d.name)
		f.srv.broadcast(map[string]any{"t": "filedone", "id": d.id})
	}
	reply(w, 200, map[string]any{"ok": true})
}

func fileSize(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1fGB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1fMB", float64(n)/(1<<20))
	}
	return fmt.Sprintf("%dKB", (n+1023)/1024)
}

/* ---------- 올리기 ---------- */

// ask는 마지막으로 조작한 사람에게 파일을 고르게 한다.
func (f *Files) ask(multiple, dir bool, accept []string, answer answerFunc) *pick {
	f.mu.Lock()
	defer f.mu.Unlock()
	p := &pick{id: newID(), to: f.srv.lastUser(), multiple: multiple, dir: dir, accept: strings.Join(accept, ","), touched: time.Now(), sizes: map[string]int64{}, answer: answer}
	if f.app != nil {
		p.flat, p.names, p.from = true, map[int]string{}, f.app.name
	}
	if p.to == nil {
		answer(nil, false)
		return nil
	}
	f.picks[p.id] = p
	p.to.push(p.message())
	return p
}

func (p *pick) message() map[string]any {
	return map[string]any{"t": "pick", "id": p.id, "multiple": p.multiple, "dir": p.dir, "accept": p.accept, "app": p.from}
}

// finish는 f.mu를 잡고 부른다.
func (f *Files) finish(p *pick, paths []string) {
	if f.picks[p.id] != p {
		return
	}
	delete(f.picks, p.id)
	if paths == nil {
		os.RemoveAll(filepath.Join(f.up, p.id))
	}
	f.srv.broadcast(map[string]any{"t": "pickend", "id": p.id}) // 그사이 다시 접속했을 수 있다
	p.answer(paths, false)
}

func (f *Files) cancel(p *pick) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.finish(p, nil)
}

// uploadPath는 브라우저가 알려 준 이름으로 받을 자리를 정한다. 폴더 밖으로 나갈 수 없다.
func uploadPath(p *pick, name string, index int) (string, bool) {
	if name == "" || !utf8.ValidString(name) || strings.ContainsAny(name, "\x00\\") {
		return "", false
	}
	clean := strings.TrimPrefix(path.Clean("/"+name), "/")
	if clean == "" || clean != name {
		return "", false
	}
	parts := strings.Split(clean, "/")
	if slices.ContainsFunc(parts, func(s string) bool { return len(s) > 255 }) {
		return "", false
	}
	if p.dir {
		return filepath.Join(p.id, clean), len(parts) > 1
	}
	if p.flat {
		return filepath.Join(p.id, p.flatName(clean, index)), len(parts) == 1 && index >= 0 && (index == 0 || p.multiple)
	}
	return filepath.Join(p.id, strconv.Itoa(index), clean), len(parts) == 1 && index >= 0 && (index == 0 || p.multiple)
}

var badAppName = regexp.MustCompile(`[<>:"/\\|?*\x00-\x1f]`)

// flatName은 한 폴더에 모아도 겹치지 않고 Windows에서도 쓸 수 있는 이름을 정한다.
func (p *pick) flatName(name string, index int) string {
	if n, ok := p.names[index]; ok {
		return n
	}
	name = strings.TrimRight(badAppName.ReplaceAllString(name, "_"), ". ")
	if name == "" {
		name = "file"
	}
	ext := filepath.Ext(name)
	out := name
	for i := 1; ; i++ {
		used := false
		for _, n := range p.names {
			used = used || strings.EqualFold(n, out)
		}
		if !used {
			break
		}
		out = fmt.Sprintf("%s (%d)%s", strings.TrimSuffix(name, ext), i, ext)
	}
	p.names[index] = out
	return out
}

func (f *Files) put(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	index, err1 := strconv.Atoi(q.Get("i"))
	off, err2 := strconv.ParseInt(q.Get("off"), 10, 64)
	f.mu.Lock()
	p := f.picks[r.PathValue("id")]
	if p == nil {
		f.mu.Unlock()
		http.NotFound(w, r)
		return
	}
	rel, ok := uploadPath(p, q.Get("name"), index)
	have, known := p.sizes[rel]
	if err1 != nil || err2 != nil || !ok || off < 0 || off > have {
		f.mu.Unlock()
		reply(w, 400, map[string]any{"error": "name"})
		return
	}
	p.touched = time.Now()
	if !known {
		p.paths = append(p.paths, rel)
	}
	p.sizes[rel] = off
	f.mu.Unlock()

	n, err := f.write(filepath.Join(f.up, rel), off, http.MaxBytesReader(w, r.Body, maxChunk))
	f.mu.Lock()
	p.touched = time.Now()
	if err == nil {
		p.sizes[rel] = off + n
	}
	gone := f.picks[p.id] != p
	if gone {
		os.RemoveAll(filepath.Join(f.up, p.id))
	}
	f.mu.Unlock()
	switch {
	case gone:
		http.NotFound(w, r)
	case errors.Is(err, syscall.ENOSPC):
		reply(w, 507, map[string]any{"error": "space"})
	case err != nil:
		reply(w, 500, map[string]any{"error": "write"})
	default:
		reply(w, 200, map[string]any{"ok": true})
	}
}

func (f *Files) write(file string, off int64, body io.Reader) (int64, error) {
	var fs syscall.Statfs_t
	if syscall.Statfs(f.up, &fs) == nil && fs.Bavail*uint64(fs.Bsize) < minFree {
		return 0, syscall.ENOSPC
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o750); err != nil {
		return 0, err
	}
	out, err := os.OpenFile(file, os.O_CREATE|os.O_WRONLY, 0o640) // Chrome은 읽기만 한다
	if err != nil {
		return 0, err
	}
	defer out.Close()
	// 실패한 조각을 다시 보내면 그 자리부터 덮어쓴다.
	if err := out.Truncate(off); err != nil {
		return 0, err
	}
	if _, err := out.Seek(off, io.SeekStart); err != nil {
		return 0, err
	}
	return io.Copy(out, body)
}

func (f *Files) end(w http.ResponseWriter, r *http.Request) {
	var b struct {
		OK   bool  `json:"ok"`
		Here bool  `json:"here"` // 서버에 있는 파일을 앱의 창에서 고른다
		Size int64 `json:"size"`
	}
	json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&b)
	f.mu.Lock()
	defer f.mu.Unlock()
	p := f.picks[r.PathValue("id")]
	if p == nil {
		http.NotFound(w, r)
		return
	}
	if b.Here && f.app != nil {
		answer := p.answer
		p.answer = func([]string, bool) { answer(nil, true) }
	}
	if !b.OK || len(p.paths) == 0 {
		f.finish(p, nil)
		reply(w, 200, map[string]any{"ok": true})
		return
	}
	var total int64
	for _, n := range p.sizes {
		total += n
	}
	if total != b.Size {
		reply(w, 409, map[string]any{"error": "size"})
		return
	}
	var out []string
	for _, rel := range p.paths {
		if p.dir { // 고른 폴더 하나만 넘긴다
			rel = filepath.Join(p.id, strings.Split(rel, "/")[1])
		}
		if full := filepath.Join(f.up, rel); !slices.Contains(out, full) {
			out = append(out, full)
		}
	}
	log.Printf(tr("파일 업로드 (%s, %d개, %s)", "Files uploaded (%s, %d, %s)"), r.Header.Get(headWho), len(p.paths), fileSize(total))
	f.finish(p, out)
	reply(w, 200, map[string]any{"ok": true})
}

func fileURI(p string) string { return (&url.URL{Scheme: "file", Path: p}).String() }

/* ---------- 저장 위치 ---------- */

var badName = regexp.MustCompile(`[/\x00-\x1f]`)

// saveName은 "다른 이름으로 저장"에 쓸 겹치지 않는 이름을 정한다.
func (f *Files) saveName(name string) string {
	if f.app != nil { // 앱은 다 저장할 때까지 옆 폴더에 둔다(appfiles.go)
		return freeName(name, filepath.Join(filepath.Dir(f.down), "save"), f.down)
	}
	return freeName(name, f.down)
}

// freeName은 여러 폴더 어디에도 없는 이름을 골라 첫 번째 폴더의 경로로 돌려준다.
func freeName(name string, dirs ...string) string {
	name = strings.TrimLeft(badName.ReplaceAllString(name, "_"), ".")
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	if stem == "" {
		stem = "download"
	}
	for len(stem)+len(ext) > 200 && stem != "" {
		_, n := utf8.DecodeLastRuneInString(stem)
		stem = stem[:len(stem)-n]
	}
	for i := 0; ; i++ {
		out := stem + ext
		if i > 0 {
			out = fmt.Sprintf("%s (%d)%s", stem, i, ext)
		}
		if !slices.ContainsFunc(dirs, func(d string) bool { _, err := os.Lstat(filepath.Join(d, out)); return err == nil }) {
			return filepath.Join(dirs[0], out)
		}
	}
}
