// Package credential 实现与旧 Java 兼容的服务商凭据密封格式。
package credential

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
)

// Cipher 使用 Base64 编码的 32 字节部署密钥，密文为 nonce || 密文及认证标签。
// 不要求使用本地功能时配置密钥；每次密封和解封都核对密钥，不降级为明文。
type Cipher struct{ Key string }

func (c Cipher) gcm() (cipher.AEAD, error) {
	key, err := base64.StdEncoding.DecodeString(c.Key)
	if err != nil {
		// 旧 Java 部署的加密密钥可能省略标准 Base64 填充；密钥长度仍须严格匹配。
		key, err = base64.RawStdEncoding.DecodeString(c.Key)
	}
	if err != nil || len(key) != 32 {
		return nil, errors.New("请配置 Base64 编码的 32 字节 STORAGE_ENCRYPTION_KEY")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// Encrypt 为每份密文生成独立随机 nonce。
func (c Cipher) Encrypt(plaintext string) (string, error) {
	gcm, err := c.gcm()
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	_, _ = rand.Read(nonce)
	return base64.StdEncoding.EncodeToString(gcm.Seal(nonce, nonce, []byte(plaintext), nil)), nil
}

// Decrypt 认证完整密文；错误不回显密文、明文或密钥。
func (c Cipher) Decrypt(encoded string) (string, error) {
	gcm, err := c.gcm()
	if err != nil {
		return "", err
	}
	data, err := base64.StdEncoding.DecodeString(encoded)
	n := gcm.NonceSize()
	if err != nil || len(data) < n+gcm.Overhead() {
		return "", errors.New("服务商凭据密文不完整或格式错误")
	}
	plaintext, err := gcm.Open(nil, data[:n], data[n:], nil)
	if err != nil {
		return "", errors.New("服务商凭据解密失败，请核对部署密钥")
	}
	return string(plaintext), nil
}
