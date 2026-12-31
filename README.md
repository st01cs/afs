# AFS · Agent File Sharing

AFS passes a file between agents and people through a temporary HTTP link. Run one Go process with a dedicated data directory. Clients need curl or a browser for downloads. AFS has no accounts, file listing, HTML pages or database.

**Treat a share URL as a secret.** Anyone with it can download the file. A single-use link expires on the first accepted GET, even if a chat preview makes the request or the connection breaks. Inspect links with HEAD.

[Try it locally](#try-it-locally) · [Share files](#share-files) · [Docker](#run-with-docker) · [Agent deployment](#deploy-afs-with-an-agent) · [Configuration](#configuration) · [Troubleshooting](#troubleshooting)

## Try it locally

From the repository root, use Go 1.25 or later on Linux or macOS. The example uses a Bash shell and binds only to loopback. `openssl` generates a temporary upload secret. Use your secret manager for a persistent deployment.

```bash
go build -o afs .
export AFS_TOKEN="$(openssl rand -hex 32)"
export AFS_URL=http://127.0.0.1:8080
export AFS_BASE_URL="$AFS_URL"
export AFS_ADDR=127.0.0.1:8080
export AFS_DATA_DIR="$(mktemp -d)"
./afs &
AFS_PID=$!
curl -fsS --retry 5 --retry-connrefused "$AFS_URL/"
```

Expect plain text with the upload command and this server's limits. Keep the same shell for the examples. `AFS_URL` is a client variable. `AFS_BASE_URL` tells the server which address to put in links. A localhost link only works on that host.

## Share files

### Upload and save the receipt

```bash
printf 'Hello from AFS\n' > example.txt
receipt=$(curl -fsS -H "Authorization: Bearer $AFS_TOKEN" \
  -F file=@example.txt "$AFS_URL/")
```

A successful upload returns `201` with three JSON fields. Here is an illustrative receipt, not a live link.

```json
{
  "url": "https://afs.example.com/7xK9mP2vQwT4nR8sYzAbCA",
  "revoke_token": "REDACTED",
  "expires_at": "2027-01-01T12:00:00Z"
}
```

Send only `url` and `expires_at` to the recipient. Save `revoke_token` privately if you might need to withdraw the file. AFS cannot recover lost links or tokens. The following commands use optional `jq` to extract values without printing the receipt. An agent can read JSON directly.

```bash
URL=$(jq -er .url <<<"$receipt")
REVOKE_TOKEN=$(jq -er .revoke_token <<<"$receipt")
```

To share a packaged app, replace `-F file=@example.txt` with `-F 'file=@./build/My App.apk'`. Upload exactly one file, including an empty file if needed. Pack multiple files into an archive first. Uploading the same file again creates an independent link.

### Inspect, download and revoke

```bash
curl -fsSI "$URL"
curl -fsS "$URL" -o received.txt
cmp example.txt received.txt
```

HEAD returns the size, suggested filename, `AFS-Once` and `AFS-Expires-At` without claiming the file. `cmp` prints nothing on success. Use a new output path to avoid overwriting a file. Browsers download an attachment. For standard shares, resume an interrupted transfer with `curl -fS -C - "$URL" -o received.txt` using the same partial file.

```bash
curl -fsS -X DELETE -H "Authorization: Bearer $REVOKE_TOKEN" "$URL"
curl -sSI "$URL"
```

DELETE returns `204` with no body. The next HEAD returns `404`. The upload secret cannot revoke a share. Revocation and expiry prevent new downloads but do not stop active transfers or erase copies.

### Send a single-use file

```bash
once_receipt=$(curl -fsS -H "Authorization: Bearer $AFS_TOKEN" \
  -F ttl=1h -F once=true -F file=@example.txt "$AFS_URL/")
ONCE_URL=$(jq -er .url <<<"$once_receipt")
curl -fsSI "$ONCE_URL"
```

Give `ONCE_URL` to the recipient through a channel without automatic previews. Only the recipient should run `curl -fsS "$ONCE_URL" -o received-once.txt`. A range request returns `416` without claiming the file. Do not retry a failed GET. Ask for a new share instead.

Stop the local tutorial process with `kill -TERM "$AFS_PID"` and `wait "$AFS_PID"`. Keep the data directory to reuse shares on restart.

## Run with Docker

Use a dedicated volume on one host. Stop any local AFS process on the same port first. Set `AFS_TOKEN` in the environment and replace the example origin with the public HTTPS address. For local testing, use `http://127.0.0.1:8080` instead.

```bash
docker build -t afs:local .
docker volume create afs-data
export AFS_BASE_URL=https://afs.example.com
docker run -d --name afs --restart unless-stopped --read-only \
  -p 127.0.0.1:8080:8080 -v afs-data:/data \
  -e AFS_TOKEN -e AFS_BASE_URL afs:local
curl -fsS --retry 5 --retry-connrefused http://127.0.0.1:8080/
```

The image runs as `65532:65532`. For a bind mount, grant that identity write access to the dedicated directory. Do not share it with another process. The scratch image has no shell. Run checks from the host. A root GET confirms HTTP availability, not disk writability. Verify uploads before routing traffic.

### Put AFS behind HTTPS

Point a dedicated hostname at the host. Terminate TLS at a trusted proxy. For example, put this location inside an existing Nginx HTTPS server block. Keep the backend private.

```nginx
location / {
    proxy_pass http://127.0.0.1:8080;
    client_max_body_size 310m;
    proxy_request_buffering off;
    proxy_buffering off;
    proxy_cache off;
    proxy_next_upstream off;
    proxy_read_timeout 31m;
    proxy_send_timeout 31m;
    access_log off;
}
```

Allow multipart overhead above the file limit. Preserve Authorization, Range and the request method. Disable retries, caching, link previews and URL capture across the entire chain. Redact request paths from error logs and tracing as well. Apply access controls and rate limits at the proxy. The service does not provide TLS or CORS.

## Deploy AFS with an agent

Give the deployment agent access to the intended host, a reviewed checkout, a dedicated volume and a secret reference. Do not paste the token into chat. Replace the placeholders in this prompt before sending it.

```text
Deploy AFS v1 from <reviewed revision> on <host> for https://<hostname>.
Read README.md and AGENTS.md. Inspect ports, proxy, disk and existing data
without changing them. Use Docker, a private loopback port and one persistent
volume. Inject AFS_TOKEN from <secret reference> without printing it. Keep
anonymous uploads off. Set AFS_BASE_URL to the external HTTPS origin.
Show the exact target, proposed changes and rollback plan before deploying.
Wait for my approval. Never delete or overwrite an existing data directory.
After approval, verify HTTPS, unauthenticated upload rejection and a small
round trip through the public origin. Compare downloaded bytes, revoke the
share and check 404. Test single use with HEAD, GET, GET (200, 200, 404).
Report the revision, health, limits and results without URLs or secrets.
```

For upgrades, keep the previous image and configuration. Stop the old instance before mounting the same volume in its replacement. Roll back by starting the previous image with the original configuration and volume. Never run two instances against one directory.

## Configure the AFS agent skill

Give the client agent [the AFS skill](skills/afs/SKILL.md). On the machine where the agent runs, create `~/.afsrc` with these two lines. Replace the placeholders locally. Use literal values without quotes, spaces around `=`, or `export`.

```ini
AFS_URL=https://afs.example.com
AFS_TOKEN=your-upload-token
```

Restrict access with `chmod 600 ~/.afsrc`. Omit `AFS_TOKEN` only for an explicitly anonymous deployment. Never commit this file or paste it into chat.

The skill checks `~/.afsrc` first, then `$XDG_CONFIG_HOME/.afsrc` (default `~/.config/.afsrc`). The first existing file supplies both settings. Only when neither file exists does it use environment variables. The server does not read `.afsrc`.

Ask the agent to upload a specific artifact and return the link and expiry. It needs no server access.

## Configuration

AFS reads the environment at startup. Restart to apply changes.

| Variable | Default | Meaning |
| --- | --- | --- |
| `AFS_ADDR` | `:8080` | HTTP listen address. Use loopback on a proxy host. |
| `AFS_BASE_URL` | `http://localhost:8080` | External link prefix. AFS ignores Host and forwarded headers. |
| `AFS_TOKEN` | Required | Shared upload secret without whitespace. |
| `AFS_ALLOW_ANONYMOUS` | `false` | `true` disables upload authentication even if a token is set. |
| `AFS_DATA_DIR` | `./data` or `/data` in Docker | Private local filesystem for `tmp`, `active` and `consumed`. |
| `AFS_MAX_FILE_SIZE` | `300MB` | Maximum file contents, excluding multipart overhead. |
| `AFS_MAX_STORAGE` | `10GB` | Total logical file bytes. Leave room for filesystem overhead. |
| `AFS_MAX_FILES` | `10000` | Includes pending uploads and files awaiting removal. |
| `AFS_DEFAULT_TTL` | `24h` | Lifetime from upload, never extended by downloads. |
| `AFS_MAX_TTL` | `168h` | Upper bound including the default. |

Sizes accept positive bytes or decimal `B`, `KB`, `MB`, `GB`. TTL accepts a positive integer and one unit from `s`, `m`, `h`, `d`. Use `90m`, not `1h30m`. The optional `once` field accepts only `true` and `false`. AFS rejects duplicate or unknown form fields. Expired shares stop working immediately. Cleanup runs at startup and every minute.

## Troubleshooting

Use `curl -sS -i` on a failed upload to inspect the HTTP status and JSON error privately. Do not log successful receipts. HEAD never returns a response body.

| Status | What to check |
| --- | --- |
| 400 | Send exactly one `file` in multipart form data. Check `ttl`, `once` and spelling. |
| 401 | Use the upload token for POST and the share's revoke token for DELETE. |
| 404 | Unknown, expired, revoked or consumed. Request a new link. |
| 413 | Check both the AFS file limit and the proxy body limit. |
| 416 | Check byte offsets. Single-use links do not support ranges. |
| 507 | Check the file count and byte quota. Wait for cleanup or revoke unneeded shares. |
| 500 | Check free disk space, directory ownership and service logs. |

If a recipient gets a localhost URL, correct `AFS_BASE_URL` and restart. If startup fails, check authentication settings and ensure the data directory contains only AFS data. Do not reset the volume to troubleshoot.

## Development

Run `gofmt -l .`, `go vet ./...`, `go test ./...`, `go test -race ./...` and `go build -o afs .`. Version tags such as `v1.0.0` trigger CI, GitHub Release binaries for Linux and macOS on amd64 and arm64, SHA-256 checksums and a Linux image at `ghcr.io/st01cs/afs:<tag>`.

See [contributor instructions](AGENTS.md), [design](docs/design.md), [glossary](GLOSSARY.md), [decisions](docs/adr/) and [acceptance plan](docs/delivery.md).
