package auth

import (
	"net/url"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// accountListQuery 是两类账号现有列表共有的 HTTP 查询边界，排序默认值仍由各查询决定。
type accountListQuery struct {
	page, size     int
	keyword, order string
	status         *int
}

func parseAccountListQuery(values url.Values, keywordLimit int) (accountListQuery, bool) {
	query := accountListQuery{page: 1, size: 10}
	for _, field := range []struct {
		key string
		dst *int
		max int64
	}{{"page", &query.page, 1<<31 - 1}, {"pageSize", &query.size, 100}} {
		if values.Has(field.key) {
			n, err := strconv.ParseInt(values.Get(field.key), 10, 32)
			if err != nil || n < 1 || n > field.max {
				return accountListQuery{}, false
			}
			*field.dst = int(n)
		}
	}
	keyword := values.Get("keyword")
	if len(keyword) > 4*keywordLimit || !utf8.ValidString(keyword) || len(utf16.Encode([]rune(keyword))) > keywordLimit || strings.ContainsRune(keyword, 0) {
		return accountListQuery{}, false
	}
	query.keyword = strings.TrimSpace(keyword)
	// 旧端状态筛选为可空 Integer；空值等同省略，不影响分页参数的必填规则。
	if raw := values.Get("status"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 || n > 1 {
			return accountListQuery{}, false
		}
		query.status = &n
	}
	if values.Has("createdAtOrder") {
		query.order = values.Get("createdAtOrder")
		if query.order != "asc" && query.order != "desc" {
			return accountListQuery{}, false
		}
	}
	return query, true
}
