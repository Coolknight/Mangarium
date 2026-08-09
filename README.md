# Mangarium

Mangarium organizes messy manga/comic libraries into a clean, consistent structure: zero-padded
chapter/volume names, `ComicInfo.xml` metadata written straight into your `.cbz` files, and junk
files cleaned up — all identified automatically via [AniList](https://anilist.co),
[MangaDex](https://mangadex.org), or [MangaUpdates](https://www.mangaupdates.com) for manga, or
[Comic Vine](https://comicvine.gamespot.com) / [Metron](https://metron.cloud) for Western
comics/graphic novels. It runs as a single Docker container with a web UI, so you point it at your
library volume and drive everything from the browser.

None of this would be possible without those sites offering free (or, for Comic Vine/Metron, at
least accessible with a free account) public APIs for exactly this kind of thing. If Mangarium
saves you some time, consider paying them a visit, browsing a series, or supporting them directly
— they're doing the actual work of cataloguing this stuff and they deserve the traffic.

## What it does

Given a folder like this, full of chapters named however the release group felt like naming them:

```
Dragon Ball {AniList-223}/
├── Dragon Ball - c001 (v01) - p000 [SomeGroup].cbz
├── Dragon Ball - c002 (v01).cbz
├── Dragon Ball c045.cbz
└── Dragon Ball Vol.05.cbz          # already a whole-volume archive
```

Mangarium turns it into this:

```
Dragon Ball {AniList-223}/
├── Chapter 045.cbz
├── Volume 01/
│   ├── Chapter 001.cbz
│   └── Chapter 002.cbz
└── Volume 05.cbz
```

Along the way it:

- **Identifies the series** from a `{Provider-ID}` tag in the folder name — see below.
- **Renames chapters/volumes** with zero-padding sized to the series' actual length (`Chapter
  001` … `Chapter 519`, plus split-chapter suffixes like `Chapter 032.5`).
- **Groups chapters into volume folders**, or writes metadata directly into a `.cbz` that already
  is a whole volume, without wrapping it in a redundant folder.
- **Writes `ComicInfo.xml` into every `.cbz`**, merging any metadata already in the file with
  freshly-fetched provider data (provider data wins on conflicts, nothing else is discarded).
- **Deletes junk** — `Thumbs.db`, `.DS_Store`, `__MACOSX/`, `desktop.ini`, etc. — wherever it finds
  it, including inside archives.

Mangarium doesn't download a poster/cover image into the folder — reader apps like Kavita can
mistake a loose image file sitting next to the volume folders for its own separate series, so it's
left out entirely (and any `poster.*` a previous version wrote is deleted automatically the next
time you organize that folder).

## Tagging a series

Add `{Provider-ID}` to the end of a folder's name to tell Mangarium which series it is:

| Provider | Tag format | ID looks like | Example |
|---|---|---|---|
| [AniList](https://anilist.co) | `{AniList-<id>}` | small integer | `Dragon Ball {AniList-30042}` |
| [MangaDex](https://mangadex.org) | `{MangaDex-<uuid>}` | UUID | `One Piece {MangaDex-a1c7c817-4e59-43b7-9365-09675a149a6f}` |
| [MangaUpdates](https://www.mangaupdates.com) | `{MangaUpdates-<id>}` | large integer (or the base36 slug from its URL) | `Naruto {MangaUpdates-17360452316}` |
| [Comic Vine](https://comicvine.gamespot.com) | `{ComicVine-<id>}` | `4050-<number>` | `Batman {ComicVine-4050-1234}` |
| [Metron](https://metron.cloud) | `{Metron-<id>}` | integer | `Saga {Metron-1234}` |

Find the ID in the series' URL on that site (for [MangaDex](https://mangadex.org), the UUID right
after `/title/`; for [AniList](https://anilist.co), the number right after `/manga/`; for
[Comic Vine](https://comicvine.gamespot.com), the `4050-...` right after `/volume/`; for
[Metron](https://metron.cloud), the number right after `/series/`). No tag? Mangarium still
renames/groups files by filename alone, it just can't fetch metadata.

Comic Vine and Metron need credentials configured before they'll show up as an option in the
tagging dialog or accept a tag at all - see the `COMICVINE_API_KEY` / `METRON_USERNAME` /
`METRON_PASSWORD` rows in [Configuration](#configuration). Since Western comics don't have a
manga-style "chapters grouped into a volume" convention Mangarium can query for, tagging with
either only fetches title/summary/genre/publisher metadata for `ComicInfo.xml` - individual issues
still get renamed and zero-padded, but stay ungrouped at the series root unless their own filename
carries its own volume marker.

## Running it

Docker images are published to
[`coolknight/mangarium`](https://hub.docker.com/r/coolknight/mangarium) for `linux/amd64` and
`linux/arm64`.

```bash
docker run -d \
  --name mangarium \
  -p 8080:8080 \
  -e PUID=1000 -e PGID=1000 \
  -v /path/to/your/manga:/library \
  -v ./mangarium-data:/data \
  coolknight/mangarium:latest
```

Then open `http://localhost:8080`. Or with Compose:

```yaml
services:
  mangarium:
    image: coolknight/mangarium:latest
    container_name: mangarium
    ports:
      - "8080:8080"
    environment:
      - PUID=1000
      - PGID=1000
    volumes:
      - /path/to/your/manga:/library
      - ./mangarium-data:/data
    restart: unless-stopped
```

`/library` is the root Mangarium is allowed to browse and organize — mount your library there
read-write. `/data` holds its SQLite database (task history/queue, cached provider lookups); mount
it on a persistent volume so the task queue survives a restart.

Set `PUID`/`PGID` to the user that already owns your manga library on the host (run `id` as that
user to find out — `1000`/`1000` is the default first regular user on most Linux distros, so it's
also this image's default). The container starts as root only to fix up ownership of its own
`/data`, then immediately drops to `PUID:PGID` before running Mangarium — it never touches
`/library`'s ownership, so `PUID`/`PGID` has to actually match for it to read/write your files.
This is the same convention tools like Sonarr, Radarr, and Komga use, and it's what makes a fresh
`/data` bind-mount work even though Docker creates missing bind-mount directories as `root:root` by
default (which would otherwise make Mangarium fail to create its own SQLite database on first run).

### Configuration

All configuration is via environment variables:

| Variable | Default | Meaning |
|---|---|---|
| `MANGARIUM_LIBRARY_ROOT` | `/library` | Root directory the UI can browse/organize |
| `MANGARIUM_DATA_DIR` | `/data` | Where the SQLite database lives |
| `MANGARIUM_PORT` | `8080` | HTTP port |
| `MANGARIUM_WORKERS` | `2` | Number of folders organized concurrently |
| `MANGARIUM_LOG_LEVEL` | `info` | `debug`, `info`, `warn`, or `error` |
| `PUID` / `PGID` | `1000` / `1000` | User/group Mangarium runs as inside the container — match whoever owns your library on the host |
| `ADMIN_USERNAME` / `ADMIN_PASSWORD` | unset | If both are set, the web UI requires signing in with these credentials. If either is unset, there's no login and the UI is open to anyone who can reach it — fine on a trusted LAN, not if it's exposed further. |
| `COMICVINE_API_KEY` | unset | Enables the [Comic Vine](https://comicvine.gamespot.com) provider for Western comics/graphic novels. Get a free key at comicvine.gamespot.com/api/ (sign in, your key is shown on that page). Left unset, Comic Vine simply doesn't appear as a tagging option. |
| `METRON_USERNAME` / `METRON_PASSWORD` | unset | Enables the [Metron](https://metron.cloud) provider (community-run, open alternative to Comic Vine). Both must be set - they're a free metron.cloud account's own login, not a separate API key. Left unset, Metron doesn't appear as a tagging option. |

### Using the web UI

1. **Library** tab — browse into your library (double-click or click a folder name to open it,
   breadcrumbs to go back). Files are listed alongside folders for visibility, but only folders can
   be checked/organized. Check the boxes next to whichever series folders you want organized
   (across as many subfolders as you like — selection persists while you navigate), then hit
   **Organize**. A folder already shows a ✓ next to its name once it's been organized and nothing's
   touched its contents since — the badge disappears again if you drop in a new chapter or
   otherwise change the folder outside Mangarium.
2. **Tagging** — an untagged folder shows a **+ Add tag** button that opens a search dialog instead
   of making you copy an ID by hand: it defaults to [MangaDex](https://mangadex.org) (switchable)
   and searches using the folder's own name, showing full titles and cover art so you can pick the
   right match, or type a different query if the folder name doesn't match well. A tagged folder
   shows its `{Provider-ID}`
   as a badge (click it to open the series on that provider) with a **✕** next to it to remove the
   tag — no OS/file access needed for either direction.
3. **Tasks** tab — every queued/running/finished job, live progress, and an expandable log per
   task. **Cancel** stops a task: if it hasn't started yet, it's cancelled immediately; if it's
   mid-run, Mangarium always finishes the chapter/volume it's currently rewriting before stopping
   — it never leaves a half-unzipped archive — but chapters it hasn't reached yet stay as they
   were. The UI warns you about this before you confirm. A finished task shows **Redo** (queues
   the same folder again — safe any time, already-correct files are a no-op) and **Remove**
   (deletes just that history entry, not anything on disk); **Clear finished** at the top clears
   every finished task's history in one go, active ones untouched. A run that finishes with some
   files it couldn't organize (see the log for why) shows **WARNING** instead of **COMPLETED** if
   under a quarter of the files failed, or **FAILED** if a quarter or more did.

## Building it yourself

Requires Go 1.25+ and Node 22+.

```bash
make build   # builds web/ with npm, then embeds it and builds the Go binary at bin/mangarium
make run     # build + run against ./testdata (set MANGARIUM_LIBRARY_ROOT to point elsewhere)
make test    # go vet + go test + frontend lint
make docker  # docker build -t coolknight/mangarium:latest .
```

The Go binary embeds the built frontend via `go:embed` (see `web/embed.go`), so `web/dist` must
exist before `go build` — that's what `make frontend` (a dependency of `make build`) does. Running
`go build ./...` directly without ever having built the frontend will fail with a missing-file
embed error; run `cd web && npm install && npm run build` first if you're not using `make`.

For frontend-only development with hot reload against an already-running backend:

```bash
go run ./cmd/mangarium &         # backend on :8080
cd web && npm install && npm run dev   # UI on :5173, proxies /api to :8080
```

### CI/CD

- `.github/workflows/ci.yml` runs on every push/PR: Go vet+test, frontend lint+build, and a
  Docker build (no push) — sanity-checks a PR before merge.
- `.github/workflows/docker-publish.yml` builds the multi-arch image and pushes it to Docker Hub
  only when you push a version tag like `v1.2.3` (tagged `1.2.3`, `1.2`, `1`, and `latest`) — plain
  pushes to `main` are validated by `ci.yml` above but don't publish anything, so day-to-day
  commits don't ship an image. Cut a tag when you actually want a release out. It needs two
  repository secrets under **Settings → Secrets and variables → Actions**:
  - `DOCKERHUB_USERNAME` — your Docker Hub username
  - `DOCKERHUB_TOKEN` — a Docker Hub access token (**Account Settings → Security → New Access
    Token**), not your account password

## Project structure

```
cmd/mangarium/        entrypoint: config from env, wires everything together, graceful shutdown
internal/
  model/               shared types (SeriesRef, SeriesMetadata, Task, ParsedFile, ...)
  parser/              folder-tag and filename parsing, trash-file detection
  scanner/              walks the library / a series folder into model types
  providers/            AniList, MangaDex, MangaUpdates, Comic Vine, Metron clients behind one
                        Provider interface
  comicinfo/            reads/writes/merges ComicInfo.xml inside a .cbz (rebuild-and-replace)
  organizer/            the actual filesystem work: rename, group into volumes, inject
                         ComicInfo, delete junk; cancellable between files
  store/                SQLite persistence for tasks, logs, a provider-lookup cache, and a
                         signature of each folder's contents as of its last successful organize
  task/                 background worker pool on top of store + organizer, with cancellation
  auth/                 optional cookie-session login gated by ADMIN_USERNAME/ADMIN_PASSWORD
  api/                  REST API (browse/tag/untag/search/tasks/auth) consumed by the frontend
  server/               wires the API and the embedded frontend into one http.Handler
web/                   React + Vite + TypeScript frontend (dark theme); embed.go embeds web/dist
```

## Known limitations

- **`.cbr`/`.rar` archives** are renamed and moved into place like any other chapter, but
  Mangarium doesn't inject `ComicInfo.xml` into them — there's no actively maintained free RAR
  encoder to safely rewrite them with. Convert them to `.cbz` with an external tool first if you
  want metadata written in.
- Chapter/volume totals come from the provider when available; [AniList](https://anilist.co) in particular only reports
  them once a series is marked `FINISHED`, so ongoing series fall back to the highest
  chapter/volume number Mangarium actually finds on disk for zero-padding width.
- **Comic Vine/Metron give no chapter→volume mapping** (same as MangaUpdates) - unlike MangaDex,
  neither has an API concept of "these issues are collected into this volume", so tagging a
  Western comic with either only groups issues that already carry their own volume marker in the
  filename.

## License

See [LICENSE](LICENSE).
