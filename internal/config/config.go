// Package config loads Pressroom settings from environment variables.
package config

import (
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
)

type Config struct {
	ListenAddr  string
	AppURL      string // base URL of the app domain, e.g. https://app.example.com
	DatabaseURL string
	Storage     Storage
}

// Storage points at any S3-compatible service (MinIO, DigitalOcean Spaces, R2, AWS S3).
type Storage struct {
	Endpoint       string // host[:port], without scheme
	Secure         bool   // true for https endpoints
	Region         string
	Bucket         string
	AccessKeyID    string
	SecretKey      string
	ForcePathStyle bool
}

func Load() (Config, error) {
	return load(os.Getenv)
}

func load(getenv func(string) string) (Config, error) {
	var missing []string
	require := func(key string) string {
		v := getenv(key)
		if v == "" {
			missing = append(missing, key)
		}
		return v
	}

	cfg := Config{
		ListenAddr:  getenv("PRESSROOM_LISTEN_ADDR"),
		AppURL:      strings.TrimRight(require("PRESSROOM_APP_URL"), "/"),
		DatabaseURL: require("DATABASE_URL"),
		Storage: Storage{
			Region:      getenv("S3_REGION"),
			Bucket:      require("S3_BUCKET"),
			AccessKeyID: require("S3_ACCESS_KEY_ID"),
			SecretKey:   require("S3_SECRET_ACCESS_KEY"),
		},
	}
	endpoint := require("S3_ENDPOINT")
	if len(missing) > 0 {
		return Config{}, fmt.Errorf("missing required environment variables: %v", missing)
	}
	if cfg.ListenAddr == "" {
		cfg.ListenAddr = ":8080"
	}

	if u, err := url.Parse(cfg.AppURL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return Config{}, fmt.Errorf("PRESSROOM_APP_URL must be an http(s) URL, got %q", cfg.AppURL)
	}

	u, err := url.Parse(endpoint)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return Config{}, fmt.Errorf("S3_ENDPOINT must be an http(s) URL, got %q", endpoint)
	}
	cfg.Storage.Endpoint = u.Host
	cfg.Storage.Secure = u.Scheme == "https"

	if v := getenv("S3_FORCE_PATH_STYLE"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return Config{}, fmt.Errorf("S3_FORCE_PATH_STYLE: %w", err)
		}
		cfg.Storage.ForcePathStyle = b
	}
	return cfg, nil
}
