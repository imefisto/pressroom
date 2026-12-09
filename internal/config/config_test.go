package config

import (
	"strings"
	"testing"
)

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func validEnv() map[string]string {
	return map[string]string{
		"PRESSROOM_APP_URL":    "http://localhost:8080/",
		"DATABASE_URL":         "postgres://u:p@db:5432/pressroom",
		"S3_ENDPOINT":          "http://minio:9000",
		"S3_BUCKET":            "pressroom",
		"S3_ACCESS_KEY_ID":     "key",
		"S3_SECRET_ACCESS_KEY": "secret",
	}
}

func TestLoadDefaults(t *testing.T) {
	cfg, err := load(env(validEnv()))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ListenAddr != ":8080" {
		t.Errorf("ListenAddr = %q, want :8080", cfg.ListenAddr)
	}
	if cfg.Storage.Endpoint != "minio:9000" || cfg.Storage.Secure {
		t.Errorf("endpoint = %q secure = %v, want minio:9000 false", cfg.Storage.Endpoint, cfg.Storage.Secure)
	}
	if cfg.Storage.ForcePathStyle {
		t.Error("ForcePathStyle should default to false")
	}
	if cfg.AppURL != "http://localhost:8080" {
		t.Errorf("AppURL = %q, want trailing slash trimmed", cfg.AppURL)
	}
}

func TestLoadBadAppURL(t *testing.T) {
	m := validEnv()
	m["PRESSROOM_APP_URL"] = "localhost:8080"
	if _, err := load(env(m)); err == nil {
		t.Error("want error for app URL without scheme")
	}
}

func TestLoadHTTPSAndPathStyle(t *testing.T) {
	m := validEnv()
	m["S3_ENDPOINT"] = "https://nyc3.digitaloceanspaces.com"
	m["S3_FORCE_PATH_STYLE"] = "true"
	cfg, err := load(env(m))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Storage.Endpoint != "nyc3.digitaloceanspaces.com" || !cfg.Storage.Secure || !cfg.Storage.ForcePathStyle {
		t.Errorf("unexpected storage config: %+v", cfg.Storage)
	}
}

func TestLoadMissing(t *testing.T) {
	m := validEnv()
	delete(m, "DATABASE_URL")
	delete(m, "S3_BUCKET")
	_, err := load(env(m))
	if err == nil || !strings.Contains(err.Error(), "DATABASE_URL") || !strings.Contains(err.Error(), "S3_BUCKET") {
		t.Errorf("want error naming both missing vars, got %v", err)
	}
}

func TestLoadBadEndpoint(t *testing.T) {
	m := validEnv()
	m["S3_ENDPOINT"] = "minio:9000"
	if _, err := load(env(m)); err == nil {
		t.Error("want error for endpoint without scheme")
	}
}
