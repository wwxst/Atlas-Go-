// Package apperr 定义可预期的业务错误类型。
package apperr

import "fmt"

// Error 表示需要映射为明确 HTTP 状态码和业务错误码的应用错误。
// Public 只用于部署配置说明等可安全回显的 500 错误；默认仍对外隐藏内部细节。
type Error struct {
	Status  int
	Code    int
	Message string
	Public  bool
	cause   error
}

// New 创建不包含底层原因的应用错误。
func New(status, code int, message string) *Error {
	return &Error{Status: status, Code: code, Message: message}
}

// Wrap 在保留底层错误链的同时，附加对外错误码和安全提示。
func Wrap(cause error, status, code int, message string) *Error {
	return &Error{Status: status, Code: code, Message: message, cause: cause}
}

// PublicConfig 标记可安全回显给客户端的部署配置说明；不得包含密钥、连接串或内部路径。
func PublicConfig(message string) *Error {
	return &Error{Status: 500, Code: 50000, Message: message, Public: true}
}

// Error 返回内部错误描述；对外响应必须使用 Message，不得直接暴露该字符串。
func (e *Error) Error() string {
	if e.cause != nil {
		return fmt.Sprintf("%s: %v", e.Message, e.cause)
	}
	return e.Message
}

// Unwrap 允许 errors.Is 和 errors.As 沿错误链检查底层原因。
func (e *Error) Unwrap() error {
	return e.cause
}
