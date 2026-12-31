package main

import (
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// 계정마다 리눅스 사용자를 따로 써서 서로의 Chrome 데이터를 읽을 수 없게 한다.
const (
	ownerUID  = 64001 // 설정 파일의 비밀번호로 들어오는 기본 계정
	firstUID  = 64100
	lastUID   = 64999
	ownerName = "admin" // LOGIN_USER를 정하지 않았을 때 기본 계정의 아이디
	minPass   = 8
)

type account struct {
	Name string `json:"name"`
	UID  int    `json:"uid"`
	Hash string `json:"hash"`
	TOTP string `json:"totp,omitempty"`
}

type userFile struct {
	Owner struct {
		TOTP string `json:"totp,omitempty"`
	} `json:"owner"`
	Accounts []account `json:"accounts"`
	Next     int       `json:"next"` // 지운 계정의 번호는 다시 쓰지 않는다
}

func usersPath(dataDir string) string { return filepath.Join(dataDir, "auth", "users.json") }

func readUsers(path string) (f userFile, err error) {
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return userFile{Next: firstUID}, nil
	}
	if err == nil {
		err = json.Unmarshal(b, &f)
	}
	f.Next = max(f.Next, firstUID)
	return f, err
}

// Users는 계정 목록이다. 비밀번호는 되돌릴 수 없는 값으로만 저장한다.
type Users struct {
	cfg     *Config
	mu      sync.Mutex
	path    string // 비어 있으면 저장하지 않는다
	file    userFile
	pending map[string]string // 등록 중인 2단계 인증 키. 번호를 확인한 뒤에 저장한다
	used    map[int]int64     // 마지막으로 쓴 인증 번호의 시각. 같은 번호를 두 번 받지 않는다
	hashing chan struct{}     // 비밀번호 확인이 CPU를 다 쓰지 않게 동시에 둘까지만 한다
}

func newUsers(cfg *Config, path string) (*Users, error) {
	u := &Users{cfg: cfg, path: path, pending: map[string]string{}, used: map[int]int64{}, hashing: make(chan struct{}, 2)}
	u.file.Next = firstUID
	if path == "" {
		return u, nil
	}
	var err error
	u.file, err = readUsers(path)
	return u, err
}

func (u *Users) owner() string {
	if u.cfg.Username != "" {
		return u.cfg.Username
	}
	return ownerName
}

// find는 아이디로 계정을 찾는다. u.mu를 잡고 부른다.
func (u *Users) find(name string) (account, bool) {
	name = strings.TrimSpace(name)
	if equal(name, u.owner()) || name == "" && u.cfg.Username == "" {
		return account{Name: u.owner(), UID: ownerUID, TOTP: u.file.Owner.TOTP}, true
	}
	for _, a := range u.file.Accounts {
		if a.Name == strings.ToLower(name) {
			return a, true
		}
	}
	return account{}, false
}

func (u *Users) get(name string) (account, bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.find(name)
}

func (u *Users) list() []account {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]account{{Name: u.owner(), UID: ownerUID, TOTP: u.file.Owner.TOTP}}, u.file.Accounts...)
}

func (u *Users) many() bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	return len(u.file.Accounts) > 0
}

// check는 아이디와 비밀번호를 확인한다. 없는 아이디도 같은 시간이 걸리게 해 있는지 알 수 없게 한다.
func (u *Users) check(name, password string) (account, bool) {
	a, found := u.get(name)
	owner := found && a.UID == ownerUID
	if !u.many() {
		return a, owner && equal(password, u.cfg.Password)
	}
	// 기본 계정이든 없는 아이디든 같은 계산을 해서, 걸린 시간으로 어떤 아이디가 있는지 알 수 없게 한다.
	u.hashing <- struct{}{}
	defer func() { <-u.hashing }()
	hash := a.Hash
	if !found || owner {
		hash = dummyHash
	}
	good := checkHash(hash, password)
	if owner {
		return a, equal(password, u.cfg.Password)
	}
	return a, good && found
}

var nameOK = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,31}$`)

// 관리 명령은 이 짧은 말을 받아 사용자의 언어로 바꿔 보여 준다.
var (
	errName    = errors.New("name")
	errExists  = errors.New("exists")
	errMissing = errors.New("missing")
	errShort   = errors.New("short")
	errOwner   = errors.New("owner")
	errCode    = errors.New("code")
	errFull    = errors.New("full")
	errSave    = errors.New("save")
)

// save는 u.mu를 잡고 부른다.
func (u *Users) save(f userFile) error {
	if u.path != "" {
		b, _ := json.MarshalIndent(f, "", "  ")
		if err := writeFile(u.path, b); err != nil {
			log.Printf(tr("계정 정보를 저장하지 못했습니다: %v", "Could not save the accounts: %v"), err)
			return errSave
		}
	}
	u.file = f
	return nil
}

func writeFile(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(path+".tmp", b, 0o600); err != nil {
		return err
	}
	return os.Rename(path+".tmp", path)
}

// edit은 계정 목록의 복사본을 고쳐 저장한다. 저장하지 못하면 아무것도 바뀌지 않는다.
func (u *Users) edit(fn func(f *userFile) error) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	f := u.file
	f.Accounts = slices.Clone(f.Accounts)
	if err := fn(&f); err != nil {
		return err
	}
	return u.save(f)
}

func (u *Users) add(name, password string) error {
	if !nameOK.MatchString(name) {
		return errName
	}
	if len(password) < minPass {
		return errShort
	}
	hash := hashPassword(password)
	return u.edit(func(f *userFile) error {
		if _, found := u.find(name); found || name == ownerName || strings.EqualFold(name, u.owner()) {
			return errExists
		}
		if f.Next > lastUID {
			return errFull
		}
		f.Accounts = append(f.Accounts, account{Name: name, UID: f.Next, Hash: hash})
		f.Next++
		return nil
	})
}

func (f *userFile) index(name string) int {
	return slices.IndexFunc(f.Accounts, func(a account) bool { return a.Name == strings.ToLower(name) })
}

func (u *Users) remove(name string) error {
	if a, found := u.get(name); found && a.UID == ownerUID {
		return errOwner
	}
	return u.edit(func(f *userFile) error {
		i := f.index(name)
		if i < 0 {
			return errMissing
		}
		f.Accounts = slices.Delete(f.Accounts, i, i+1)
		return nil
	})
}

func (u *Users) setPassword(name, password string) error {
	if a, found := u.get(name); found && a.UID == ownerUID {
		return errOwner // 설정 파일에서 바꾼다
	}
	if len(password) < minPass {
		return errShort
	}
	hash := hashPassword(password)
	return u.edit(func(f *userFile) error {
		i := f.index(name)
		if i < 0 {
			return errMissing
		}
		f.Accounts[i].Hash = hash
		return nil
	})
}

func (u *Users) setTOTP(uid int, secret string) error {
	return u.edit(func(f *userFile) error {
		if uid == ownerUID {
			f.Owner.TOTP = secret
			return nil
		}
		for i := range f.Accounts {
			if f.Accounts[i].UID == uid {
				f.Accounts[i].TOTP = secret
				return nil
			}
		}
		return errMissing
	})
}

/* ---------- 비밀번호 ---------- */

const hashRounds = 600_000

var dummyHash = "pbkdf2-sha256$" + strconv.Itoa(hashRounds) + "$AAAAAAAAAAAAAAAAAAAAAA$AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"

func hashPassword(password string) string {
	salt := make([]byte, 16)
	rand.Read(salt)
	key, err := pbkdf2.Key(sha256.New, password, salt, hashRounds, 32)
	if err != nil {
		log.Fatal(err)
	}
	b := base64.RawStdEncoding
	return fmt.Sprintf("pbkdf2-sha256$%d$%s$%s", hashRounds, b.EncodeToString(salt), b.EncodeToString(key))
}

func checkHash(hash, password string) bool {
	p := strings.Split(hash, "$")
	if len(p) != 4 || p[0] != "pbkdf2-sha256" {
		return false
	}
	rounds, err := strconv.Atoi(p[1])
	salt, err2 := base64.RawStdEncoding.DecodeString(p[2])
	want, err3 := base64.RawStdEncoding.DecodeString(p[3])
	if err != nil || err2 != nil || err3 != nil || rounds < 1 || len(want) != 32 {
		return false
	}
	key, err := pbkdf2.Key(sha256.New, password, salt, rounds, len(want))
	return err == nil && subtle.ConstantTimeCompare(key, want) == 1
}

/* ---------- 2단계 인증 (Google OTP 등, RFC 6238) ---------- */

const totpStep = 30 // 초

var b32 = base32.StdEncoding.WithPadding(base32.NoPadding)

func newTOTP() string {
	b := make([]byte, 20)
	rand.Read(b)
	return b32.EncodeToString(b)
}

func totpCode(secret string, step int64) string {
	key, err := b32.DecodeString(secret)
	if err != nil || len(key) == 0 {
		return ""
	}
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], uint64(step))
	h := hmac.New(sha1.New, key)
	h.Write(msg[:])
	sum := h.Sum(nil)
	at := sum[len(sum)-1] & 15
	return fmt.Sprintf("%06d", (binary.BigEndian.Uint32(sum[at:])&0x7fffffff)%1_000_000)
}

// matchTOTP는 휴대폰 시계가 30초쯤 어긋나도 받아 준다. last보다 새 번호만 받는다.
func matchTOTP(secret, code string, now time.Time, last int64) (int64, bool) {
	code = strings.ReplaceAll(strings.TrimSpace(code), " ", "")
	for d := int64(-1); d <= 1; d++ {
		step := now.Unix()/totpStep + d
		if want := totpCode(secret, step); want != "" && step > last && subtle.ConstantTimeCompare([]byte(want), []byte(code)) == 1 {
			return step, true
		}
	}
	return 0, false
}

func (u *Users) useCode(uid int, secret, code string) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	step, ok := matchTOTP(secret, code, time.Now(), u.used[uid])
	if ok {
		u.used[uid] = step
	}
	return ok
}

// startTOTP는 등록할 키를 만든다. 인증 앱에 나온 번호를 확인하기 전에는 켜지지 않는다.
func (u *Users) startTOTP(name, host string) (link string, err error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	a, found := u.find(name)
	if !found {
		return "", errMissing
	}
	secret := newTOTP()
	u.pending[a.Name] = secret
	label := a.Name
	if host != "" {
		label += "@" + host
	}
	const issuer = "Remote Browser"
	return "otpauth://totp/" + url.PathEscape(issuer+":"+label) + "?secret=" + secret + "&issuer=" + url.PathEscape(issuer), nil
}

func (u *Users) confirmTOTP(name, code string) (int, error) {
	u.mu.Lock()
	a, found := u.find(name)
	secret := u.pending[a.Name]
	u.mu.Unlock()
	if !found || secret == "" {
		return 0, errMissing
	}
	// 새 키이므로 예전 키로 쓴 번호의 시각과 비교하지 않는다.
	step, ok := matchTOTP(secret, code, time.Now(), 0)
	if !ok {
		return 0, errCode
	}
	if err := u.setTOTP(a.UID, secret); err != nil {
		return 0, err
	}
	u.mu.Lock()
	u.used[a.UID] = step
	delete(u.pending, a.Name)
	u.mu.Unlock()
	return a.UID, nil
}
