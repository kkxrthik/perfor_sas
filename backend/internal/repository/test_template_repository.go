package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/kkxrthik/perfor_sas/backend/internal/models"
)

var ErrTestTemplateNotFound = errors.New("test template not found")

type TestTemplateRepository interface {
	List(context.Context, string) ([]models.TestTemplate, error)
	Get(context.Context, string) (models.TestTemplate, error)
	Create(context.Context, models.TestTemplate) (models.TestTemplate, error)
	Update(context.Context, models.TestTemplate) (models.TestTemplate, error)
	Delete(context.Context, string, string) error
}
type PostgresTestTemplateRepository struct{ db *sql.DB }

func NewPostgresTestTemplateRepository(db *sql.DB) *PostgresTestTemplateRepository {
	return &PostgresTestTemplateRepository{db: db}
}

const templateColumns = `id,owner_id,source_configuration_id,template_name,description,category,configuration,visibility,version,created_at,updated_at`

func scanTestTemplate(row interface{ Scan(...any) error }) (models.TestTemplate, error) {
	var t models.TestTemplate
	var owner, source sql.NullString
	var raw []byte
	err := row.Scan(&t.ID, &owner, &source, &t.Name, &t.Description, &t.Category, &raw, &t.Visibility, &t.Version, &t.CreatedAt, &t.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return t, ErrTestTemplateNotFound
	}
	if err != nil {
		return t, err
	}
	if owner.Valid {
		t.OwnerID = &owner.String
	}
	if source.Valid {
		t.SourceConfigID = &source.String
	}
	if err = json.Unmarshal(raw, &t.Configuration); err != nil {
		return t, fmt.Errorf("decode template configuration: %w", err)
	}
	// Credentials, arbitrary headers, payloads and targets are never returned from a template.
	t.Configuration.URL = ""
	t.Configuration.Body = ""
	t.Configuration.Auth = &models.TestAuthInput{Type: "none"}
	safeHeaders:=map[string]string{};for k,v:=range t.Configuration.Headers{if strings.EqualFold(k,"Accept")||strings.EqualFold(k,"Content-Type"){safeHeaders[k]=v}};t.Configuration.Headers=safeHeaders
	return t, nil
}
func (r *PostgresTestTemplateRepository) List(ctx context.Context, user string) ([]models.TestTemplate, error) {
	rows, e := r.db.QueryContext(ctx, `SELECT `+templateColumns+` FROM test_templates WHERE visibility='PLATFORM' OR owner_id=$1 ORDER BY visibility,category,template_name`, user)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []models.TestTemplate{}
	for rows.Next() {
		t, e := scanTestTemplate(rows)
		if e != nil {
			return nil, e
		}
		out = append(out, t)
	}
	return out, rows.Err()
}
func (r *PostgresTestTemplateRepository) Get(ctx context.Context, id string) (models.TestTemplate, error) {
	return scanTestTemplate(r.db.QueryRowContext(ctx, `SELECT `+templateColumns+` FROM test_templates WHERE id=$1`, id))
}
func (r *PostgresTestTemplateRepository) Create(ctx context.Context, t models.TestTemplate) (models.TestTemplate, error) {
	b, e := json.Marshal(t.Configuration)
	if e != nil {
		return t, e
	}
	t.ID = uuid.NewString()
	t.Visibility = "PRIVATE"
	t.Version = 1
	return scanTestTemplate(r.db.QueryRowContext(ctx, `INSERT INTO test_templates(id,owner_id,source_configuration_id,template_name,description,category,configuration,visibility,version) VALUES($1,$2,$3,$4,$5,$6,$7::jsonb,'PRIVATE',1) RETURNING `+templateColumns, t.ID, t.OwnerID, t.SourceConfigID, t.Name, t.Description, t.Category, string(b)))
}
func (r *PostgresTestTemplateRepository) Update(ctx context.Context, t models.TestTemplate) (models.TestTemplate, error) {
	b, e := json.Marshal(t.Configuration)
	if e != nil {
		return t, e
	}
	return scanTestTemplate(r.db.QueryRowContext(ctx, `UPDATE test_templates SET source_configuration_id=$3,template_name=$4,description=$5,category=$6,configuration=$7::jsonb,version=version+1,updated_at=NOW() WHERE id=$1 AND owner_id=$2 AND visibility='PRIVATE' RETURNING `+templateColumns, t.ID, t.OwnerID, t.SourceConfigID, t.Name, t.Description, t.Category, string(b)))
}
func (r *PostgresTestTemplateRepository) Delete(ctx context.Context, id, user string) error {
	res, e := r.db.ExecContext(ctx, `DELETE FROM test_templates WHERE id=$1 AND owner_id=$2 AND visibility='PRIVATE'`, id, user)
	if e != nil {
		return e
	}
	n, e := res.RowsAffected()
	if e == nil && n == 0 {
		return ErrTestTemplateNotFound
	}
	return e
}
