package models

import "time"

// Application represents a registered target application owned by a developer.
type Application struct {
	ID              string    `json:"id"`
	UserID          string    `json:"user_id"`
	ApplicationName string    `json:"application_name"`
	Description     string    `json:"description"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

// Endpoint represents a registered HTTP API endpoint belonging to an Application.
type Endpoint struct {
	ID            string    `json:"id"`
	ApplicationID string    `json:"application_id"`
	EndpointURL   string    `json:"endpoint_url"`
	HTTPMethod    string    `json:"http_method"`
	AuthType      string    `json:"auth_type"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}
