# AniDay2

Pure-Go Discord bot for browsing, moderating community submissions, and automatically posting daily anime and manga calendar entries from an AniDay SQLite archive.

## Features

- **Pure Go (`CGO_ENABLED=0`)**: built on `github.com/bwmarrin/discordgo` and `modernc.org/sqlite` (WAL mode, no external database server).
- **Stateless Pagination Buttons**: `More`/`Less`, `Back`, and `Next` encode state directly into button `custom_id`s, surviving bot restarts with zero in-memory collectors.
- **Community `/submit` Moderation Workflow**: users submit calendar images with optional title/type/NSFW metadata. Images are capped at 8 MB, accounts must be at least 3 months old (from the Discord snowflake), and each user may submit once per day (resetting at midnight in `ANIDAY_TIMEZONE`, stored durably in SQLite so it survives restarts). Failed submissions (invalid, unsupported, too large, duplicate or errored) are limited to 5 per user per rolling hour across Discord and the web, held in memory. Queue caps are 100 pending globally and 5 pending per user. The bot strips image metadata (keeping colour data and orientation), converts APNG to a looping GIF, deduplicates by SHA-256 and perceptual dHash (Hamming <= 8), enriches metadata via a paced/cached AniList GraphQL client, stages files to `<ANIDAY_DATA_DIR>/pending/`, and posts interactive review cards with `Approve`, `Edit Details`, `Edit Synopsis`, and `Reject` controls. Approve and reject send the submitter a best-effort AniDay DM (skipped silently when Discord does not allow the DM, for example with no shared server).
- **Dual-Gate NSFW Controls**: NSFW entries are disabled by default. Even after a server administrator runs `/nsfw on`, NSFW entries appear only in age-restricted (NSFW-marked) channels or threads inside age-restricted parent channels.
- **70% Cloudflare R2 Free-Tier Budget Guard & Local Failover**: serves local images from `<ANIDAY_DATA_DIR>/images/` or links to Cloudflare R2 when `ANIDAY_R2_PUBLIC_BASE_URL` is configured. `R2Guard` caps storage (7 GB), monthly Class A ops (700k), and monthly Class B reads (7M) at 70% of Cloudflare's free tier, optionally reconciles with Cloudflare GraphQL analytics every 15 minutes, and automatically fails over to local Discord attachment uploads if the read budget is exhausted.
- **Idempotent Daily Scheduler**: posts once per calendar day at each guild's configured hour and sub-minute delay in `ANIDAY_TIMEZONE` (default `00:00:10 America/New_York`), tracking `last_posted_date` to prevent duplicate broadcasts across restarts.

## Project Structure

```text
.
├── .env.example
├── go.mod
├── cmd/
│   └── aniday/
│       ├── main.go              # Dependency wiring, background loops, graceful shutdown
│       └── config.go            # Optional env-file loader (Doppler-safe) and validation
├── submitapi/
│   ├── types.go                 # Pelican House web contract: Meta, Result, statuses, limits
│   └── sign.go                  # HMAC-SHA256 request signing and verification
└── internal/
    ├── models/
    │   └── models.go            # Entry, Subscription, Submission, AniList, R2Usage structs
    ├── store/
    │   ├── sqlite.go            # WAL SQLite open and immediate-transaction helper
    │   ├── schema.go            # Idempotent DDL and migrations
    │   ├── entries.go           # Day lookup, random lookup, and index calculation
    │   ├── subscriptions.go     # Per-guild auto and NSFW subscription queries
    │   ├── submissions.go       # Atomic pending submission creation and queries
    │   ├── submissions_decide.go# Pending update, approve, reject, and cleanup queries
    │   ├── submission_codec.go  # Submission row scanning, column list, and unique-error mapping
    │   ├── anilist_cache.go     # Shared SQLite AniList cache (id and title keys)
    │   ├── storage.go           # BlobStore interface and LocalStore with R2 failover
    │   ├── r2_guard.go          # SQLite-backed 70% R2 budget guard
    │   └── r2_poller.go         # Optional Cloudflare R2 GraphQL analytics poller
    ├── media/
    │   ├── download.go          # SSRF-safe Discord CDN attachment downloader
    │   ├── phash.go             # Image pixel-bomb guard, SHA-256, and 9x8 dHash
    │   ├── strip.go             # StripMetadata format dispatch and animation limits
    │   ├── strip_jpeg.go        # JPEG metadata strip (keeps ICC, Adobe, Orientation)
    │   ├── strip_png.go         # PNG chunk strip (keeps colour and HDR chunks)
    │   ├── strip_gif.go         # GIF extension strip and forced infinite loop
    │   ├── strip_webp.go        # WebP EXIF/XMP strip and animated WebP rejection
    │   ├── exif_orient.go       # EXIF Orientation reader and minimal TIFF writer
    │   ├── apng.go              # APNG frame parser and per-frame PNG decoder
    │   ├── apng_gif.go          # APNG to looping GIF: compositing and frame streaming
    │   ├── gif_palette.go       # Sampled colour histogram and median-cut global palette
    │   └── gif_quantize.go      # Cached nearest-colour lookup and Floyd-Steinberg dither
    ├── anilist/
    │   ├── client.go            # Paced, cached AniList GraphQL v2 client
    │   ├── codec.go             # Response normalization and HTML cleanup
    │   ├── pacer.go             # Polite request pacer
    │   └── transport.go         # Retry and Retry-After backoff transport
    ├── helpers/
    │   ├── dates.go             # User date parsing (MM-DD, Dec 08, Feb 29, yesterday)
    │   ├── buttons.go           # Stateless pagination button codec and action row
    │   ├── embeds.go            # Entry payload and R2-to-local failover attachment builder
    │   ├── format.go            # Synopsis spoiler sanitization, info formatting, name escaping
    │   ├── review_buttons.go    # Moderation review button codec and action row
    │   └── review_embeds.go     # Moderator review card embed (submitter and source are private here)
    ├── intapi/
    │   ├── server.go            # Internal submit API server, timeouts, graceful shutdown
    │   └── submit.go            # HMAC-verified multipart decode into SubmitImage
    ├── commands/
    │   ├── registry.go          # Slash command definitions for bulk overwrite
    │   ├── daily.go             # /daily, /yesterday, /random, and button handlers
    │   ├── admin.go             # /auto and /nsfw handlers with server-side permission checks
    │   ├── discord.go           # Dual-gate NSFW check and Discord response helpers
    │   ├── account_age.go       # Snowflake creation time and 3-month account-age rule
    │   ├── submit.go            # /submit command handler (Discord checks, download)
    │   ├── submit_input.go      # /submit option parsing and Discord-only input checks
    │   ├── submit_service.go    # SubmitImage: shared submit rules for Discord and web
    │   ├── submit_messages.go   # Every user-facing submit status message
    │   ├── submit_review.go     # Review button handlers (approve, edit, synopsis, reject)
    │   ├── submit_notify.go     # Best-effort approve/reject DMs to the submitter
    │   ├── submit_modals.go     # Review edit modal builders and submit handlers
    │   ├── submit_modal_codec.go# Modal inputs, custom IDs, and field parse/format helpers
    │   └── submit_helpers.go    # Shared dedupe, AniList, reviewer auth, and card updates
    └── events/
        ├── interactions.go      # Interaction router (commands, buttons, modals)
        ├── scheduler.go         # Daily timezone-aware broadcast ticker
        └── guild.go             # GuildDelete cleanup handler
```

## Slash Commands

| Command | Access | Description |
|---|---|---|
| `/daily [date]` | Everyone | Show AniDay entries for today (`ANIDAY_TIMEZONE`, default Eastern) or an optional date (`MM-DD`, `Dec 08`, `yesterday`, `Feb 29`). |
| `/yesterday` | Everyone | Show AniDay entries from yesterday (`ANIDAY_TIMEZONE`, default Eastern). |
| `/random` | Everyone | Show a random entry from the archive with pagination for its calendar day. |
| `/submit <image> <date> [title] [media_type] [nsfw]` | Everyone | Submit an image for moderator review (requires `ANIDAY_REVIEW_CHANNEL_ID`). |
| `/auto on` / `/auto off` | Manage Server | Enable or disable automatic daily posts in the current channel. |
| `/nsfw on` / `/nsfw off` | Administrator | Allow or disallow NSFW entries in age-restricted channels for this server. |

## Environment Variables & Doppler

Process environment variables always take precedence over env files (`os.LookupEnv`), so Doppler works out of the box without editing files:

```bash
doppler run -- ./aniday
```

Without Doppler, AniDay2 optionally loads `ANIDAY_ENV_FILE` (errors if explicitly set and missing), or defaults to `~/.config/aniday/env` followed by `./.env` (missing defaults are ignored). Copy `.env.example` to `.env` (never commit `.env`) and configure:

| Variable | Default | Description |
|---|---|---|
| `DISCORD_TOKEN` | (required) | Discord bot token. |
| `ANIDAY_ENV_FILE` | (optional) | Explicit env file path (overrides `~/.config/aniday/env` and `./.env`). |
| `ANIDAY_DATA_DIR` | `./data` | Directory containing `aniday.db`, `images/`, and `pending/`. |
| `ANIDAY_DB_PATH` | `<ANIDAY_DATA_DIR>/aniday.db` | Optional explicit path to the SQLite database. |
| `ANIDAY_TIMEZONE` | `America/New_York` | IANA timezone for daily posts, `/daily` / `/yesterday` rollover and the once-per-day submit limit reset (`Local` is rejected). |
| `ANIDAY_POST_HOUR` | `0` | Default hour (`0` to `23` in `ANIDAY_TIMEZONE`) used when `/auto on` subscribes a guild. |
| `ANIDAY_POST_DELAY_SECONDS` | `10` | Sub-minute delay (`0` to `59` seconds past the scheduled hour) before posting. |
| `ANIDAY_GUILD_ID` | (empty) | Optional guild ID for instant slash-command registration during development. |
| `ANIDAY_REVIEW_CHANNEL_ID` | (empty) | Discord channel ID for `/submit` moderation cards (disables `/submit` when unset). |
| `ANIDAY_OWNER_USER_ID` | (empty) | Optional Discord user ID granted moderator access in the review channel. |
| `ANIDAY_R2_PUBLIC_BASE_URL` | (empty) | Optional public Cloudflare R2 base URL. Enables CDN URLs with local attachment failover. |
| `ANIDAY_R2_MAX_STORAGE_BYTES` | `7000000000` | 70% R2 storage cap in bytes (7 GB). |
| `ANIDAY_R2_MAX_CLASS_A_OPS` | `700000` | 70% monthly R2 Class A op cap. |
| `ANIDAY_R2_MAX_CLASS_B_OPS` | `7000000` | 70% monthly R2 Class B read op cap. |
| `ANIDAY_R2_INITIAL_STORAGE_BYTES` | `0` | Optional one-time initial stored byte seed for an existing bucket. |
| `ANIDAY_CF_ACCOUNT_ID` | (empty) | Cloudflare account ID for 15-minute R2 GraphQL analytics reconciliation. |
| `ANIDAY_R2_BUCKET_NAME` | (empty) | R2 bucket name for analytics reconciliation. |
| `ANIDAY_CF_API_TOKEN` | (empty) | Cloudflare API token with R2 Analytics read access (falls back to `CLOUDFLARE_ANIDAY_R2`). |
| `ANIDAY_INTERNAL_ADDR` | (empty) | Listen address (e.g. `:8091`) for the internal submit API used by the Pelican House web front end. Empty disables it. Bind it only on an internal network. |
| `ANIDAY_INTERNAL_SUBMIT_SECRET` | (empty) | Shared HMAC-SHA256 secret (at least 32 bytes, used verbatim) that the web signs requests with. Required when `ANIDAY_INTERNAL_ADDR` is set. |

## Internal Submit API (Pelican House)

When `ANIDAY_INTERNAL_ADDR` is set, the bot serves `POST /internal/v1/submissions` for the Pelican House web front end. It is meant for an internal-only Docker network and is never published.

- **Auth**: `X-Submit-Timestamp` (Unix seconds, within 300 s either way) and `X-Submit-Signature`, the 64-hex-character HMAC-SHA256 from `submitapi.Sign` over `v2`, the timestamp, the exact `Content-Type` header (so the multipart boundary is signed) and the SHA-256 of the raw body, keyed with `ANIDAY_INTERNAL_SUBMIT_SECRET`. A missing, stale or malformed timestamp or signature header gets 401 before the body is read; a signature that does not match gets 401 after.
- **Body**: `multipart/form-data` with a `meta` part (JSON `submitapi.Meta`, at most 4 KiB) and an `image` part (at most 8 MB). Malformed requests get 400; oversize ones get 413.
- **Result**: every business outcome is HTTP 200 with a JSON `submitapi.Result` (`status`, `message`, `day_label`, `submission_id`). The bot applies the same rules as `/submit` and records the source as `web`, shown as `Source: pelicanhouse.cc` on the review card.
- **Shutdown**: on SIGTERM the API stops accepting requests and waits up to 70 s (the 20 s request read timeout plus the 50 s worst case of one submission, `commands.MaxSubmitDuration`) for in-flight submissions to finish. Docker sends SIGKILL after 10 s by default, so set `stop_grace_period: 80s` (at least 70 s) on the bot service in compose. On startup the bot deletes pending submissions older than 10 minutes that never got a review card, along with their staged files, and logs how many it removed.

## Local vs Cloudflare R2 Serving & 70% Budget Guard

- **Local mode** (`ANIDAY_R2_PUBLIC_BASE_URL` unset): `LocalStore` reads `<ANIDAY_DATA_DIR>/images/<storage_key>` with path-traversal protection and uploads the image as a Discord `attachment://` file.
- **R2 mode** (`ANIDAY_R2_PUBLIC_BASE_URL` set, e.g. `https://cdn.example.com`): `LocalStore.TryPublicURL` reserves 1 monthly Class B read from SQLite-backed `R2Guard` before returning `<base>/<storage_key>`.
- **Automatic failover**: when the 70% monthly Class B read cap is reached (or R2 guard checks fail), AniDay2 logs a throttled once-per-hour warning and automatically falls back to reading the local file and uploading it as a Discord attachment. When the UTC month rolls over, R2 serving resumes cleanly and pagination strips prior attachments.

## Build, Cross-Compile (Raspberry Pi 3B), and Test

```bash
go test -race -count=1 ./...
go vet ./...
CGO_ENABLED=0 go build ./cmd/aniday
```

Cross-compile a static binary for Raspberry Pi 3B (64-bit ARMv8) and run with a memory cap:

```bash
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags="-s -w" -o aniday-linux-arm64 ./cmd/aniday
GOMEMLIMIT=512MiB doppler run -- ./aniday-linux-arm64
```

The legacy TypeScript version is preserved on the `deprecated-typescript` branch.
