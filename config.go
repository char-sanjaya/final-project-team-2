package main

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
)

type config struct {
	port            string
	databaseURL     string
	xenditAPIKey    string
	xenditAPIURL    string
	callbackToken   string
	notificationURL string
	auth            map[string]identity
}

func loadConfig() (config, error) {
	cfg := config{
		port:            envOr("PORT", "8083"),
		databaseURL:     strings.TrimSpace(os.Getenv("DATABASE_URL")),
		xenditAPIKey:    strings.TrimSpace(os.Getenv("XENDIT_API_KEY")),
		xenditAPIURL:    strings.TrimRight(envOr("XENDIT_API_URL", "https://api.xendit.co"), "/"),
		callbackToken:   strings.TrimSpace(os.Getenv("XENDIT_CALLBACK_TOKEN")),
		notificationURL: strings.TrimSpace(os.Getenv("NOTIFICATION_WEBHOOK_URL")),
		auth:            make(map[string]identity),
	}
	required := []struct {
		name  string
		value string
	}{
		{"DATABASE_URL", cfg.databaseURL},
		{"XENDIT_API_KEY", cfg.xenditAPIKey},
		{"XENDIT_CALLBACK_TOKEN", cfg.callbackToken},
	}
	for _, item := range required {
		if item.value == "" {
			return config{}, fmt.Errorf("%s must be set", item.name)
		}
	}
	xenditURL, err := url.Parse(cfg.xenditAPIURL)
	if err != nil || xenditURL.Host == "" || (xenditURL.Scheme != "http" && xenditURL.Scheme != "https") {
		return config{}, fmt.Errorf("XENDIT_API_URL must be an HTTP(S) URL")
	}
	if cfg.notificationURL != "" {
		u, err := url.ParseRequestURI(cfg.notificationURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
			return config{}, fmt.Errorf("NOTIFICATION_WEBHOOK_URL must be an HTTP(S) URL")
		}
	}
	port, err := strconv.Atoi(cfg.port)
	if err != nil || port < 1 || port > 65535 {
		return config{}, fmt.Errorf("PORT must be between 1 and 65535")
	}
	if err := cfg.addTokenMap("DONOR_TOKENS_JSON", roleDonor); err != nil {
		return config{}, err
	}
	if err := cfg.addTokenMap("ORGANIZATION_TOKENS_JSON", roleOrganization); err != nil {
		return config{}, err
	}
	if len(cfg.auth) == 0 {
		return config{}, fmt.Errorf("configure at least one donor or organization token")
	}
	return cfg, nil
}

func (c *config) addTokenMap(envName, role string) error {
	raw := strings.TrimSpace(os.Getenv(envName))
	if raw == "" {
		return fmt.Errorf("%s must be set to a JSON object mapping actor IDs to tokens", envName)
	}
	var actors map[string]string
	if err := json.Unmarshal([]byte(raw), &actors); err != nil {
		return fmt.Errorf("parse %s: %w", envName, err)
	}
	if len(actors) == 0 {
		return fmt.Errorf("%s must contain at least one actor token", envName)
	}
	for actorID, token := range actors {
		if strings.TrimSpace(actorID) == "" || strings.TrimSpace(token) == "" {
			return fmt.Errorf("%s contains an empty actor ID or token", envName)
		}
		for existingToken, existingIdentity := range c.auth {
			if existingToken == token {
				return fmt.Errorf("token for %s duplicates a token assigned to %s", actorID, existingIdentity.id)
			}
		}
		c.auth[token] = identity{role: role, id: actorID}
	}
	return nil
}

func envOr(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}
