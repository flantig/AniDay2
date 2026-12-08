# AniDay2

Pure-Go Discord bot for browsing and automatically posting daily anime and manga calendar entries from an AniDay SQLite archive.

## Features

- **Pure Go (`CGO_ENABLED=0`)**: built on `github.com/bwmarrin/discordgo` and `modernc.org/sqlite` (WAL mode, no external database server).
- **Stateless Pagination Buttons**: `More`/`Less`, `Back`, and `Next` encode state directly into button `custom_id`s, surviving bot restarts with zero in-memory collectors.
- **Dual-Gate NSFW Controls**: NSFW entries are disabled by default. Even after a server administrator runs `/nsfw on`, NSFW entries appear only in age-restricted (NSFW-marked) channels or threads inside age-restricted parent channels.
- **Local or Cloud Image Serving**: serves local images from `<ANIDAY_DATA_DIR>/images/` as Discord attachments, or links directly to Cloudflare R2 when `ANIDAY_R2_PUBLIC_BASE_URL` is configured.
- **Idempotent Daily Scheduler**: posts once per UTC day at each guild's configured UTC hour, tracking `last_posted_date` to prevent duplicate broadcasts across restarts.

## Project Structure

```text
.
├── .env.example
├── go.mod
├── cmd/
│   └── aniday/
│       └── main.go              # Env config, dependency wiring, graceful shutdown
└── internal/
    ├── models/
    │   └── models.go            # Entry and Subscription structs (aniday-backfill schema)
    ├── store/
    │   ├── sqlite.go            # WAL SQLite open, schema init, idempotent migration
    │   ├── entries.go           # Day lookup, random lookup, and index calculation
    │   ├── subscriptions.go     # Per-guild auto and NSFW subscription queries
    │   └── storage.go           # BlobStore interface and local/R2 LocalStore
    ├── helpers/
    │   ├── dates.go             # User date parsing (MM-DD, Dec 08, Feb 29, yesterday)
    │   ├── buttons.go           # Stateless button custom_id codec and action row builder
    │   └── embeds.go            # Shared embed, spoiler synopsis, and attachment builder
    ├── commands/
    │   ├── registry.go          # Slash command definitions for bulk overwrite
    │   ├── daily.go             # /daily, /yesterday, /random, and button handlers
    │   ├── admin.go             # /auto and /nsfw handlers with server-side permission checks
    │   └── discord.go           # Dual-gate NSFW check and Discord response helpers
    └── events/
        ├── interactions.go      # Interaction router (commands and buttons)
        ├── scheduler.go         # Daily UTC broadcast ticker
        └── guild.go             # GuildDelete cleanup handler
```

## Slash Commands

| Command | Access | Description |
|---|---|---|
| `/daily [date]` | Everyone | Show AniDay entries for today UTC or an optional date (`MM-DD`, `Dec 08`, `yesterday`, `Feb 29`). |
| `/yesterday` | Everyone | Show AniDay entries from yesterday (UTC). |
| `/random` | Everyone | Show a random entry from the archive with pagination for its calendar day. |
| `/auto on` / `/auto off` | Manage Server | Enable or disable automatic daily posts in the current channel. |
| `/nsfw on` / `/nsfw off` | Administrator | Allow or disallow NSFW entries in age-restricted channels for this server. |

## Environment Variables

Copy `.env.example` to `.env` (never commit `.env`) and set:

| Variable | Default | Description |
|---|---|---|
| `DISCORD_TOKEN` | (required) | Discord bot token. |
| `ANIDAY_DATA_DIR` | `./data` | Directory containing `aniday.db` and `images/`. |
| `ANIDAY_DB_PATH` | `<ANIDAY_DATA_DIR>/aniday.db` | Optional explicit path to the SQLite database. |
| `ANIDAY_POST_HOUR_UTC` | `6` | Default UTC hour (`0` to `23`) used when `/auto on` subscribes a guild. |
| `ANIDAY_GUILD_ID` | (empty) | Optional guild ID for instant slash-command registration during development. |
| `ANIDAY_R2_PUBLIC_BASE_URL` | (empty) | Optional public Cloudflare R2 base URL. When set, embeds use public URLs instead of uploading local attachments. |

## Local vs Cloudflare R2 Serving

- **Local mode** (`ANIDAY_R2_PUBLIC_BASE_URL` unset): `LocalStore` reads `<ANIDAY_DATA_DIR>/images/<storage_key>` with path-traversal protection and uploads the image as a Discord `attachment://` file.
- **R2 mode** (`ANIDAY_R2_PUBLIC_BASE_URL` set, e.g. `https://cdn.example.com`): `LocalStore.UsesPublicURL()` returns `true` and embeds reference `<base>/<storage_key>` directly without local file reads or attachment re-uploads.

## Build and Test

```bash
go test -race -count=1 ./...
go vet ./...
CGO_ENABLED=0 go build ./cmd/aniday
```

The legacy TypeScript version is preserved on the `deprecated-typescript` branch.
