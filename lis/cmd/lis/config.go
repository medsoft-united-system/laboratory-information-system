package main

import "errors"

type config struct {
	dsn           string
	address       string
	migration     string
	masterKeyFile string
	caFile        string
}

// loadConfig validates configuration before any network or database operations.
func loadConfig(getenv func(string) string, args []string) (config, error) {
	cfg := config{dsn: getenv("LIS_DB_DSN"), address: getenv("LIS_HTTP_ADDR"), masterKeyFile: getenv("LIS_MASTER_KEY_FILE"), caFile: getenv("LIS_HIS_CA_FILE")}
	if cfg.dsn == "" {
		return config{}, errors.New("LIS_DB_DSN is required")
	}
	if cfg.address == "" {
		cfg.address = "127.0.0.1:8080"
	}
	if len(args) == 0 {
		return cfg, nil
	}
	if len(args) != 2 || args[0] != "migrate" || (args[1] != "up" && args[1] != "down") {
		return config{}, errors.New("usage: lis [migrate up|down]")
	}
	cfg.migration = args[1]
	return cfg, nil
}
