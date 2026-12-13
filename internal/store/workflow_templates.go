package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// Custom admin-saved workflow IR templates (FN14, OD-59).

var templateSlugRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,60}$`)

type TemplateParam struct {
	Name        string `json:"name"`
	Label       string `json:"label"`
	Default     string `json:"default"`
	Description string `json:"description,omitempty"`
}

type WorkflowTemplateRecord struct {
	ID          int64           `json:"id"`
	Slug        string          `json:"slug"`
	Name        string          `json:"name"`
	Description string          `json:"description"`
	DefaultFile string          `json:"default_file"`
	Params      []TemplateParam `json:"params"`
	IRJSON      string          `json:"ir_json"`
	BuiltIn     bool            `json:"built_in"`
	CreatedAt   int64           `json:"created_at"`
	UpdatedAt   int64           `json:"updated_at"`
	UpdatedBy   string          `json:"updated_by"`
}

var ErrInvalidTemplate = errors.New("Template slug must be lowercase alphanumeric/dashes, with a valid name and workflow file.")

func ValidTemplateSlug(slug string) bool {
	return templateSlugRe.MatchString(slug)
}

func UpsertWorkflowTemplate(db *sql.DB, tpl WorkflowTemplateRecord) (WorkflowTemplateRecord, error) {
	tpl.Slug = strings.ToLower(strings.TrimSpace(tpl.Slug))
	tpl.Name = strings.TrimSpace(tpl.Name)
	tpl.Description = strings.TrimSpace(tpl.Description)
	if !ValidTemplateSlug(tpl.Slug) || tpl.Name == "" || strings.TrimSpace(tpl.IRJSON) == "" {
		return WorkflowTemplateRecord{}, ErrInvalidTemplate
	}
	file, err := CleanWorkflowFile(tpl.DefaultFile)
	if err != nil {
		return WorkflowTemplateRecord{}, ErrInvalidTemplate
	}
	tpl.DefaultFile = file
	if tpl.Params == nil {
		tpl.Params = []TemplateParam{}
	}
	paramsRaw, err := json.Marshal(tpl.Params)
	if err != nil {
		return WorkflowTemplateRecord{}, fmt.Errorf("encode template params: %w", err)
	}

	now := time.Now().Unix()
	_, err = db.Exec(
		`INSERT INTO workflow_templates (slug, name, description, default_file, params_json, ir_json, created_at, updated_at, updated_by)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(slug) DO UPDATE SET
			name = excluded.name,
			description = excluded.description,
			default_file = excluded.default_file,
			params_json = excluded.params_json,
			ir_json = excluded.ir_json,
			updated_at = excluded.updated_at,
			updated_by = excluded.updated_by`,
		tpl.Slug, tpl.Name, tpl.Description, tpl.DefaultFile, string(paramsRaw), tpl.IRJSON, now, now, tpl.UpdatedBy)
	if err != nil {
		return WorkflowTemplateRecord{}, fmt.Errorf("save workflow template: %w", err)
	}
	return GetWorkflowTemplate(db, tpl.Slug)
}

func scanWorkflowTemplate(row interface{ Scan(...any) error }) (WorkflowTemplateRecord, error) {
	var t WorkflowTemplateRecord
	var paramsRaw string
	err := row.Scan(&t.ID, &t.Slug, &t.Name, &t.Description, &t.DefaultFile, &paramsRaw, &t.IRJSON, &t.CreatedAt, &t.UpdatedAt, &t.UpdatedBy)
	if err != nil {
		return WorkflowTemplateRecord{}, err
	}
	t.Params = []TemplateParam{}
	if paramsRaw != "" {
		_ = json.Unmarshal([]byte(paramsRaw), &t.Params)
	}
	return t, nil
}

func GetWorkflowTemplate(db *sql.DB, slug string) (WorkflowTemplateRecord, error) {
	t, err := scanWorkflowTemplate(db.QueryRow(
		`SELECT id, slug, name, description, default_file, params_json, ir_json, created_at, updated_at, updated_by
		 FROM workflow_templates WHERE slug = ?`, strings.ToLower(strings.TrimSpace(slug))))
	if errors.Is(err, sql.ErrNoRows) {
		return WorkflowTemplateRecord{}, ErrNotFound
	}
	if err != nil {
		return WorkflowTemplateRecord{}, fmt.Errorf("read workflow template: %w", err)
	}
	return t, nil
}

func ListWorkflowTemplates(db *sql.DB) ([]WorkflowTemplateRecord, error) {
	rows, err := db.Query(
		`SELECT id, slug, name, description, default_file, params_json, ir_json, created_at, updated_at, updated_by
		 FROM workflow_templates ORDER BY slug`)
	if err != nil {
		return nil, fmt.Errorf("list workflow templates: %w", err)
	}
	defer func() { _ = rows.Close() }()

	out := []WorkflowTemplateRecord{}
	for rows.Next() {
		t, err := scanWorkflowTemplate(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func DeleteWorkflowTemplate(db *sql.DB, slug string) error {
	res, err := db.Exec(`DELETE FROM workflow_templates WHERE slug = ?`, strings.ToLower(strings.TrimSpace(slug)))
	if err != nil {
		return fmt.Errorf("delete workflow template: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
