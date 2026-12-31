package main

import (
	"bufio"
	"fmt"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// 감독(supervisor)은 root로 남아 문지기와 계정마다의 프로세스를 정해진 사용자로 띄운다. 밖에서 오는
// 연결은 받지 않고, 문지기가 저장한 계정 목록에서 번호만 읽는다. root가 아니면 기본 계정만 띄운다.
type supervisor struct {
	root    bool
	dataDir string
	mu      sync.Mutex
	stop    bool
	kids    map[int]*kid
	gate    *exec.Cmd
	fail    chan struct{}
}

type kid struct {
	cmd  *exec.Cmd
	quit bool
	done chan struct{}
}

func accountDir(dataDir string, uid int) string {
	return filepath.Join(dataDir, "users", strconv.Itoa(uid))
}

// 비밀번호와 키는 문지기에게만 준다.
var secretEnv = []string{"PASSWORD", "PASSWORD_FILE", "LOGIN_USER", "TURN_KEY_ID", "TURN_KEY_API_TOKEN", "TLS_CERT", "TLS_KEY"}

func cleanEnv(set map[string]string, drop ...string) []string {
	var out []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if _, ok := set[k]; !ok && !slices.Contains(drop, k) {
			out = append(out, kv)
		}
	}
	for k, v := range set {
		out = append(out, k+"="+v)
	}
	return out
}

func (s *supervisor) command(uid int, groups, mode string) *exec.Cmd {
	self, err := os.Executable()
	if err != nil {
		log.Fatal(err)
	}
	var cmd *exec.Cmd
	if s.root {
		id := strconv.Itoa(uid)
		cmd = exec.Command("setpriv", "--reuid="+id, "--regid="+id, "--groups="+groups, "--inh-caps=-all", "--bounding-set=-all", "--no-new-privs", self, mode)
	} else {
		cmd = exec.Command(self, mode)
	}
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd
}

func must(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

// folder는 계정이 쓸 폴더를 만든다. 상위 폴더는 root의 것이라 계정이 바꿔치기할 수 없다.
func folder(path string, mode os.FileMode, uid, gid int) {
	must(os.MkdirAll(path, 0o711))
	must(os.Chown(path, uid, gid))
	must(os.Chmod(path, mode))
}

// login은 번호에 이름을 붙인다. Chrome과 PulseAudio는 이름이 없는 사용자로는 제대로 돌지 않는다.
func login(uid int, home string) {
	name := fmt.Sprintf("u%d", uid)
	for file, line := range map[string]string{
		"/etc/passwd": fmt.Sprintf("%s:x:%d:%d::%s:/usr/sbin/nologin\n", name, uid, uid, home),
		"/etc/group":  fmt.Sprintf("%s:x:%d:\n", name, uid),
	} {
		b, err := os.ReadFile(file)
		must(err)
		if strings.Contains("\n"+string(b), "\n"+name+":") {
			continue
		}
		f, err := os.OpenFile(file, os.O_APPEND|os.O_WRONLY, 0)
		must(err)
		_, err = f.WriteString(line)
		must(err)
		f.Close()
	}
}

const gateUID = 64000

// 누구나 쓸 수 있는 /tmp에 두면 다른 계정이 먼저 만들어 가로챌 수 있다.
func runtimeDir(uid int) string { return filepath.Join(runDir(), fmt.Sprintf("u%d", uid)) }

func (s *supervisor) worker(a account) *exec.Cmd {
	set := map[string]string{"RB_RUN": runDir(), "CHROME_DIR": filepath.Join(s.dataDir, "chrome")}
	drop := append([]string{}, secretEnv...)
	groups := strconv.Itoa(a.UID)
	if s.root {
		home, runtime := fmt.Sprintf("/home/u%d", a.UID), runtimeDir(a.UID)
		login(a.UID, home)
		data := s.dataDir
		if a.UID != ownerUID {
			data = accountDir(s.dataDir, a.UID)
			folder(data, 0o700, a.UID, a.UID)
			set["DISPLAY"] = fmt.Sprintf(":%d", 100+a.UID-firstUID)
			set["RB_ACCOUNT"] = a.Name
			drop = append(drop, "APPS_READY")
		}
		for _, d := range []string{"profile", "transfer"} {
			if a.UID == ownerUID { // 상위 폴더를 문지기가 갖고 있어 계정이 직접 만들 수 없다
				folder(filepath.Join(data, d), 0o700, a.UID, a.UID)
			}
		}
		folder(home, 0o700, a.UID, a.UID)
		os.RemoveAll(runtime)
		folder(runtime, 0o700, a.UID, a.UID)
		folder(workerDir(a.UID), 0o2710, a.UID, gateUID)
		must(os.Chmod(workerDir(a.UID), 0o710|os.ModeSetgid))
		set["DATA_DIR"], set["HOME"], set["XDG_RUNTIME_DIR"] = data, home, runtime
		if g := os.Getenv("RB_GROUPS"); g != "" {
			groups += "," + g
		}
	} else {
		must(os.MkdirAll(workerDir(a.UID), 0o700))
	}
	set["RB_UID"] = strconv.Itoa(a.UID)
	cmd := s.command(a.UID, groups, "worker")
	cmd.Env = cleanEnv(set, drop...)
	return cmd
}

// sweep은 계정의 프로세스가 끝난 뒤 남은 Chrome, 가상 화면 등을 정리한다.
func (s *supervisor) sweep(uid int) {
	if !s.root {
		return
	}
	for range 20 {
		found := false
		dirs, _ := filepath.Glob("/proc/[0-9]*")
		for _, d := range dirs {
			st, err := os.Stat(d)
			if err != nil || int(st.Sys().(*syscall.Stat_t).Uid) != uid {
				continue
			}
			if b, _ := os.ReadFile(d + "/cmdline"); len(b) == 0 {
				continue // 이미 끝났다
			}
			pid, _ := strconv.Atoi(filepath.Base(d))
			syscall.Kill(pid, syscall.SIGKILL)
			found = true
		}
		if !found {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func (s *supervisor) run(a account) {
	k := &kid{done: make(chan struct{})}
	s.kids[a.UID] = k
	go func() {
		defer close(k.done)
		for {
			start := time.Now()
			s.mu.Lock()
			if s.stop || k.quit {
				s.mu.Unlock()
				return
			}
			k.cmd = s.worker(a)
			err := k.cmd.Start()
			s.mu.Unlock()
			must(err)
			err = k.cmd.Wait()
			s.mu.Lock()
			quit := s.stop || k.quit
			s.mu.Unlock()
			if quit {
				return
			}
			if a.UID == ownerUID { // 전처럼 컨테이너를 통째로 다시 시작하게 한다
				s.fail <- struct{}{}
				return
			}
			log.Printf(tr("%s 계정의 브라우저가 종료되어 다시 시작합니다 (%v)", "The browser of %s exited, restarting (%v)"), a.Name, err)
			s.sweep(a.UID)
			if time.Since(start) < 5*time.Second {
				time.Sleep(2 * time.Second)
			}
		}
	}()
}

func (k *kid) end(wait time.Duration) {
	if k.cmd != nil && k.cmd.Process != nil {
		k.cmd.Process.Signal(syscall.SIGTERM)
	}
	select {
	case <-k.done:
	case <-time.After(wait):
		if k.cmd != nil && k.cmd.Process != nil {
			k.cmd.Process.Kill()
			<-k.done
		}
	}
}

// sync는 계정 목록에 맞춰 프로세스를 띄우고, 지운 계정의 데이터를 지운다.
func (s *supervisor) sync() {
	list := []account{{Name: "", UID: ownerUID}}
	if s.root {
		f, err := readUsers(usersPath(s.dataDir))
		if err != nil {
			log.Printf(tr("계정 정보를 읽지 못했습니다: %v", "Could not read the accounts: %v"), err)
			return
		}
		for _, a := range f.Accounts {
			if a.UID >= firstUID && a.UID <= lastUID && nameOK.MatchString(a.Name) && !slices.ContainsFunc(list, func(o account) bool { return o.UID == a.UID }) {
				list = append(list, a)
			}
		}
	}
	alive := func(uid int) bool { return slices.ContainsFunc(list, func(a account) bool { return a.UID == uid }) }
	s.mu.Lock()
	var old []int
	for uid, k := range s.kids {
		if !alive(uid) {
			k.quit = true
			old = append(old, uid)
		}
	}
	s.mu.Unlock()
	for _, uid := range old {
		s.kids[uid].end(10 * time.Second)
		s.sweep(uid)
		os.RemoveAll(workerDir(uid))
		os.RemoveAll(runtimeDir(uid))
		os.RemoveAll(fmt.Sprintf("/home/u%d", uid))
		delete(s.kids, uid)
	}
	if s.root {
		dirs, _ := os.ReadDir(filepath.Join(s.dataDir, "users"))
		for _, d := range dirs {
			if uid, err := strconv.Atoi(d.Name()); err == nil && uid >= firstUID && uid <= lastUID && !alive(uid) {
				must(os.RemoveAll(accountDir(s.dataDir, uid)))
			}
		}
	}
	for _, a := range list {
		if s.kids[a.UID] == nil {
			s.run(a)
		}
	}
}

func supervise() {
	s := &supervisor{root: os.Getuid() == 0, dataDir: env("DATA_DIR", "/data"), kids: map[int]*kid{}, fail: make(chan struct{}, 2)}
	os.RemoveAll(runDir())
	must(os.MkdirAll(runDir(), 0o711))
	must(os.Chmod(runDir(), 0o711))
	// 인코더 속도는 기본 계정이 한 번만 재고 나머지는 그 결과를 읽는다.
	must(os.WriteFile(encoderFile(), nil, 0o644))
	set := map[string]string{"RB_RUN": runDir()}
	groups := strconv.Itoa(gateUID)
	var changed *os.File
	if s.root {
		folder(filepath.Join(s.dataDir, "users"), 0o711, 0, 0)
		must(os.Chown(encoderFile(), ownerUID, ownerUID))
		for _, d := range []string{"auth", "tls"} {
			folder(filepath.Join(s.dataDir, d), 0o700, gateUID, gateUID)
		}
		set["RB_NOTIFY"] = "3"
	}
	s.gate = s.command(gateUID, groups, "gate")
	s.gate.Env = cleanEnv(set)
	if s.root {
		r, w, err := os.Pipe()
		must(err)
		s.gate.ExtraFiles = []*os.File{w}
		changed = r
		defer w.Close()
	}
	must(s.gate.Start())
	go func() {
		s.gate.Wait()
		s.fail <- struct{}{}
	}()
	s.sync()
	news := make(chan struct{})
	if changed != nil {
		go func() {
			for in := bufio.NewScanner(changed); in.Scan(); {
				news <- struct{}{}
			}
		}()
	}

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGTERM, syscall.SIGINT)
	code := 0
loop:
	for {
		select {
		case <-news:
			s.sync()
		case <-sig:
			log.Print(tr("종료 중...", "Shutting down..."))
			break loop
		case <-s.fail:
			code = 1
			break loop
		}
	}
	s.mu.Lock()
	s.stop = true
	s.mu.Unlock()
	var wg sync.WaitGroup
	for _, k := range s.kids {
		wg.Add(1)
		go func() { defer wg.Done(); k.end(11 * time.Second) }()
	}
	wg.Wait()
	s.gate.Process.Signal(syscall.SIGTERM)
	os.Exit(code)
}
