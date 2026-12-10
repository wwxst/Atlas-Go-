package settings

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"gorm.io/gorm"

	"github.com/wwxst/Atlas-Go-/internal/platform/apperr"
)

// TemplateService 只管理本地短信模板登记，不提交云端审核或发送消息。
type TemplateService struct{ db *gorm.DB }

// NewTemplateService 复用应用数据库；模板 identity、唯一性和更新时间仍由已有 schema 维护。
func NewTemplateService(db *gorm.DB) *TemplateService { return &TemplateService{db: db} }

// Template 是既有前端使用的本地模板资料，ID 沿用数字而非普通用户字符串契约。
type Template struct {
	ID           int64    `json:"id"`
	Provider     string   `json:"provider"`
	Name         string   `json:"name"`
	TemplateCode string   `json:"templateCode"`
	Kind         string   `json:"kind"`
	Content      string   `json:"content"`
	Variables    []string `json:"variables"`
	ReviewStatus string   `json:"reviewStatus"`
	Enabled      bool     `json:"enabled"`
	UpdatedAt    string   `json:"updatedAt"`
}

// TemplatePage 保留分页包装及空 records 数组，不能用 null 伪装数据库查询失败。
type TemplatePage struct {
	Total    int64      `json:"total"`
	Page     int        `json:"page"`
	PageSize int        `json:"pageSize"`
	Records  []Template `json:"records"`
}

func (s *TemplateService) page(ctx context.Context, query templateQuery) (TemplatePage, error) {
	total, rows, err := (templateRepository{db: s.db}).page(ctx, query)
	if err != nil {
		return TemplatePage{}, err
	}
	out := TemplatePage{Total: total, Page: query.Page, PageSize: query.PageSize, Records: make([]Template, 0, len(rows))}
	for _, row := range rows {
		template, err := templateFrom(row)
		if err != nil {
			return TemplatePage{}, err
		}
		out.Records = append(out.Records, template)
	}
	return out, nil
}

func templateFrom(row templateRow) (Template, error) {
	var variables []string
	if err := json.Unmarshal([]byte(row.VariablesJSON), &variables); err != nil {
		return Template{}, fmt.Errorf("短信模板变量数据损坏：%w", err)
	}
	return Template{
		ID: row.ID, Provider: row.Provider, Name: row.Name, TemplateCode: row.TemplateCode,
		Kind: row.Kind, Content: row.Content, Variables: variables, ReviewStatus: row.ReviewStatus, Enabled: row.Enabled,
		// 旧 Java LocalDateTime 无时区后缀；数据库和应用仍按 UTC 解释该时间。
		UpdatedAt: row.UpdatedAt.Format("2006-01-02T15:04:05.999999999"),
	}, nil
}

func templateInputRow(input templateInput) (templateRow, error) {
	encoded, err := json.Marshal(input.Variables)
	if err != nil {
		return templateRow{}, fmt.Errorf("序列化短信模板变量失败：%w", err)
	}
	return templateRow{Provider: input.Provider, Name: strings.TrimSpace(input.Name), TemplateCode: strings.TrimSpace(input.TemplateCode), Kind: input.Kind, Content: strings.TrimSpace(input.Content), VariablesJSON: string(encoded), ReviewStatus: input.ReviewStatus, Enabled: *input.Enabled}, nil
}

// save 在 Service 明确开启写事务，insert 决定创建或完整替换，输入已在 HTTP 边界校验。
// 写后重新读取真实 identity、数据库更新时间及 JSON；读取失败同样回滚，不返回候选对象伪成功。
func (s *TemplateService) save(ctx context.Context, id int64, input templateInput, insert bool) (Template, error) {
	row, err := templateInputRow(input)
	if err != nil {
		return Template{}, err
	}
	var saved Template
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		r := templateRepository{db: tx}
		if insert {
			if err := r.insert(ctx, &row); err != nil {
				return templateWriteError(err)
			}
			id = row.ID
		} else {
			updated, err := r.update(ctx, id, row)
			if err != nil {
				return templateWriteError(err)
			}
			if !updated {
				return apperr.New(400, 40000, "短信模板不存在")
			}
		}
		row, err := r.find(ctx, id)
		if err != nil {
			return fmt.Errorf("读取写入后的短信模板失败：%w", err)
		}
		saved, err = templateFrom(row)
		return err
	})
	return saved, err
}

func (s *TemplateService) delete(ctx context.Context, id int64) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		deleted, err := (templateRepository{db: tx}).delete(ctx, id)
		if err != nil {
			return fmt.Errorf("删除短信模板失败：%w", err)
		}
		if !deleted {
			return apperr.New(400, 40000, "短信模板不存在")
		}
		return nil
	})
}

func templateWriteError(err error) error {
	// 仅依赖 PostgreSQL SQLSTATE 契约，不引入第二套数据库 API。
	var state interface{ SQLState() string }
	if errors.As(err, &state) && state.SQLState() == "23505" {
		return apperr.Wrap(err, 400, 40000, "该短信服务商模板 ID 已登记")
	}
	return fmt.Errorf("写入短信模板失败：%w", err)
}
