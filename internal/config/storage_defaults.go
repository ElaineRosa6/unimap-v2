package config

import "strings"

const DefaultAPIKeyStorePath = "./data/api_keys.json"

func (m *Manager) applyStorageDefaults(config *Config) {
	if strings.TrimSpace(config.Web.Auth.APIKeyStore) == "" {
		config.Web.Auth.APIKeyStore = DefaultAPIKeyStorePath
	}
	if strings.TrimSpace(config.Web.Auth.CredentialStore) == "" {
		config.Web.Auth.CredentialStore = "./data/engine_credentials.enc"
	}
	if strings.TrimSpace(config.Web.Auth.CredentialKeyFile) == "" {
		config.Web.Auth.CredentialKeyFile = "./data/engine_credentials.key"
	}
	if strings.TrimSpace(config.Persistence.Directory) == "" {
		config.Persistence.Directory = "./data/results"
	}
	if config.Persistence.RetentionDays <= 0 {
		config.Persistence.RetentionDays = 30
	}
	if config.Persistence.MaxRecords <= 0 {
		config.Persistence.MaxRecords = 1000
	}
}
