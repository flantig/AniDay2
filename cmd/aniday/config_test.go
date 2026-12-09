package main

import (
	"strings"
	"testing"
	"time"
)

func TestParseConfigScheduleSettings(t *testing.T) {
	mapLookup := func(vals map[string]string) func(string) string {
		return func(key string) string {
			return vals[key]
		}
	}

	// Defaults: America/New_York, postHour=0, postDelay=10s.
	cfg, err := parseConfig(mapLookup(map[string]string{
		"DISCORD_TOKEN": "tok-1",
	}))
	if err != nil {
		t.Fatalf("default parseConfig failed: %v", err)
	}
	if cfg.location == nil || cfg.location.String() != "America/New_York" {
		t.Fatalf("default location = %v, want America/New_York", cfg.location)
	}
	if cfg.postHour != 0 || cfg.postDelay != 10*time.Second {
		t.Fatalf("default schedule = (hour=%d, delay=%v), want (0, 10s)", cfg.postHour, cfg.postDelay)
	}

	// Valid overrides.
	cfg, err = parseConfig(mapLookup(map[string]string{
		"DISCORD_TOKEN":             "Bot tok-2",
		"ANIDAY_TIMEZONE":           "Asia/Tokyo",
		"ANIDAY_POST_HOUR":          "14",
		"ANIDAY_POST_DELAY_SECONDS": "45",
	}))
	if err != nil {
		t.Fatalf("override parseConfig failed: %v", err)
	}
	if cfg.token != "tok-2" || cfg.location.String() != "Asia/Tokyo" || cfg.postHour != 14 || cfg.postDelay != 45*time.Second {
		t.Fatalf("unexpected override config: %+v", cfg)
	}

	// No fallback from legacy ANIDAY_POST_HOUR_UTC.
	cfg, err = parseConfig(mapLookup(map[string]string{
		"DISCORD_TOKEN":        "tok-3",
		"ANIDAY_POST_HOUR_UTC": "6",
	}))
	if err != nil {
		t.Fatalf("legacy env parseConfig failed: %v", err)
	}
	if cfg.postHour != 0 {
		t.Fatalf("expected no fallback from ANIDAY_POST_HOUR_UTC, got postHour=%d", cfg.postHour)
	}

	// Invalid inputs fail closed.
	invalidCases := []struct {
		name    string
		env     map[string]string
		wantErr string
	}{
		{
			name:    "Local timezone rejected",
			env:     map[string]string{"DISCORD_TOKEN": "tok", "ANIDAY_TIMEZONE": "Local"},
			wantErr: "not Local",
		},
		{
			name:    "lowercase local timezone rejected",
			env:     map[string]string{"DISCORD_TOKEN": "tok", "ANIDAY_TIMEZONE": "local"},
			wantErr: "not Local",
		},
		{
			name:    "invalid timezone rejected",
			env:     map[string]string{"DISCORD_TOKEN": "tok", "ANIDAY_TIMEZONE": "Mars/Olympus_Mons"},
			wantErr: "ANIDAY_TIMEZONE",
		},
		{
			name:    "hour below range",
			env:     map[string]string{"DISCORD_TOKEN": "tok", "ANIDAY_POST_HOUR": "-1"},
			wantErr: "ANIDAY_POST_HOUR",
		},
		{
			name:    "hour above range",
			env:     map[string]string{"DISCORD_TOKEN": "tok", "ANIDAY_POST_HOUR": "24"},
			wantErr: "ANIDAY_POST_HOUR",
		},
		{
			name:    "non-numeric hour",
			env:     map[string]string{"DISCORD_TOKEN": "tok", "ANIDAY_POST_HOUR": "abc"},
			wantErr: "ANIDAY_POST_HOUR",
		},
		{
			name:    "delay below range",
			env:     map[string]string{"DISCORD_TOKEN": "tok", "ANIDAY_POST_DELAY_SECONDS": "-1"},
			wantErr: "ANIDAY_POST_DELAY_SECONDS",
		},
		{
			name:    "delay above range",
			env:     map[string]string{"DISCORD_TOKEN": "tok", "ANIDAY_POST_DELAY_SECONDS": "60"},
			wantErr: "ANIDAY_POST_DELAY_SECONDS",
		},
		{
			name:    "non-numeric delay",
			env:     map[string]string{"DISCORD_TOKEN": "tok", "ANIDAY_POST_DELAY_SECONDS": "xyz"},
			wantErr: "ANIDAY_POST_DELAY_SECONDS",
		},
	}

	for _, tc := range invalidCases {
		_, err := parseConfig(mapLookup(tc.env))
		if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
			t.Fatalf("%s: got err=%v, want substring %q", tc.name, err, tc.wantErr)
		}
	}
}

func TestParseConfigInternalSubmitAPI(t *testing.T) {
	secret := strings.Repeat("s", minInternalSecretBytes)
	cases := []struct {
		name     string
		addr     string
		secret   string
		wantErr  bool
		wantAddr string
	}{
		{"disabled when address unset", "", "", false, ""},
		{"secret ignored when address unset", "", "short", false, ""},
		{"enabled with 32-byte secret", ":8091", secret, false, ":8091"},
		{"missing secret", ":8091", "", true, ""},
		{"secret one byte short", ":8091", secret[1:], true, ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := parseConfig(func(key string) string {
				return map[string]string{
					"DISCORD_TOKEN":                 "tok",
					"ANIDAY_INTERNAL_ADDR":          tc.addr,
					"ANIDAY_INTERNAL_SUBMIT_SECRET": tc.secret,
				}[key]
			})
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tc.wantErr)
			}
			if err == nil && cfg.internalAddr != tc.wantAddr {
				t.Fatalf("internalAddr = %q, want %q", cfg.internalAddr, tc.wantAddr)
			}
			if err == nil && tc.wantAddr != "" && string(cfg.internalSecret) != tc.secret {
				t.Fatalf("internalSecret not kept verbatim")
			}
		})
	}
}
