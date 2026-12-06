package service

import (
	"context"
	"errors"
	"net/netip"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/kkxrthik/perfor_sas/backend/internal/models"
	"github.com/kkxrthik/perfor_sas/backend/internal/repository"
	"github.com/kkxrthik/perfor_sas/backend/internal/security"
)

var (
	// ErrForbidden indicates the authenticated user does not own the requested resource.
	ErrForbidden = errors.New("forbidden")
	// ErrApplicationNotFound indicates the requested application does not exist.
	ErrApplicationNotFound = errors.New("application not found")
	// ErrEndpointNotFound indicates the requested endpoint does not exist.
	ErrEndpointNotFound = errors.New("endpoint not found")
	// ErrServiceUnavailable indicates backing repository dependencies are unavailable.
	ErrServiceUnavailable = errors.New("service unavailable")
)

// ApplicationDetail pairs an application with its registered API endpoints.
type ApplicationDetail struct {
	Application models.Application `json:"application"`
	Endpoints   []models.Endpoint  `json:"endpoints"`
}

// ApplicationService manages developer applications and endpoints with ownership and SSRF enforcement.
type ApplicationService struct {
	repo      repository.ApplicationRepository
	validator *security.URLValidator
}

// NewApplicationService creates an ApplicationService with the provided repository and URLValidator.
func NewApplicationService(repo repository.ApplicationRepository, validator *security.URLValidator) *ApplicationService {
	if validator == nil {
		validator = security.NewURLValidator()
	}
	return &ApplicationService{
		repo:      repo,
		validator: validator,
	}
}

// CreateApplication validates input and creates a new application owned by userID.
func (s *ApplicationService) CreateApplication(ctx context.Context, userID, name, description string) (models.Application, error) {
	if s.repo == nil {
		return models.Application{}, ErrServiceUnavailable
	}
	if err := validateUUID(userID, "user_id"); err != nil {
		return models.Application{}, err
	}

	cleanName, cleanDesc, err := validateApplicationFields(name, description)
	if err != nil {
		return models.Application{}, err
	}

	app := models.Application{
		ID:              uuid.NewString(),
		UserID:          userID,
		ApplicationName: cleanName,
		Description:     cleanDesc,
	}
	return s.repo.CreateApplication(ctx, app)
}

// ListApplications returns all applications owned by userID.
func (s *ApplicationService) ListApplications(ctx context.Context, userID string) ([]models.Application, error) {
	if s.repo == nil {
		return nil, ErrServiceUnavailable
	}
	if err := validateUUID(userID, "user_id"); err != nil {
		return nil, err
	}
	return s.repo.ListApplicationsByUser(ctx, userID)
}

// GetApplicationDetails returns an application and its endpoints if owned by userID.
func (s *ApplicationService) GetApplicationDetails(ctx context.Context, userID, appID string) (ApplicationDetail, error) {
	if s.repo == nil {
		return ApplicationDetail{}, ErrServiceUnavailable
	}
	app, err := s.requireOwnedApplication(ctx, userID, appID)
	if err != nil {
		return ApplicationDetail{}, err
	}

	endpoints, err := s.repo.ListEndpointsByApplication(ctx, app.ID)
	if err != nil {
		return ApplicationDetail{}, err
	}

	return ApplicationDetail{
		Application: app,
		Endpoints:   endpoints,
	}, nil
}

// UpdateApplication updates application metadata if owned by userID.
func (s *ApplicationService) UpdateApplication(ctx context.Context, userID, appID, name, description string) (models.Application, error) {
	if s.repo == nil {
		return models.Application{}, ErrServiceUnavailable
	}
	if _, err := s.requireOwnedApplication(ctx, userID, appID); err != nil {
		return models.Application{}, err
	}

	cleanName, cleanDesc, err := validateApplicationFields(name, description)
	if err != nil {
		return models.Application{}, err
	}

	updated, err := s.repo.UpdateApplication(ctx, models.Application{
		ID:              appID,
		UserID:          userID,
		ApplicationName: cleanName,
		Description:     cleanDesc,
	})
	if err != nil {
		if errors.Is(err, repository.ErrApplicationNotFound) {
			return models.Application{}, ErrApplicationNotFound
		}
		return models.Application{}, err
	}
	return updated, nil
}

// DeleteApplication deletes an application if owned by userID.
func (s *ApplicationService) DeleteApplication(ctx context.Context, userID, appID string) error {
	if s.repo == nil {
		return ErrServiceUnavailable
	}
	if _, err := s.requireOwnedApplication(ctx, userID, appID); err != nil {
		return err
	}

	if err := s.repo.DeleteApplication(ctx, appID, userID); err != nil {
		if errors.Is(err, repository.ErrApplicationNotFound) {
			return ErrApplicationNotFound
		}
		return err
	}
	return nil
}

// RegisterEndpoint validates method, auth type, ownership, and SSRF safety before storing an endpoint.
func (s *ApplicationService) RegisterEndpoint(ctx context.Context, userID, appID, rawURL, method, authType string) (models.Endpoint, error) {
	if s.repo == nil {
		return models.Endpoint{}, ErrServiceUnavailable
	}
	if _, err := s.requireOwnedApplication(ctx, userID, appID); err != nil {
		return models.Endpoint{}, err
	}

	normalizedURL, cleanMethod, cleanAuthType, err := s.validateEndpointFields(ctx, rawURL, method, authType)
	if err != nil {
		return models.Endpoint{}, err
	}

	endpoint := models.Endpoint{
		ID:            uuid.NewString(),
		ApplicationID: appID,
		EndpointURL:   normalizedURL,
		HTTPMethod:    cleanMethod,
		AuthType:      cleanAuthType,
	}
	return s.repo.CreateEndpoint(ctx, endpoint)
}

// ListEndpoints returns all endpoints belonging to an application owned by userID.
func (s *ApplicationService) ListEndpoints(ctx context.Context, userID, appID string) ([]models.Endpoint, error) {
	if s.repo == nil {
		return nil, ErrServiceUnavailable
	}
	if _, err := s.requireOwnedApplication(ctx, userID, appID); err != nil {
		return nil, err
	}
	return s.repo.ListEndpointsByApplication(ctx, appID)
}

// UpdateEndpoint updates an endpoint after verifying parent application ownership and SSRF safety.
func (s *ApplicationService) UpdateEndpoint(ctx context.Context, userID, endpointID, rawURL, method, authType string) (models.Endpoint, error) {
	if s.repo == nil {
		return models.Endpoint{}, ErrServiceUnavailable
	}
	existing, err := s.requireOwnedEndpoint(ctx, userID, endpointID)
	if err != nil {
		return models.Endpoint{}, err
	}

	normalizedURL, cleanMethod, cleanAuthType, err := s.validateEndpointFields(ctx, rawURL, method, authType)
	if err != nil {
		return models.Endpoint{}, err
	}

	updated, err := s.repo.UpdateEndpoint(ctx, models.Endpoint{
		ID:            existing.ID,
		ApplicationID: existing.ApplicationID,
		EndpointURL:   normalizedURL,
		HTTPMethod:    cleanMethod,
		AuthType:      cleanAuthType,
	})
	if err != nil {
		if errors.Is(err, repository.ErrEndpointNotFound) {
			return models.Endpoint{}, ErrEndpointNotFound
		}
		return models.Endpoint{}, err
	}
	return updated, nil
}

// DeleteEndpoint deletes an endpoint after verifying parent application ownership.
func (s *ApplicationService) DeleteEndpoint(ctx context.Context, userID, endpointID string) error {
	if s.repo == nil {
		return ErrServiceUnavailable
	}
	if _, err := s.requireOwnedEndpoint(ctx, userID, endpointID); err != nil {
		return err
	}

	if err := s.repo.DeleteEndpoint(ctx, endpointID); err != nil {
		if errors.Is(err, repository.ErrEndpointNotFound) {
			return ErrEndpointNotFound
		}
		return err
	}
	return nil
}

// RevalidateEndpointTarget verifies ownership and re-resolves the stored endpoint URL to defend
// against DNS rebinding right before performance test execution.
func (s *ApplicationService) RevalidateEndpointTarget(ctx context.Context, userID, endpointID string) (models.Endpoint, []netip.Addr, error) {
	if s.repo == nil {
		return models.Endpoint{}, nil, ErrServiceUnavailable
	}
	ep, err := s.requireOwnedEndpoint(ctx, userID, endpointID)
	if err != nil {
		return models.Endpoint{}, nil, err
	}
	addrs, err := s.validator.RevalidateForExecution(ctx, ep.EndpointURL)
	if err != nil {
		return models.Endpoint{}, nil, &ValidationError{Message: err.Error()}
	}
	return ep, addrs, nil
}

func (s *ApplicationService) requireOwnedApplication(ctx context.Context, userID, appID string) (models.Application, error) {
	if err := validateUUID(userID, "user_id"); err != nil {
		return models.Application{}, err
	}
	if err := validateUUID(appID, "application_id"); err != nil {
		return models.Application{}, err
	}

	app, err := s.repo.GetApplicationByID(ctx, appID)
	if err != nil {
		if errors.Is(err, repository.ErrApplicationNotFound) {
			return models.Application{}, ErrApplicationNotFound
		}
		return models.Application{}, err
	}
	if app.UserID != userID {
		return models.Application{}, ErrForbidden
	}
	return app, nil
}

func (s *ApplicationService) requireOwnedEndpoint(ctx context.Context, userID, endpointID string) (models.Endpoint, error) {
	if err := validateUUID(userID, "user_id"); err != nil {
		return models.Endpoint{}, err
	}
	if err := validateUUID(endpointID, "endpoint_id"); err != nil {
		return models.Endpoint{}, err
	}

	ep, ownerUserID, err := s.repo.GetEndpointWithOwner(ctx, endpointID)
	if err != nil {
		if errors.Is(err, repository.ErrEndpointNotFound) {
			return models.Endpoint{}, ErrEndpointNotFound
		}
		return models.Endpoint{}, err
	}
	if ownerUserID != userID {
		return models.Endpoint{}, ErrForbidden
	}
	return ep, nil
}

func (s *ApplicationService) validateEndpointFields(ctx context.Context, rawURL, method, authType string) (string, string, string, error) {
	cleanMethod, err := validateHTTPMethod(method)
	if err != nil {
		return "", "", "", err
	}

	cleanAuthType, err := validateAuthType(authType)
	if err != nil {
		return "", "", "", err
	}

	normalizedURL, _, err := s.validator.ValidateTarget(ctx, rawURL)
	if err != nil {
		return "", "", "", &ValidationError{Message: err.Error()}
	}

	return normalizedURL, cleanMethod, cleanAuthType, nil
}

func validateApplicationFields(name, description string) (string, string, error) {
	cleanName := strings.TrimSpace(name)
	nameLen := utf8.RuneCountInString(cleanName)
	if nameLen < 2 || nameLen > 100 {
		return "", "", &ValidationError{Message: "application_name must be between 2 and 100 characters"}
	}

	cleanDesc := strings.TrimSpace(description)
	if utf8.RuneCountInString(cleanDesc) > 1000 {
		return "", "", &ValidationError{Message: "description must not exceed 1000 characters"}
	}
	return cleanName, cleanDesc, nil
}

func validateHTTPMethod(method string) (string, error) {
	clean := strings.ToUpper(strings.TrimSpace(method))
	switch clean {
	case "GET", "POST", "PUT", "PATCH", "DELETE":
		return clean, nil
	default:
		return "", &ValidationError{Message: "http_method must be one of GET, POST, PUT, PATCH, DELETE"}
	}
}

func validateAuthType(authType string) (string, error) {
	clean := strings.ToLower(strings.TrimSpace(authType))
	if clean == "" {
		return "none", nil
	}
	switch clean {
	case "none", "bearer", "api_key", "basic":
		return clean, nil
	default:
		return "", &ValidationError{Message: "auth_type must be one of none, bearer, api_key, basic"}
	}
}

func validateUUID(raw, field string) error {
	if _, err := uuid.Parse(strings.TrimSpace(raw)); err != nil {
		return &ValidationError{Message: "invalid " + field}
	}
	return nil
}
