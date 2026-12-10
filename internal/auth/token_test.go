package auth

import (
	"errors"
	"testing"
	"time"
)

// TestJWTContract 使用固定测试时刻覆盖用途、签名、版本范围和已知账号类型。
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
	negativeVersion, err := codec.sign(User, id, sid, accessToken, -1, now)
	if err != nil {
		t.Fatal(err)
	}
	unknownAccount, err := codec.sign(AccountType("UNKNOWN"), id, sid, accessToken, 0, now)
	if err != nil {
		t.Fatal(err)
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
		{"版本", codec, negativeVersion, accessToken, now},
		{"账号类型", codec, unknownAccount, accessToken, now},
	} {
		t.Run(test.name, func(t *testing.T) {
			if _, _, err := test.codec.verify(test.raw, test.use, test.now); !errors.Is(err, errInvalidToken) {
				t.Fatal("错误凭据不应通过")
			}
		})
	}
	// Nimbus JOSE+JWT 10.4 用 32 字节全零的测试密钥真实签发，不引用本服务的签名实现。
	const legacy = "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiI5MDA3MTk5MjU0NzQwOTkzIiwiYWNjb3VudFR5cGUiOiJVU0VSIiwic2NvcGUiOiJ1c2VyIiwiaXNzIjoid2ViLXByb2plY3QiLCJwYXNzd29yZFZlcnNpb24iOjAsInNlc3Npb25JZCI6IjczMmFiMTRlLTY4NmEtNDg2Ni04YzNmLWYwODhkNjdhZjkyZiIsImV4cCI6MTgwMDAwMTgwMCwidG9rZW5UeXBlIjoiYWNjZXNzIiwiaWF0IjoxODAwMDAwMDAwfQ.GQbV3mWeDoCbaqvBN0aQ5m1N2-iNhtQq-L-vHjtqX40"
	if claims, got, err := codec.verify(legacy, accessToken, now); err != nil || got != id || claims.AccountType != User || claims.PasswordVersion == nil || *claims.PasswordVersion != 0 {
		t.Fatal("无法读取 Java Nimbus 签发的测试 Token")
	}
}
