package credential

import (
	"encoding/base64"
	"encoding/hex"
	"strings"
	"testing"
)

// TestCipherCompatibility 使用固定 AES-256-GCM 向量核对 nonce、密文与标签的拼接兼容性。
func TestCipherCompatibility(t *testing.T) {
	key := base64.StdEncoding.EncodeToString(make([]byte, 32))
	c := Cipher{Key: key}
	const vector = "000000000000000000000000cea7403d4d606b6e074ec5d3baf39d18d0d1c8a799996bf0265b98b5d48ab919"
	b, err := hex.DecodeString(vector)
	if err != nil {
		t.Fatal(err)
	}
	plaintext, err := c.Decrypt(base64.StdEncoding.EncodeToString(b))
	if err != nil || plaintext != strings.Repeat("\x00", 16) {
		t.Fatal("AES-256-GCM 兼容向量未通过")
	}
	legacy := Cipher{Key: strings.TrimRight(key, "=")}
	plaintext, err = legacy.Decrypt(base64.StdEncoding.EncodeToString(b))
	if err != nil || plaintext != strings.Repeat("\x00", 16) {
		t.Fatal("无填充的旧密钥应解密同一兼容向量")
	}
	b[len(b)-1] ^= 1
	if _, err := c.Decrypt(base64.StdEncoding.EncodeToString(b)); err == nil {
		t.Fatal("篡改标签后必须拒绝解密")
	}
	first, err := c.Encrypt("隔离样本")
	if err != nil {
		t.Fatal(err)
	}
	second, err := c.Encrypt("隔离样本")
	if err != nil {
		t.Fatal(err)
	}
	if first == second {
		t.Fatal("不能复用随机 nonce")
	}
	plaintext, err = c.Decrypt(first)
	if err != nil || plaintext != "隔离样本" {
		t.Fatal("凭据编码往返失败")
	}
	if _, err := (Cipher{}).Decrypt(first); err == nil {
		t.Fatal("缺少密钥必须拒绝解密")
	}
}
