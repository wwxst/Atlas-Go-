package auth

import (
	"errors"
	"testing"
)

// TestJavaBcryptCompatibility 验证旧 BCryptPasswordEncoder 的 $2a$ 哈希可直接登录，
// 并且错误密码仍按统一认证错误处理。样本不是历史管理员的密码或哈希。
func TestJavaBcryptCompatibility(t *testing.T) {
	// Spring Security Crypto 7.0.6 使用全新的随机盐生成这组隔离测试数据。
	const password = "Atlas-fixture-2026"
	const hash = "$2a$10$S4RDO/DGFQdWxO53GyHI8.BoOsIjy4asnFUXKXl8o2nSedz8hZhuO"
	p := loginProtection{slots: make(chan struct{}, 1)}
	if err := p.matches(password, hash); err != nil {
		t.Fatal("无法验证 Java bcrypt 测试哈希")
	}
	if err := p.matches(password+"!", hash); !errors.Is(err, invalidCredentials) {
		t.Fatal("不正确的旧密码必须拒绝")
	}
}
