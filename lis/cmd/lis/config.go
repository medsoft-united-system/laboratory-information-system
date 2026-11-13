package main

import (
	"errors"
	"net"
	"strconv"
	"strings"
)

type config struct {
	fhirLogEnabled bool
	dsn            string
	address        string
	migration      string
	masterKeyFile  string
	caFile         string
	allowedHosts   []string
}

// loadConfig validates configuration before any network or database operations.
func loadConfig(getenv func(string) string, args []string) (config, error) {
	cfg := config{dsn: getenv("LIS_DB_DSN"), address: getenv("LIS_HTTP_ADDR"), masterKeyFile: getenv("LIS_MASTER_KEY_FILE"), caFile: getenv("LIS_HIS_CA_FILE")}
	if value := getenv("LIS_FHIR_LOG_ENABLED"); value != "" {
		var err error
		cfg.fhirLogEnabled, err = strconv.ParseBool(value)
		if err != nil {
			return config{}, errors.New("LIS_FHIR_LOG_ENABLED must be true or false")
		}
	}
	if cfg.dsn == "" {
		return config{}, errors.New("LIS_DB_DSN is required")
	}
	if cfg.address == "" {
		cfg.address = "127.0.0.1:8080"
	}
	allowed := getenv("LIS_ALLOWED_HOSTS")
	if allowed == "" {
		port := "8080"
		if _, configured, err := net.SplitHostPort(cfg.address); err == nil {
			port = configured
		}
		allowed = net.JoinHostPort("localhost", port) + "," + net.JoinHostPort("127.0.0.1", port) + "," + net.JoinHostPort("::1", port)
	}
	cfg.allowedHosts = strings.Split(allowed, ",")
	if len(args) == 0 {
		return cfg, nil
	}
	if len(args) != 2 || args[0] != "migrate" || (args[1] != "up" && args[1] != "down") {
		return config{}, errors.New("usage: lis [migrate up|down]")
	}
	cfg.migration = args[1]
	return cfg, nil
}
