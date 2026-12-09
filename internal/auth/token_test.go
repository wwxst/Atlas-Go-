package auth

import (
	"encoding/base64"
	"errors"
	"testing"
	"time"
)

// TestJWTContract 使用固定测试时刻覆盖用途、签名、版本缺失和账号隔离。
func TestJWTContract(t *testing.T) {
	now := time.Unix(1800000000, 0)
	codec := tokens{key: make([]byte, 32), issuer: "web-project", accessTTL: 30 * time.Minute, refreshTTL: 30 * 24 * time.Hour}
	sid := sessionID()
	const id int64 = 9007199254740993
	access, err := codec.sign(User, id, sid, accessToken, 0, now)
	if err != nil {
		t.Fatal(err)
	}
	c, got, err := codec.verify(access, accessToken, now)
	if err != nil || got != id || c.AccountType != User || c.Scope != "user" || c.Expires != now.Add(30*time.Minute).Unix() || c.PasswordVersion == nil || *c.PasswordVersion != 0 || c.AuthVersion != nil {
		t.Fatal("普通用户 JWT 未保留字符串 ID、用途及初始版本")
	}
	otherIssuer := codec
	otherIssuer.issuer = "another-issuer"
	wrongKey := codec
	wrongKey.key = []byte("not the signing key")
	for _, test := range []struct {
		name     string
		codec    tokens
		raw, use string
		now      time.Time
	}{
		{"用途", codec, access, refreshToken, now},
		{"到期", codec, access, accessToken, now.Add(30 * time.Minute)},
		{"签发者", otherIssuer, access, accessToken, now},
		{"签名", wrongKey, access, accessToken, now},
	} {
		t.Run(test.name, func(t *testing.T) {
			if _, _, err := test.codec.verify(test.raw, test.use, test.now); !errors.Is(err, invalidToken) {
				t.Fatal("错误凭据不应通过")
			}
		})
	}
	// 合成 Java 声明形态（无 typ 和另一账号的版本字段），与当前签发结构独立。
	legacyPayload := `{"sub":"1","iss":"web-project","iat":1800000000,"exp":1800001800,"scope":"admin","accountType":"SYS_USER","sessionId":"732ab14e-686a-4866-8c3f-f088d67af92f","authVersion":0,"tokenType":"access"}`
	input := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"HS256"}`)) + "." + base64.RawURLEncoding.EncodeToString([]byte(legacyPayload))
	raw := input + "." + base64.RawURLEncoding.EncodeToString(codec.signature(input))
	if _, got, err := codec.verify(raw, accessToken, now); err != nil || got != 1 {
		t.Fatal("无法读取 Java 形态的 Token")
	}
}
