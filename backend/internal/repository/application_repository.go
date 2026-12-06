package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/kkxrthik/perfor_sas/backend/internal/models"
)

var (
	// ErrApplicationNotFound indicates no application matched the given ID.
	ErrApplicationNotFound = errors.New("application not found")
	// ErrEndpointNotFound indicates no endpoint matched the given ID.
	ErrEndpointNotFound = errors.New("endpoint not found")
)

// ApplicationRepository defines persistence operations for applications and their API endpoints.
type ApplicationRepository interface {
	CreateApplication(ctx context.Context, app models.Application) (models.Application, error)
	ListApplicationsByUser(ctx context.Context, userID string) ([]models.Application, error)
	GetApplicationByID(ctx context.Context, id string) (models.Application, error)
	UpdateApplication(ctx context.Context, app models.Application) (models.Application, error)
	DeleteApplication(ctx context.Context, id, userID string) error

	CreateEndpoint(ctx context.Context, endpoint models.Endpoint) (models.Endpoint, error)
	ListEndpointsByApplication(ctx context.Context, applicationID string) ([]models.Endpoint, error)
	GetEndpointWithOwner(ctx context.Context, endpointID string) (models.Endpoint, string, error)
	UpdateEndpoint(ctx context.Context, endpoint models.Endpoint) (models.Endpoint, error)
	DeleteEndpoint(ctx context.Context, endpointID string) error
}

// PostgresApplicationRepository implements ApplicationRepository using PostgreSQL.
type PostgresApplicationRepository struct {
	db *sql.DB
}

// NewPostgresApplicationRepository constructs a PostgreSQL-backed ApplicationRepository.
func NewPostgresApplicationRepository(db *sql.DB) *PostgresApplicationRepository {
	return &PostgresApplicationRepository{db: db}
}

// CreateApplication inserts a new application row.
func (r *PostgresApplicationRepository) CreateApplication(ctx context.Context, app models.Application) (models.Application, error) {
	const query = `
		INSERT INTO applications (id, user_id, application_name, description)
		VALUES ($1, $2, $3, $4)
		RETURNING id, user_id, application_name, description, created_at, updated_at`

	var created models.Application
	err := r.db.QueryRowContext(ctx, query, app.ID, app.UserID, app.ApplicationName, app.Description).Scan(
		&created.ID,
		&created.UserID,
		&created.ApplicationName,
		&created.Description,
		&created.CreatedAt,
		&created.UpdatedAt,
	)
	if err != nil {
		return models.Application{}, fmt.Errorf("create application: %w", err)
	}
	return created, nil
}

// ListApplicationsByUser returns all applications owned by userID ordered newest first.
func (r *PostgresApplicationRepository) ListApplicationsByUser(ctx context.Context, userID string) ([]models.Application, error) {
	const query = `
		SELECT id, user_id, application_name, description, created_at, updated_at
		FROM applications
		WHERE user_id = $1
		ORDER BY created_at DESC`

	rows, err := r.db.QueryContext(ctx, query, userID)
	if err != nil {
		return nil, fmt.Errorf("list applications: %w", err)
	}
	defer rows.Close()

	apps := make([]models.Application, 0)
	for rows.Next() {
		var app models.Application
		if err := rows.Scan(
			&app.ID,
			&app.UserID,
			&app.ApplicationName,
			&app.Description,
			&app.CreatedAt,
			&app.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan application: %w", err)
		}
		apps = append(apps, app)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate applications: %w", err)
	}
	return apps, nil
}

// GetApplicationByID fetches an application by its UUID.
func (r *PostgresApplicationRepository) GetApplicationByID(ctx context.Context, id string) (models.Application, error) {
	const query = `
		SELECT id, user_id, application_name, description, created_at, updated_at
		FROM applications
		WHERE id = $1`

	var app models.Application
	err := r.db.QueryRowContext(ctx, query, id).Scan(
		&app.ID,
		&app.UserID,
		&app.ApplicationName,
		&app.Description,
		&app.CreatedAt,
		&app.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return models.Application{}, ErrApplicationNotFound
		}
		return models.Application{}, fmt.Errorf("get application: %w", err)
	}
	return app, nil
}

// UpdateApplication updates application_name and description for an application owned by user_id.
func (r *PostgresApplicationRepository) UpdateApplication(ctx context.Context, app models.Application) (models.Application, error) {
	const query = `
		UPDATE applications
		SET application_name = $3,
		    description = $4,
		    updated_at = NOW()
		WHERE id = $1 AND user_id = $2
		RETURNING id, user_id, application_name, description, created_at, updated_at`

	var updated models.Application
	err := r.db.QueryRowContext(ctx, query, app.ID, app.UserID, app.ApplicationName, app.Description).Scan(
		&updated.ID,
		&updated.UserID,
		&updated.ApplicationName,
		&updated.Description,
		&updated.CreatedAt,
		&updated.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return models.Application{}, ErrApplicationNotFound
		}
		return models.Application{}, fmt.Errorf("update application: %w", err)
	}
	return updated, nil
}

// DeleteApplication removes an application owned by userID.
func (r *PostgresApplicationRepository) DeleteApplication(ctx context.Context, id, userID string) error {
	const query = `DELETE FROM applications WHERE id = $1 AND user_id = $2`

	res, err := r.db.ExecContext(ctx, query, id, userID)
	if err != nil {
		return fmt.Errorf("delete application: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("delete application rows affected: %w", err)
	}
	if affected == 0 {
		return ErrApplicationNotFound
	}
	return nil
}

// CreateEndpoint inserts a new API endpoint for an application.
func (r *PostgresApplicationRepository) CreateEndpoint(ctx context.Context, endpoint models.Endpoint) (models.Endpoint, error) {
	const query = `
		INSERT INTO endpoints (id, application_id, endpoint_url, http_method, auth_type)
		VALUES ($1, $2, $3, $4, $5)
		RETURNING id, application_id, endpoint_url, http_method, auth_type, created_at, updated_at`

	var created models.Endpoint
	err := r.db.QueryRowContext(
		ctx,
		query,
		endpoint.ID,
		endpoint.ApplicationID,
		endpoint.EndpointURL,
		endpoint.HTTPMethod,
		endpoint.AuthType,
	).Scan(
		&created.ID,
		&created.ApplicationID,
		&created.EndpointURL,
		&created.HTTPMethod,
		&created.AuthType,
		&created.CreatedAt,
		&created.UpdatedAt,
	)
	if err != nil {
		return models.Endpoint{}, fmt.Errorf("create endpoint: %w", err)
	}
	return created, nil
}

// ListEndpointsByApplication returns all endpoints registered for applicationID ordered newest first.
func (r *PostgresApplicationRepository) ListEndpointsByApplication(ctx context.Context, applicationID string) ([]models.Endpoint, error) {
	const query = `
		SELECT id, application_id, endpoint_url, http_method, auth_type, created_at, updated_at
		FROM endpoints
		WHERE application_id = $1
		ORDER BY created_at DESC`

	rows, err := r.db.QueryContext(ctx, query, applicationID)
	if err != nil {
		return nil, fmt.Errorf("list endpoints: %w", err)
	}
	defer rows.Close()

	endpoints := make([]models.Endpoint, 0)
	for rows.Next() {
		var ep models.Endpoint
		if err := rows.Scan(
			&ep.ID,
			&ep.ApplicationID,
			&ep.EndpointURL,
			&ep.HTTPMethod,
			&ep.AuthType,
			&ep.CreatedAt,
			&ep.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan endpoint: %w", err)
		}
		endpoints = append(endpoints, ep)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate endpoints: %w", err)
	}
	return endpoints, nil
}

// GetEndpointWithOwner fetches an endpoint and the owning application's user_id.
func (r *PostgresApplicationRepository) GetEndpointWithOwner(ctx context.Context, endpointID string) (models.Endpoint, string, error) {
	const query = `
		SELECT e.id, e.application_id, e.endpoint_url, e.http_method, e.auth_type, e.created_at, e.updated_at, a.user_id
		FROM endpoints e
		INNER JOIN applications a ON a.id = e.application_id
		WHERE e.id = $1`

	var ep models.Endpoint
	var ownerUserID string
	err := r.db.QueryRowContext(ctx, query, endpointID).Scan(
		&ep.ID,
		&ep.ApplicationID,
		&ep.EndpointURL,
		&ep.HTTPMethod,
		&ep.AuthType,
		&ep.CreatedAt,
		&ep.UpdatedAt,
		&ownerUserID,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return models.Endpoint{}, "", ErrEndpointNotFound
		}
		return models.Endpoint{}, "", fmt.Errorf("get endpoint: %w", err)
	}
	return ep, ownerUserID, nil
}

// UpdateEndpoint updates endpoint_url, http_method, and auth_type for an existing endpoint.
func (r *PostgresApplicationRepository) UpdateEndpoint(ctx context.Context, endpoint models.Endpoint) (models.Endpoint, error) {
	const query = `
		UPDATE endpoints
		SET endpoint_url = $2,
		    http_method = $3,
		    auth_type = $4,
		    updated_at = NOW()
		WHERE id = $1
		RETURNING id, application_id, endpoint_url, http_method, auth_type, created_at, updated_at`

	var updated models.Endpoint
	err := r.db.QueryRowContext(
		ctx,
		query,
		endpoint.ID,
		endpoint.EndpointURL,
		endpoint.HTTPMethod,
		endpoint.AuthType,
	).Scan(
		&updated.ID,
		&updated.ApplicationID,
		&updated.EndpointURL,
		&updated.HTTPMethod,
		&updated.AuthType,
		&updated.CreatedAt,
		&updated.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return models.Endpoint{}, ErrEndpointNotFound
		}
		return models.Endpoint{}, fmt.Errorf("update endpoint: %w", err)
	}
	return updated, nil
}

// DeleteEndpoint deletes an endpoint by ID.
func (r *PostgresApplicationRepository) DeleteEndpoint(ctx context.Context, endpointID string) error {
	const query = `DELETE FROM endpoints WHERE id = $1`

	res, err := r.db.ExecContext(ctx, query, endpointID)
	if err != nil {
		return fmt.Errorf("delete endpoint: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("delete endpoint rows affected: %w", err)
	}
	if affected == 0 {
		return ErrEndpointNotFound
	}
	return nil
}
