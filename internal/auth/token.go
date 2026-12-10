// Package auth 实现两类账号的认证及会话，不向 HTTP 层暴露密码或持久化模型。
package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// AccountType 区分数据库账号、JWT scope 及 Redis 会话命名空间。
type AccountType string

const (
	System       AccountType = "SYS_USER"
	User         AccountType = "USER"
	accessToken              = "access"
	refreshToken             = "refresh"
)

func (a AccountType) scope() string {
	switch a {
	case System:
		return "admin"
	case User:
		return "user"
	default:
		return ""
	}
}

// credentials 保留 Java 版 JWT/Session 两种版本字段。指针区分合法的初始版本 0 和缺失字段。
type credentials struct {
	PasswordVersion *int64 `json:"passwordVersion,omitempty"`
	AuthVersion     *int64 `json:"authVersion,omitempty"`
}

func versions(kind AccountType, version int64) credentials {
	if kind == System {
		return credentials{AuthVersion: &version}
	}
	return credentials{PasswordVersion: &version}
}

func (v credentials) version(kind AccountType) *int64 {
	if kind == System {
		return v.AuthVersion
	}
	return v.PasswordVersion
}

type claims struct {
	Issuer      string      `json:"iss"`
	Subject     string      `json:"sub"`
	IssuedAt    int64       `json:"iat"`
	Expires     int64       `json:"exp"`
	NotBefore   int64       `json:"nbf,omitempty"`
	AccountType AccountType `json:"accountType"`
	SessionID   string      `json:"sessionId"`
	Scope       string      `json:"scope"`
	TokenType   string      `json:"tokenType"`
	credentials
}

type tokens struct {
	key                   []byte
	issuer                string
	accessTTL, refreshTTL time.Duration
}

var errInvalidToken = errors.New("JWT 无效")

const jwtHeader = `{"alg":"HS256","typ":"JWT"}`

// sign 只签发既有 HS256 JWT，sub 使用十进制字符串，不损失普通用户 ID 精度。
func (t tokens) sign(kind AccountType, id int64, sessionID, use string, version int64, now time.Time) (string, error) {
	ttl := t.accessTTL
	if use == refreshToken {
		ttl = t.refreshTTL
	}
	payload, err := json.Marshal(claims{Issuer: t.issuer, Subject: strconv.FormatInt(id, 10), IssuedAt: now.Unix(), Expires: now.Add(ttl).Unix(), AccountType: kind, SessionID: sessionID, Scope: kind.scope(), TokenType: use, credentials: versions(kind, version)})
	if err != nil {
		return "", fmt.Errorf("编码 JWT：%w", err)
	}
	input := base64.RawURLEncoding.EncodeToString([]byte(jwtHeader)) + "." + base64.RawURLEncoding.EncodeToString(payload)
	return input + "." + base64.RawURLEncoding.EncodeToString(t.signature(input)), nil
}

func (t tokens) signature(input string) []byte {
	mac := hmac.New(sha256.New, t.key)
	_, _ = mac.Write([]byte(input)) // 标准库哈希写入不会失败。
	return mac.Sum(nil)
}

// verify 不接受 JWT 自选算法、外部密钥或 critical 扩展；验证签名后才解释权限声明。
// 错误不含原 Token。账号类型最终由调用者与路由要求比较，以区分 401 和 403。
func (t tokens) verify(raw, use string, now time.Time) (claims, int64, error) {
	var c claims
	if len(raw) > 4096 {
		return c, 0, errInvalidToken
	}
	parts := strings.Split(raw, ".")
	if len(parts) != 3 {
		return c, 0, errInvalidToken
	}
	encoding := base64.RawURLEncoding.Strict()
	sig, err := encoding.DecodeString(parts[2])
	if err != nil || !hmac.Equal(sig, t.signature(parts[0]+"."+parts[1])) {
		return c, 0, errInvalidToken
	}
	header, err := encoding.DecodeString(parts[0])
	if err != nil {
		return c, 0, errInvalidToken
	}
	var h struct {
		Algorithm string          `json:"alg"`
		Critical  json.RawMessage `json:"crit"`
	}
	if json.Unmarshal(header, &h) != nil || h.Algorithm != "HS256" || len(h.Critical) != 0 {
		return c, 0, errInvalidToken
	}
	payload, err := encoding.DecodeString(parts[1])
	if err != nil || json.Unmarshal(payload, &c) != nil {
		return c, 0, errInvalidToken
	}
	id, err := strconv.ParseInt(c.Subject, 10, 64)
	version := c.version(c.AccountType)
	if err != nil || id < 1 || c.Issuer != t.issuer || c.Expires <= now.Unix() || c.NotBefore > now.Unix() || c.TokenType != use || c.AccountType.scope() == "" || c.Scope != c.AccountType.scope() || !validSessionID(c.SessionID) || version == nil || *version < 0 {
		return claims{}, 0, errInvalidToken
	}
	return c, id, nil
}

// sessionID 沿用 Java UUID 样式，随机 122 位用于隔离同时存在的设备会话。
func sessionID() string {
	var b [16]byte
	_, _ = rand.Read(b[:]) // Go 的系统随机源失败时终止进程，不回退到非安全随机源。
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

func validSessionID(id string) bool {
	if len(id) != 36 {
		return false
	}
	for i, c := range id {
		if i == 8 || i == 13 || i == 18 || i == 23 {
			if c != '-' {
				return false
			}
			continue
		}
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}
