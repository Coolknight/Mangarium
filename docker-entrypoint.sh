#!/bin/sh
# The image starts as root so this script can fix up ownership before
# running Mangarium as an unprivileged user - the app itself never runs as
# root. This matters because /library and /data are normally bind-mounted
# from the host: if a mount path doesn't exist yet, Docker creates it as
# root:root, and a container baked with one fixed non-root UID/GID would
# never be able to write there. PUID/PGID let you match whatever user
# already owns your manga library on the host instead.
set -e

PUID="${PUID:-1000}"
PGID="${PGID:-1000}"

if [ "$(id -u)" = "0" ]; then
	# /data holds only Mangarium's own SQLite database - safe and cheap to
	# take ownership of outright, unlike /library which can be an entire
	# user media collection we have no business chown -R'ing.
	mkdir -p "$MANGARIUM_DATA_DIR"
	chown -R "$PUID:$PGID" "$MANGARIUM_DATA_DIR"

	# Deliberately not touching /library here, even to mkdir it: if it's
	# missing entirely (the user forgot -v .../manga:/library), Mangarium
	# itself fails fast at startup with a clear error instead of silently
	# organizing into an empty, ephemeral directory. A bind-mounted path
	# that doesn't exist yet on the host is already created as the mount
	# point by Docker before we even get here, so this only affects the
	# "no volume given at all" mistake - which is exactly the case we want
	# to surface, not paper over. Ownership is also left alone: PUID/PGID
	# has to be set to match whoever already owns the library on the host,
	# the same convention tools like Sonarr/Radarr/Komga use.

	exec su-exec "$PUID:$PGID" /usr/local/bin/mangarium "$@"
fi

# Already running as non-root (e.g. `docker run --user`) - nothing to fix
# up, just run the app directly.
exec /usr/local/bin/mangarium "$@"
