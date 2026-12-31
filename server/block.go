package main

import (
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"sort"
	"time"
)

const (
	maxCodeFails = 10             // 한 계정의 인증 번호를 이만큼 틀리면 주소와 상관없이 잠근다
	maxFails     = 5              // 이만큼 틀리면 관리자가 풀어 줄 때까지 막는다
	failMemory   = 24 * time.Hour // 막히기 전의 실패는 이 시간이 지나면 잊는다
	maxTracked   = 20000
)

type failure struct {
	Count   int         `json:"count"`
	By      map[int]int `json:"by,omitempty"` // 계정마다 틀린 횟수. 없는 아이디는 0
	Last    time.Time   `json:"last"`
	Blocked bool        `json:"blocked,omitempty"`
}

// ipKey는 차단 단위다. IPv6는 한 사람이 주소를 얼마든지 바꿀 수 있어 /64로 묶는다.
func ipKey(s string) string {
	ip := net.ParseIP(s)
	if ip == nil {
		return "unknown"
	}
	if v4 := ip.To4(); v4 != nil {
		return v4.String()
	}
	return ip.Mask(net.CIDRMask(64, 128)).String() + "/64"
}

// loadFails는 다시 시작해도 차단이 풀리지 않게 저장해 둔 목록을 읽는다.
func (a *Auth) loadFails() {
	b, err := os.ReadFile(a.failFile)
	if err != nil {
		return
	}
	if err := json.Unmarshal(b, &a.fails); err != nil || a.fails == nil {
		log.Printf(tr("차단 목록을 읽지 못해 새로 시작합니다: %v", "Could not read the block list, starting a new one: %v"), err)
		a.fails = map[string]*failure{}
	}
}

// forget과 save는 a.mu를 잡고 부른다.
func (a *Auth) forget() {
	for k, f := range a.fails {
		if !f.Blocked && time.Since(f.Last) > failMemory {
			delete(a.fails, k)
		}
	}
}

func (a *Auth) save() {
	if a.failFile == "" {
		return
	}
	b, _ := json.Marshal(a.fails)
	if err := writeFile(a.failFile, b); err != nil {
		log.Printf(tr("차단 목록을 저장하지 못했습니다: %v", "Could not save the block list: %v"), err)
	}
}

// fail은 틀린 로그인을 세고, 남은 기회를 돌려준다. a.mu를 잡고 부른다.
func (a *Auth) fail(key string, limit, uid int) int {
	f := a.fails[key]
	if f == nil || (!f.Blocked && time.Since(f.Last) > failMemory) {
		if len(a.fails) >= maxTracked {
			a.forget()
		}
		f = &failure{}
		a.fails[key] = f
	}
	f.Count++
	if f.By == nil {
		f.By = map[int]int{}
	}
	f.By[uid]++
	f.Last = time.Now()
	f.Blocked = f.Count >= limit
	a.save()
	return max(limit-f.Count, 0)
}

// forgive는 로그인에 성공한 계정이 틀렸던 횟수만 지운다. 모두 지우면 계정 하나를 가진 사람이
// 자기 계정으로 로그인해 가며 다른 계정의 비밀번호를 끝없이 맞혀 볼 수 있다. a.mu를 잡고 부른다.
func (a *Auth) forgive(key, otp string, uid int) {
	f := a.fails[key]
	if f == nil && a.fails[otp] == nil {
		return
	}
	delete(a.fails, otp)
	if f != nil {
		f.Count -= f.By[uid]
		delete(f.By, uid)
		if f.Count <= 0 || !a.users.many() { // 계정이 하나면 노릴 다른 계정이 없다
			delete(a.fails, key)
		}
	}
	a.save()
}

func (a *Auth) unlock(key string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.fails[key] != nil {
		delete(a.fails, key)
		a.save()
	}
}

func (a *Auth) blockedList(w http.ResponseWriter, _ *http.Request) {
	a.mu.Lock()
	defer a.mu.Unlock()
	var lines []string
	for k, f := range a.fails {
		if f.Blocked {
			lines = append(lines, fmt.Sprintf("%s  %s", f.Last.Format("2006-01-02 15:04:05"), k))
		}
	}
	sort.Strings(lines)
	for _, l := range lines {
		fmt.Fprintln(w, l)
	}
}

func (a *Auth) unblock(w http.ResponseWriter, r *http.Request) {
	who := r.URL.Query().Get("ip")
	a.mu.Lock()
	defer a.mu.Unlock()
	var freed []string
	for k, f := range a.fails {
		if who == "all" && f.Blocked || who != "all" && (k == who || net.ParseIP(who) != nil && k == ipKey(who)) {
			freed = append(freed, k)
			delete(a.fails, k)
		}
	}
	if len(freed) == 0 {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	a.save()
	sort.Strings(freed)
	for _, k := range freed {
		log.Printf(tr("차단 해제 (%s)", "Unblocked (%s)"), k)
		fmt.Fprintln(w, k)
	}
}
