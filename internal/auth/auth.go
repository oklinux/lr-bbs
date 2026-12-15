package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"lr-bbs/internal/model"
)

const iter = 120000

var ErrBadCredential = errors.New("用户名或密码错误")

type Service struct {
	DB          *sql.DB
	Key         []byte
	DevGroup    int64
	EditorGroup int64
	SessionTTL  time.Duration
}

func pbkdf2SHA256(password, salt []byte, iterN, keyLen int) []byte {
	h := sha256.New
	prf := hmac.New(h, password)
	hashLen := prf.Size()
	numBlocks := (keyLen + hashLen - 1) / hashLen
	var buf [4]byte
	dk := make([]byte, 0, numBlocks*hashLen)
	U := make([]byte, hashLen)
	for block := 1; block <= numBlocks; block++ {
		prf.Reset()
		prf.Write(salt)
		buf[0] = byte(block >> 24)
		buf[1] = byte(block >> 16)
		buf[2] = byte(block >> 8)
		buf[3] = byte(block)
		prf.Write(buf[:4])
		dk = prf.Sum(dk)
		T := dk[len(dk)-hashLen:]
		copy(U, T)
		for n := 2; n <= iterN; n++ {
			prf.Reset()
			prf.Write(U)
			U = U[:0]
			U = prf.Sum(U)
			for x := range U {
				T[x] ^= U[x]
			}
		}
	}
	return dk[:keyLen]
}

func HashPassword(pw string) (hash, salt string) {
	s := make([]byte, 16)
	rand.Read(s)
	dk := pbkdf2SHA256([]byte(pw), s, iter, 32)
	return hex.EncodeToString(dk), hex.EncodeToString(s)
}

func VerifyPassword(pw, hash, salt string) bool {
	s, err := hex.DecodeString(salt)
	if err != nil {
		return false
	}
	dk := pbkdf2SHA256([]byte(pw), s, iter, 32)
	want, err := hex.DecodeString(hash)
	if err != nil || len(want) != len(dk) {
		return false
	}
	return subtle.ConstantTimeCompare(dk, want) == 1
}

func (s *Service) CreateUser(username, email, password string, groupID int64) (*model.User, error) {
	username = strings.TrimSpace(username)
	if len(username) < 2 || len(username) > 24 {
		return nil, errors.New("用户名需 2–24 个字符")
	}
	if len(password) < 6 {
		return nil, errors.New("密码至少 6 位")
	}
	hash, salt := HashPassword(password)
	now := time.Now().Unix()
	res, err := s.DB.Exec(`INSERT INTO users(username,email,pass_hash,salt,group_id,status,created_at,last_seen_at) VALUES(?,?,?,?,?,?,?,?)`,
		username, email, hash, salt, groupID, "active", now, now)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return nil, errors.New("用户名已被占用")
		}
		return nil, err
	}
	id, _ := res.LastInsertId()
	return s.UserByID(id)
}

func (s *Service) UserByID(id int64) (*model.User, error) {
	var u model.User
	var g model.Group
	var wiki, blog, staff, verified int
	err := s.DB.QueryRow(`SELECT u.id,u.username,u.email,u.group_id,COALESCE(u.avatar,''),u.status,u.created_at,u.email_verified,
		g.id,g.name,g.title,g.wiki_writable,g.blog_writable,g.is_staff
		FROM users u JOIN groups g ON g.id=u.group_id WHERE u.id=?`, id).
		Scan(&u.ID, &u.Username, &u.Email, &u.GroupID, &u.Avatar, &u.Status, &u.CreatedAt, &verified,
			&g.ID, &g.Name, &g.Title, &wiki, &blog, &staff)
	if err != nil {
		return nil, err
	}
	u.GroupName = g.Title
	u.EmailVerified = verified == 1
	return &u, nil
}

func (s *Service) Group(id int64) (*model.Group, error) {
	var g model.Group
	var wiki, blog, staff int
	err := s.DB.QueryRow(`SELECT id,name,title,wiki_writable,blog_writable,is_staff FROM groups WHERE id=?`, id).
		Scan(&g.ID, &g.Name, &g.Title, &wiki, &blog, &staff)
	if err != nil {
		return nil, err
	}
	g.WikiWritable, g.BlogWritable, g.IsStaff = wiki == 1, blog == 1, staff == 1
	return &g, nil
}

// ErrNoPassword 表示这个账号还没有可用密码（旧站导入的账号就是这种）。
// 单独给一个错误，登录页才能提示用户去重置，而不是笼统说密码错。
var ErrNoPassword = errors.New("这个账号还没有设置密码")

func (s *Service) Authenticate(username, password string) (*model.User, error) {
	var id int64
	var hash, salt, status string
	err := s.DB.QueryRow(`SELECT id,pass_hash,salt,status FROM users WHERE username=?`, username).Scan(&id, &hash, &salt, &status)
	if err != nil {
		return nil, ErrBadCredential
	}
	if status != "active" {
		return nil, ErrBadCredential
	}
	if hash == "" {
		return nil, ErrNoPassword
	}
	if !VerifyPassword(password, hash, salt) {
		return nil, ErrBadCredential
	}
	s.DB.Exec(`UPDATE users SET last_seen_at=? WHERE id=?`, time.Now().Unix(), id)
	return s.UserByID(id)
}

func randHex(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func (s *Service) NewSession(userID int64, ip, ua string) (sid, csrf string, err error) {
	sid, csrf = randHex(16), randHex(16)
	now := time.Now()
	ttl := s.SessionTTL
	if ttl == 0 {
		ttl = 30 * 24 * time.Hour
	}
	_, err = s.DB.Exec(`INSERT INTO sessions(id,user_id,csrf,created_at,expires_at,ip,ua) VALUES(?,?,?,?,?,?,?)`,
		sid, userID, csrf, now.Unix(), now.Add(ttl).Unix(), ip, ua)
	return sid, csrf, err
}

type Session struct {
	User *model.User
	CSRF string
	SID  string
}

func (s *Service) Lookup(sid string) (*Session, error) {
	if sid == "" {
		return nil, errors.New("no session")
	}
	var userID int64
	var csrf string
	var expires int64
	err := s.DB.QueryRow(`SELECT user_id,csrf,expires_at FROM sessions WHERE id=?`, sid).Scan(&userID, &csrf, &expires)
	if err != nil {
		return nil, err
	}
	if expires < time.Now().Unix() {
		s.DB.Exec(`DELETE FROM sessions WHERE id=?`, sid)
		return nil, errors.New("expired")
	}
	u, err := s.UserByID(userID)
	if err != nil {
		return nil, err
	}
	return &Session{User: u, CSRF: csrf, SID: sid}, nil
}

func (s *Service) Destroy(sid string) { s.DB.Exec(`DELETE FROM sessions WHERE id=?`, sid) }

// CanWrite 组判定：Wiki 只放 developer 组，Blog 只放 editor 组，论坛登录即可写。
func (s *Service) CanWrite(u *model.User, typ string) bool {
	if u == nil {
		return false
	}
	g, err := s.Group(u.GroupID)
	if err != nil {
		return false
	}
	switch typ {
	case "wiki":
		return g.WikiWritable
	case "blog":
		return g.BlogWritable
	default:
		return true
	}
}
