package models

import "time"

type TestTemplate struct {
	ID             string          `json:"id"`
	OwnerID        *string         `json:"owner_id,omitempty"`
	SourceConfigID *string         `json:"source_config_id,omitempty"`
	Name           string          `json:"name"`
	Description    string          `json:"description"`
	Category       string          `json:"category"`
	Configuration  TestConfigInput `json:"configuration"`
	Visibility     string          `json:"visibility"`
	Version        int             `json:"version"`
	CreatedAt      time.Time       `json:"created_at"`
	UpdatedAt      time.Time       `json:"updated_at"`
}

type TestTemplateInput struct {
	Name         string `json:"name"`
	Description  string `json:"description"`
	Category     string `json:"category"`
	TestConfigID string `json:"test_config_id"`
}
