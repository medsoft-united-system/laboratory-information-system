package main

import (
	"strings"
	"testing"
)

func TestLoadConfig(t *testing.T) {
	for _, tc := range []struct {
		name, dsn, address string
		args               []string
		wantAddress        string
		wantErr            bool
	}{
		{name: "defaults", dsn: "postgres://example/lis", wantAddress: "127.0.0.1:8080"},
		{name: "custom address", dsn: "postgres://example/lis", address: "0.0.0.0:9000", wantAddress: "0.0.0.0:9000"},
		{name: "missing database", wantErr: true},
		{name: "invalid command", dsn: "postgres://example/lis", args: []string{"migrate", "sideways"}, wantErr: true},
		{name: "extra argument", dsn: "postgres://example/lis", args: []string{"migrate", "up", "extra"}, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := map[string]string{"LIS_DB_DSN": tc.dsn, "LIS_HTTP_ADDR": tc.address}
			cfg, err := loadConfig(func(key string) string { return env[key] }, tc.args)
			if (err != nil) != tc.wantErr {
				t.Fatalf("error=%v", err)
			}
			if err == nil && cfg.address != tc.wantAddress {
				t.Fatalf("address=%q", cfg.address)
			}
		})
	}
}

func TestMigrationCommands(t *testing.T) {
	for _, direction := range []string{"up", "down"} {
		cfg, err := loadConfig(func(key string) string {
			if key == "LIS_DB_DSN" {
				return "postgres://example/lis"
			}
			return ""
		}, []string{"migrate", direction})
		if err != nil || cfg.migration != direction {
			t.Fatalf("direction=%s config=%+v error=%v", direction, cfg, err)
		}
	}
}

func TestAllowedHostsConfiguration(t *testing.T) {
	for _, tc := range []struct{ configured, address, want string }{
		{"", "0.0.0.0:9000", "localhost:9000,127.0.0.1:9000,[::1]:9000"},
		{"lab.example:8443", "0.0.0.0:8080", "lab.example:8443"},
	} {
		cfg, err := loadConfig(func(key string) string {
			switch key {
			case "LIS_DB_DSN":
				return "postgres://example/lis"
			case "LIS_HTTP_ADDR":
				return tc.address
			case "LIS_ALLOWED_HOSTS":
				return tc.configured
			}
			return ""
		}, nil)
		if err != nil || strings.Join(cfg.allowedHosts, ",") != tc.want {
			t.Fatalf("allowed=%v error=%v", cfg.allowedHosts, err)
		}
	}
}

func TestFHIRJournalConfiguration(t *testing.T) {
	for _, test := range []struct {
		value            string
		enabled, invalid bool
	}{
		{"", false, false}, {"true", true, false}, {"false", false, false}, {"broken", false, true},
	} {
		cfg, err := loadConfig(func(key string) string {
			if key == "LIS_DB_DSN" {
				return "postgres://example/lis"
			}
			if key == "LIS_FHIR_LOG_ENABLED" {
				return test.value
			}
			return ""
		}, nil)
		if (err != nil) != test.invalid || (err == nil && cfg.fhirLogEnabled != test.enabled) {
			t.Fatalf("journal configuration value=%q error=%v", test.value, err)
		}
	}
}
