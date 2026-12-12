# SSHCab API

Everything the admin panel does goes through this HTTP API, so anything you
can do in the panel can be scripted.

| File | What it is |
|---|---|
| [`openapi.yaml`](openapi.yaml) | OpenAPI 3.1 description of every endpoint: parameters, bodies, responses and errors. |
| [`sshcab.postman_collection.json`](sshcab.postman_collection.json) | Postman collection with a request for every HTTP endpoint and example bodies. |
| this file | Authentication, conventions, limits and the WebSocket protocols. |

All paths start with `/api`. Requests and responses are JSON (UTF-8) except
file uploads and downloads. Times are RFC 3339 in UTC.

## Quick start

1. In the panel, open **Settings → Security → API tokens**, create a token and copy it.
   It is shown only once.
2. Call the API with the token:

```sh
export SSHCAB=https://sshcab.example.com
export TOKEN=sshcab_xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx

# List servers
curl -s -H "Authorization: Bearer $TOKEN" "$SSHCAB/api/servers"

# Run two commands on every server of group 1
curl -s -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  -d '{"type":"command","group_ids":[1],"concurrency":10,"on_error":"continue",
       "command":{"commands":"uptime\nhostname"}}' \
  "$SSHCAB/api/processes"

# Follow it until it ends (replace 42 with the id from the answer above)
curl -s -H "Authorization: Bearer $TOKEN" "$SSHCAB/api/processes/42"
curl -s -H "Authorization: Bearer $TOKEN" "$SSHCAB/api/processes/42/targets"
```

### Postman

Import `sshcab.postman_collection.json`, then set the collection variables
`baseUrl` (your SSHCab address) and `token`. The **API tokens** folder works
only with a panel login: set `username` and `password`, run
**Auth → Log in to the panel** first, and Postman keeps the session cookie.

Postman (and most other tools) can also import `openapi.yaml` directly.

## Authentication

There are two ways to authenticate. Both act as the single admin account.

### API tokens (scripts and tools)

Send `Authorization: Bearer <token>` with every request.

- Tokens are created in **Settings → Security → API tokens** with a name and a lifetime
  of 1 to 3650 days. At most 100 tokens exist at a time.
- A token starts with `sshcab_` so it is easy to find in code and logs. SSHCab
  stores only its SHA-256 hash; the plain token is shown once, when it is
  created.
- A token has full admin access until it expires or is deleted. Deleting it
  takes effect at once.
- Tokens cannot list, create or delete tokens (403). This needs a panel login,
  so a leaked token cannot create tokens that outlive it.
- The token list shows when and from which IP each token was last used
  (updated at most once a minute).
- Token requests do not need the CSRF header, and token clients may open
  WebSockets from any origin.
- Rejected tokens count as failed requests (see [Rate limiting](#rate-limiting)).
- Creating a token is written to the application log and, if security alerts
  are on, sent to Telegram.

### Panel session (browsers)

`POST /api/auth/login` with `{"username": "...", "password": "..."}` (the
admin login from `config.yaml`) sets an `HttpOnly`, `SameSite=Strict`
session cookie named `sshcab_session` (`auth.session.cookie_name`). It is
`Secure` behind TLS. Sessions last `session_lifetime` (Settings → Security)
and end with `POST /api/auth/logout` or a restart.

With the cookie, every request other than GET/HEAD must send
`X-Requested-With: SSHCab`. When an `Origin` header is present it must match
the host. Requests that miss the header get 403. This blocks cross-site
requests.

`GET /api/auth/me` reports whether the cookie is logged in (always 200).
`GET /api/health` needs no authentication.

## Errors

Errors are JSON:

```json
{ "error": "please correct the highlighted fields", "fields": { "name": "must be 1-64 characters" } }
```

| Status | Meaning |
|---|---|
| 400 | Invalid input. `fields` maps input names to problems. |
| 401 | Not logged in, or an invalid or expired token. |
| 403 | Missing CSRF header, cross-origin request, or not allowed with a token. |
| 404 | No such record (also for an invalid id in the path). |
| 409 | Already exists (for example a file in the file manager without `overwrite=1`). |
| 413 | Body too large. |
| 422 | Valid input, but the action failed: SSH connection errors, a running process, a file still in use. |
| 426 | A WebSocket endpoint was called without a WebSocket upgrade. |
| 429 | The client IP is blocked; see `Retry-After`. |
| 500 | Unexpected error; details are in SSHCab's log. |
| 503 | A backup is being restored. Changes are refused until SSHCab has restarted; see `Retry-After`. |

## Rate limiting

These requests count as failures per client IP:

- failed logins;
- rejected API tokens;
- every 403, except a missing CSRF header or a cross-origin request. Any web
  page can make a browser send those, so they must not block the admin.

Failures from IPv6 clients are counted per /64 network.

After `failed_requests_limit` failures within `failed_requests_window`, the
IP is blocked for `block_duration` (Settings → Security; defaults 5, 1 minute
and 15 minutes). A blocked client gets 429 with `Retry-After`. A plain 401
for a missing or expired session is not counted.

Behind a proxy or CDN, the client IP comes from the headers configured in
`cdn` in `config.yaml`.

## Limits

- JSON bodies: at most 16 MiB.
- File uploads (`POST /api/files` and `POST /api/servers/{id}/fs/upload`):
  the body is the raw file, at most `server.body_limit` (2 GiB by default).
- Lists are not paginated, except `GET /api/logs`. The log returns pages of up
  to 2000 entries, newest first; pass `next` back as `before` for the next
  page.
- Bulk server delete and move: up to 10,000 ids per request. Bulk process
  delete: up to 1000.
- Every SSH connection SSHCab opens counts toward `ssh.max_connections`.

## Conventions

- **Durations** are Go duration strings: `30s`, `5m`, `2h`. `0s` turns a
  setting off where that is allowed.
- **Sizes** are strings with a unit, such as `64KiB` or `2GiB`. A plain number
  of bytes is also accepted.
- **Secrets are write-only.** Settings never return `default_private_key`,
  `default_key_passphrase` or `telegram_bot_token`; the `*_set` fields say
  whether they are stored. Server private keys are never returned.
  `GET /api/servers/{id}/credentials` returns the password, and only to a
  panel login (API tokens get 403).
- **Private keys** may be OpenSSH, PEM or PuTTY (`.ppk`). PuTTY keys are
  stored in OpenSSH format.
- **`PUT /api/servers/{id}` replaces** the editable fields; send all of them.
  `PUT /api/settings` is partial: send only what changes.
- **Process configs** in `GET /api/processes/{id}` mask script input values.
  Their `step_timeout` and `inactivity_timeout` are in nanoseconds.

## WebSockets

The live views use WebSockets: the live terminal, monitoring, the Cluster
Terminal and process streams. They take the same authentication as HTTP:

- **Browsers** use the session cookie and must connect from the panel's own
  origin.
- **Token clients** send `Authorization: Bearer <token>` in the upgrade
  request.

SSHCab sends a ping every 30 seconds and closes a connection that answers
neither messages nor pings for 70 seconds. Frames from the client are limited
to 1 MiB.

### Live terminal: `GET /api/servers/{id}/terminal?cols=120&rows=32`

An interactive login shell with a PTY.

| Direction | Frame | Content |
|---|---|---|
| client → server | binary | Keystrokes (sent to the shell as-is). |
| client → server | text | `{"type":"resize","cols":100,"rows":30}` |
| server → client | binary | Terminal output. |
| server → client | text | `{"type":"ready","message":"Connected to web-1 (10.0.0.5)"}` once connected. |
| server → client | text | `{"type":"error","message":"SSH connection failed: …"}` |
| server → client | text | `{"type":"closed","message":"The shell exited"}` (also: connection lost, idle timeout). |

The session closes after `terminal_idle_timeout` without input.

### Monitoring: `GET /api/servers/{id}/monitor`

The server sends a sample every `monitoring_interval`:

```json
{"type":"sample","sample":{"at":"…","cpu_percent":12.5,"cpus":4,"memory_total":8254066688,
 "memory_used":2147483648,"memory_percent":26,"swap_total":0,"swap_used":0,"load1":0.4,"load5":0.3,
 "load15":0.2,"processes":143,"uptime_seconds":86400,"net_rx_bps":1024,"net_tx_bps":2048,
 "net_rx_total":123456,"net_tx_total":654321,"disks":[{"mount":"/","device":"/dev/sda1",
 "total":53687091200,"used":21474836480,"percent":40}]}}
```

On failure it sends `{"type":"error","message":"…"}` and closes. Monitoring
needs Linux with `/proc`.

### Process stream: `GET /api/processes/{id}/stream?target={tid}`

1. The server first sends `{"type":"snapshot","process":{…},"targets":[…]}`.
2. With `target`, the output that server has produced so far follows.
3. Then live events arrive until `{"type":"end"}`:
   - `{"type":"process","process":{…}}` for progress;
   - `{"type":"target","target":{…}}` when a server's state changes;
   - `{"type":"output","target_id":7,"stream":"stdout","data":"…"}`, only for `target`.
4. An unknown process gives `{"type":"error","error":"process not found"}`.

A finished process sends its snapshot and output, then `end`. A client that
reads too slowly gets `{"type":"lagged"}` and is disconnected: the process is
still running, so reconnect. After a reconnect the server sends a new
snapshot, so clients can replace their state.

### Cluster Terminal: `GET /api/cluster/ws`

One shell per server. Keystrokes typed for the reference terminal go to
every attached terminal.

**Starting.** The first text frame, sent within a minute, is
`{"type":"start","server_ids":[1,2,3],"reference_id":1,"cols":120,"rows":32}`.
To reattach to a running session, connect with `?resume=<session id>`. The
session stays alive for 60 seconds after a disconnect, and only the same
login or token can resume it.

**Client → server text frames** (`type` and the fields it uses):

| type | Fields | Effect |
|---|---|---|
| `add` | `server_ids` | Open terminals on more servers. |
| `remove` | `id` | Close a terminal (the server stays in the inventory). |
| `attach` | `id`, `on` | Attach or detach a terminal. |
| `reference` | `id` | Make it the reference. |
| `watch` | `id` | Stream that terminal's output too (0 stops). |
| `resize` | `cols`, `rows` | Resize every terminal. |
| `reconnect` | `id` | Reopen a terminal whose shell ended. |
| `clear_warnings` | none | Clear the difference warnings. |
| `close_all` | none | Close every terminal and end the session. |

**Binary frames, both directions.** A 4-byte big-endian server id, then
the data.

- **Client to server:** id 0 means the reference and every attached terminal,
  and another id means only that server. The data is keystrokes.
- **Server to client:** the output of the reference or watched terminal.

**Server → client text frames:**

| type | Content |
|---|---|
| `session` | `id` of the session (for `resume`). |
| `state` | The reference id, size, and every terminal: id, name, host, state, attached, comparison status, warning count. |
| `size` | `cols` and `rows`. |
| `reset` | `id` and `role`: output of that terminal is replayed from the start next. |
| `previews` | The last lines of each terminal. |
| `warnings` / `warning` | All warnings, or one new one. Each has `kind` (`error`, `exit` or `output`), message, command, exit codes and output excerpts. |
| `error` | `message` about a request. |
| `closed` | `reason`; the session ended. |
