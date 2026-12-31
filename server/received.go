package main

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// 카카오톡은 받은 파일을 문서 폴더 안의 자기 폴더에 쌓아 둔다. 내 PC로 보낸 뒤에도 서버에 남으므로
// 사용자가 메뉴에서 폴더를 열거나 한꺼번에 지울 수 있게 한다.

type received struct {
	docs string
	sent func(path string) bool // 내 PC로 넘긴 파일인지. 넘기지 않은 파일은 지우지 않는다
	busy func(files map[string]bool) map[string]bool
}

func newReceived(home string, v *saver) *received {
	r := &received{filepath.Join(wineHome(home), "Documents"), func(string) bool { return true }, writing}
	if v != nil {
		r.sent = v.passed
	}
	return r
}

func wineHome(home string) string {
	return filepath.Join(home, ".wine/drive_c/users", os.Getenv("USER"))
}

// dirs는 카카오톡이 만든 폴더만 고른다. 문서 폴더에 사용자가 따로 저장한 것은 건드리지 않는다.
func (r *received) dirs() (out []string) {
	es, _ := os.ReadDir(r.docs)
	for _, e := range es {
		if e.IsDir() && (strings.Contains(e.Name(), "카카오톡") || strings.Contains(strings.ToLower(e.Name()), "kakaotalk")) {
			out = append(out, filepath.Join(r.docs, e.Name()))
		}
	}
	return out
}

func (r *received) folder() string {
	if d := r.dirs(); len(d) > 0 {
		return d[0]
	}
	return r.docs
}

func (r *received) files() map[string]int64 {
	out := map[string]int64{}
	for _, dir := range r.dirs() {
		filepath.WalkDir(dir, func(p string, e fs.DirEntry, err error) error {
			if err != nil || e.IsDir() {
				return nil
			}
			if st, err := e.Info(); err == nil && st.Mode().IsRegular() && !skipSaved(e.Name()) && r.sent(p) {
				out[p] = st.Size()
			}
			return nil
		})
	}
	return out
}

// count는 지울 수 있는 파일의 수와 크기를 알려 준다.
func (r *received) count() string {
	var size int64
	all := r.files()
	for _, n := range all {
		size += n
	}
	return fmt.Sprintf("%d %d", len(all), size)
}

func (r *received) clear() (n int) {
	all := map[string]bool{}
	for p := range r.files() {
		all[p] = true
	}
	busy := r.busy(all)
	for p := range all {
		if !busy[p] && os.Remove(p) == nil {
			n++
		}
	}
	return n
}
