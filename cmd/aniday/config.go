package main

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/flantig/AniDay2/internal/store"
)

type config struct {
	token                 string
	dataDir               string
	dbPath                string
	postHourUTC           int
	guildID               string
	reviewChannelID       string
	ownerUserID           string
	r2PublicBaseURL       string
	r2MaxStorageBytes     int64
	r2MaxClassAOps        int64
	r2MaxClassBOps        int64
	r2InitialStorageBytes int64
	cfAccountID           string
	r2BucketName          string
	cfAPIToken            string
}

// loadConfig loads optional env files (ANIDAY_ENV_FILE, or ~/.config/aniday/env
// then ./.env) and reads runtime settings with process/Doppler env vars always
// taking precedence via os.LookupEnv. Returns an error if an explicit
// ANIDAY_ENV_FILE is missing or if required/numeric settings fail validation.
func loadConfig() (config, error) {
	fileVars, err := loadEnvFiles()
	if err != nil {
		return config{}, err
	}

	return parseConfig(func(key string) string {
		if val, ok := os.LookupEnv(key); ok {
			return val
		}
		return fileVars[key]
	})
}

// parseConfig normalizes DISCORD_TOKEN (stripping an optional "Bot " prefix),
// applies defaults for data/DB paths, UTC post hour (0-23), and 70% R2 budget
// caps, and falls back ANIDAY_CF_API_TOKEN to CLOUDFLARE_ANIDAY_R2.
func parseConfig(lookup func(string) string) (config, error) {
	token := strings.TrimSpace(lookup("DISCORD_TOKEN"))
	token = strings.TrimSpace(strings.TrimPrefix(token, "Bot "))
	if token == "" {
		return config{}, fmt.Errorf("DISCORD_TOKEN is required")
	}

	dataDir := strings.TrimSpace(lookup("ANIDAY_DATA_DIR"))
	if dataDir == "" {
		dataDir = "./data"
	}

	dbPath := strings.TrimSpace(lookup("ANIDAY_DB_PATH"))
	if dbPath == "" {
		dbPath = filepath.Join(dataDir, "aniday.db")
	}

	postHourUTC := 6
	if rawHour := strings.TrimSpace(lookup("ANIDAY_POST_HOUR_UTC")); rawHour != "" {
		hour, err := strconv.Atoi(rawHour)
		if err != nil || hour < 0 || hour > 23 {
			return config{}, fmt.Errorf("ANIDAY_POST_HOUR_UTC must be an integer from 0 to 23")
		}
		postHourUTC = hour
	}

	maxStorage, err := parsePositiveInt64(lookup("ANIDAY_R2_MAX_STORAGE_BYTES"), store.DefaultR2MaxStorageBytes, "ANIDAY_R2_MAX_STORAGE_BYTES")
	if err != nil {
		return config{}, err
	}
	maxClassA, err := parsePositiveInt64(lookup("ANIDAY_R2_MAX_CLASS_A_OPS"), store.DefaultR2MaxClassAOps, "ANIDAY_R2_MAX_CLASS_A_OPS")
	if err != nil {
		return config{}, err
	}
	maxClassB, err := parsePositiveInt64(lookup("ANIDAY_R2_MAX_CLASS_B_OPS"), store.DefaultR2MaxClassBOps, "ANIDAY_R2_MAX_CLASS_B_OPS")
	if err != nil {
		return config{}, err
	}
	initStorage, err := parseNonNegativeInt64(lookup("ANIDAY_R2_INITIAL_STORAGE_BYTES"), "ANIDAY_R2_INITIAL_STORAGE_BYTES")
	if err != nil {
		return config{}, err
	}

	cfAPIToken := strings.TrimSpace(lookup("ANIDAY_CF_API_TOKEN"))
	if cfAPIToken == "" {
		cfAPIToken = strings.TrimSpace(lookup("CLOUDFLARE_ANIDAY_R2"))
	}

	return config{
		token:                 token,
		dataDir:               dataDir,
		dbPath:                dbPath,
		postHourUTC:           postHourUTC,
		guildID:               strings.TrimSpace(lookup("ANIDAY_GUILD_ID")),
		reviewChannelID:       strings.TrimSpace(lookup("ANIDAY_REVIEW_CHANNEL_ID")),
		ownerUserID:           strings.TrimSpace(lookup("ANIDAY_OWNER_USER_ID")),
		r2PublicBaseURL:       strings.TrimSpace(lookup("ANIDAY_R2_PUBLIC_BASE_URL")),
		r2MaxStorageBytes:     maxStorage,
		r2MaxClassAOps:        maxClassA,
		r2MaxClassBOps:        maxClassB,
		r2InitialStorageBytes: initStorage,
		cfAccountID:           strings.TrimSpace(lookup("ANIDAY_CF_ACCOUNT_ID")),
		r2BucketName:          strings.TrimSpace(lookup("ANIDAY_R2_BUCKET_NAME")),
		cfAPIToken:            cfAPIToken,
	}, nil
}

// loadEnvFiles loads key=value pairs from ANIDAY_ENV_FILE (failing if missing)
// or falls back to ~/.config/aniday/env followed by ./.env (ignoring missing
// default files). Earlier files take precedence over later ones.
func loadEnvFiles() (map[string]string, error) {
	vars := make(map[string]string)

	if explicit := strings.TrimSpace(os.Getenv("ANIDAY_ENV_FILE")); explicit != "" {
		if err := readEnvFileInto(explicit, vars); err != nil {
			return nil, fmt.Errorf("read ANIDAY_ENV_FILE %q: %w", explicit, err)
		}
		return vars, nil
	}

	var candidates []string
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		candidates = append(candidates, filepath.Join(home, ".config", "aniday", "env"))
	}
	candidates = append(candidates, ".env")

	for _, candidate := range candidates {
		err := readEnvFileInto(candidate, vars)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("read env file %q: %w", candidate, err)
		}
	}

	return vars, nil
}

// readEnvFileInto scans KEY=VALUE lines into dst, skipping blanks, "#" comments,
// and optional "export " prefixes while unquoting matching outer quotes. Existing
// keys in dst are preserved so earlier env files win without being overwritten.
func readEnvFileInto(filePath string, dst map[string]string) error {
	f, err := os.Open(filePath)
	if err != nil {
		return err
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimSpace(strings.TrimPrefix(line, "export "))

		key, rawVal, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		if key == "" {
			continue
		}
		if _, exists := dst[key]; exists {
			continue
		}

		dst[key] = unquoteEnvValue(strings.TrimSpace(rawVal))
	}

	return scanner.Err()
}

func unquoteEnvValue(raw string) string {
	if len(raw) >= 2 {
		if (raw[0] == '"' && raw[len(raw)-1] == '"') || (raw[0] == '\'' && raw[len(raw)-1] == '\'') {
			return raw[1 : len(raw)-1]
		}
	}

	return raw
}

func parsePositiveInt64(raw string, def int64, name string) (int64, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return def, nil
	}

	val, err := strconv.ParseInt(trimmed, 10, 64)
	if err != nil || val <= 0 {
		return 0, fmt.Errorf("%s must be a positive integer", name)
	}

	return val, nil
}

func parseNonNegativeInt64(raw, name string) (int64, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return 0, nil
	}

	val, err := strconv.ParseInt(trimmed, 10, 64)
	if err != nil || val < 0 {
		return 0, fmt.Errorf("%s must be a non-negative integer", name)
	}

	return val, nil
}
