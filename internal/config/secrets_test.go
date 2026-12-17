package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCredentialsFromFiles(t *testing.T) {
	values := validEnvironment(t)
	want, err := loaderForValues(t, values).Load(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for _, key := range []string{"LF_PG_DSN", "LF_MONGO_URI", "LF_JWT_SECRET"} {
		path := filepath.Join(dir, key)
		if err := os.WriteFile(path, []byte(values[key]+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		delete(values, key)
		values[key+"_FILE"] = path
	}
	got, err := loaderForValues(t, values).Load(t.Context())
	if err != nil || got != want {
		t.Fatalf("mounted credentials differ from direct values: %v", err)
	}
}

func TestCredentialFilesFailClosed(t *testing.T) {
	for _, tc := range []struct {
		name, content string
		want          error
	}{
		{"missing", "", ErrInvalid},
		{"empty", " \n", ErrMissing},
		{"short", "private-key", ErrInvalid},
		{"oversized", strings.Repeat("private-key", 7000), ErrInvalid},
		{"conflict", strings.Repeat("private-key", 4), ErrInvalid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			values := validEnvironment(t)
			path := filepath.Join(t.TempDir(), "private-file")
			if tc.name != "missing" {
				if err := os.WriteFile(path, []byte(tc.content), 0600); err != nil {
					t.Fatal(err)
				}
			}
			values["LF_JWT_SECRET_FILE"] = path
			delete(values, "LF_JWT_SECRET")
			if tc.name == "conflict" {
				values["LF_JWT_SECRET"] = strings.Repeat("private-value", 3)
			}
			cfg, err := loaderForValues(t, values).Load(t.Context())
			if !errors.Is(err, tc.want) || cfg != (Config{}) || !strings.Contains(err.Error(), "LF_JWT_SECRET") {
				t.Fatalf("expected zero config and %v", tc.want)
			}
			if strings.Contains(err.Error(), "private-") {
				t.Error("secret value or path exposed")
			}
		})
	}
}
