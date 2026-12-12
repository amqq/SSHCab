# SSHCab overview

SSHCab is a self-hosted web panel for managing many servers over SSH. You
keep an inventory of servers, run commands, scripts, file uploads and
multi-step workflows on hundreds of them at once, open terminals in the
browser, and watch server resources. It is one Go binary with the admin
panel built in, and it needs no agent on the servers.

- **API:** [`api/`](api/README.md) (OpenAPI spec and Postman collection)
- **Startup configuration:** [`config.yaml`](config.yaml), the annotated reference
- **Install, build and security notes:** the [project README](../README.md)

## How it works

```
 Browser (admin panel)        Scripts / tools          Telegram
        │ HTTPS + WebSocket          │ API token            │ bot (long polling)
        └──────────────┬─────────────┴──────────────────────┘
                       ▼
              ┌──────────────────┐   SQLite: inventory, scripts, templates,
              │   SSHCab (Go)    │── history, settings, API token hashes
              │  Fiber HTTP API  │
              │  process engine  │── files_dir: library files
              └────────┬─────────┘
                       │ SSH / SFTP (SSHCab's own connections,
                       ▼  at most ssh.max_connections at a time)
                ┌──────────────┐
                │   servers    │  nothing installed; plain sshd
                └──────────────┘
```

- **SSHCab opens every SSH connection itself,** with the credentials stored
  in its database. Browsers never get server passwords or keys.
- **Everything goes through one HTTP API.** The panel, scripts using API
  tokens and the Telegram bot all use the same services, so validation,
  limits and history are the same everywhere.
- **Startup settings and runtime settings are separate.** `config.yaml`
  holds what needs a restart: listen address, TLS, admin login, database,
  storage paths, proxy trust, the SSH connection cap and logging.
  Everything else is in **Settings** in the panel and applies at once.
  Work that is already running keeps the values it started with.
- **Tech stack:** Go with Fiber v3, SQLite and the Otter cache on the
  backend. The panel is Svelte 5 with Vite, xterm.js for terminals and
  Svelte Flow for the template editor.

## Main concepts

| Term | Meaning |
|---|---|
| **Server** | A machine SSHCab manages: address, SSH user, password and/or private key, and facts read from it (hostname, location, OS, CPU, memory, disks). |
| **Group** | A set of servers. Each server is in exactly one group; one group is the default. |
| **Process** | One task run on many servers: commands, a script, a template or a file upload. It has a concurrency limit and an on-error rule. |
| **Target** | One server's part of a process, with its own status, exit code and output. |
| **Script** | A saved script body or single command, with optional commands before and after it and answers for interactive prompts. |
| **Template** | A saved workflow of steps (commands, scripts, uploads) with conditions that branch on an earlier step's output or exit code. |
| **Library** | Files uploaded to SSHCab, used by file uploads and templates. |

## Features

### Servers
- Add servers one by one or import a TXT list. SSHCab connects before
  adding a server and reads its hostname, ISP and location, and Server Info:
  OS, CPU, memory, disks and IP addresses.
- Password or private-key login. Keys can be OpenSSH, PEM or PuTTY
  (`.ppk`); PuTTY keys are stored in OpenSSH format. A default key in
  Settings is used for servers without their own key.
- Host keys are trusted on first use and checked on every later
  connection.
- The server list:
  - has a search box and sortable columns, and a copy button next to every IP;
  - lets you select servers and start a process on them, move them to
    another group or delete them.

### Processes
- **Runners:**
  - **Command Runner** runs commands in one shell per server and stops at
    the first failure.
  - **Script Runner** runs a saved script, with answers for `read` prompts
    sent in order or when a prompt pattern appears.
  - **File Uploader** sends a library file or an HTTP download over SFTP.
  - **Template Runner** runs a workflow of steps with branches.
- **Running on many servers:**
  - The concurrency limit caps how many servers run at a time.
  - Each process either continues with the remaining servers or stops after
    the first failure.
  - You can cancel a process, which also stops its remote processes.
- **Watching results:**
  - Output is live, and servers with identical output or errors are grouped.
  - History is kept with optional retention, and a process can be cloned.
- Processes left running by a restart are marked as failed when SSHCab
  starts.

### On a server's page
- **Live terminal:** an interactive shell in the browser, with
  copy and paste.
- **File manager:** browse, upload, download, rename, delete and create
  folders over SFTP.
- **Monitoring:** CPU, memory, network, load and disks, polled over SSH
  while the page is open.
- Completed and active operations on this server.

### Cluster Terminal
One shell per selected server. Keystrokes typed into a reference terminal
go to every attached terminal. SSHCab compares each command's exit code and
output with the reference and shows differences as warnings. Warnings never
stop anything.

### Telegram bot
A private chat bot with these features:
- runs scripts, templates, commands and file uploads after a confirmation;
- follows and cancels processes;
- checks servers, resets host keys and deletes servers;
- sends notifications about finished processes, restarts, logins and
  blocked IPs.

Only the Telegram user IDs you allow can use it.

### API and automation
Everything in the panel is available over the [HTTP API](api/README.md).
API tokens are created in **Settings → Security → API tokens** with a lifetime of 1 to
3650 days, and are sent as `Authorization: Bearer sshcab_…`.

### Backup and restore
**Settings → Backup & Restore** creates one encrypted archive with the
database and, if you choose, the library files. The page shows the
estimated size first, then asks for a password (at least 8 characters).
The password is not stored: a lost password means the backup cannot be
opened.

- The archive is gzip-compressed and encrypted with AES-256-GCM. The key is
  derived from the password with Argon2id. Only SSHCab can open it.
- Finished backups are listed in the **Library** with the other files, where
  they can be downloaded again or deleted. They are stored in
  `storage.backups_dir` and are never part of another backup.
- **Restore** takes a backup file and its password and **replaces** all
  data: servers, scripts, templates, process history, settings and API
  tokens. A backup with files also replaces the library files. After a
  backup without files, library entries whose file is not on disk are shown
  as missing.
- A restore is refused while processes run. SSHCab checks the whole file,
  then restarts itself and swaps the data in before it opens the database.
  The replaced data is kept in `<backups_dir>/.previous` until the next
  restore. The admin login lives in `config.yaml`, so it does not change,
  and you stay signed in.

### Panel
The panel has:
- a dashboard with inventory counts, open SSH connections and the SSHCab
  host's CPU, memory and network;
- a page for SSHCab's own JSON log;
- light and dark themes and a layout that works on phones.

Lists are not paginated.

## Security model

- **Admin access:**
  - **Panel:** one admin account, defined in `config.yaml`. Panel sessions
    use an `HttpOnly`, `SameSite=Strict` cookie. Every state-changing request
    also needs a custom header, which blocks cross-site requests.
  - **API tokens:** full admin access until they expire or are deleted.
    SSHCab stores only their SHA-256 hash. Tokens, backups and the
    "Connection details" view (which shows server passwords) are only
    available after a panel login.
- **Failed-request blocking:** repeated failed logins, rejected tokens and
  forbidden requests block the client IP (IPv6: its /64) for a while
  (Settings → Security). Requests rejected only for a missing CSRF header or
  a foreign origin are not counted, so another site cannot get the admin
  blocked.
- **Host keys:** with trust on first use, the first key a server presents is
  stored. If two first connections see different keys, the later one is
  refused.
- **Proxies:** client-IP headers are trusted only from the proxy or CDN
  ranges listed in `config.yaml`.
- **Stored secrets are not encrypted at rest.** This covers SSH passwords,
  keys, passphrases and the Telegram bot token, so protect the data
  directory. Backups made in the panel are encrypted with their password;
  `<backups_dir>/.previous` (data replaced by a restore) is not.
- **Backups** are created, downloaded and restored only after a panel
  login; API tokens cannot use them.
  - The API never returns private keys, the default key or the bot token.
  - Script input values are masked in output and never logged.
  - Keystrokes and terminal output are never logged.
- **Audit trail:** these actions are written to the application log:
  logins, process starts and cancellations, file manager actions, Cluster
  Terminal sessions, token changes, backups and restores, and Telegram
  actions.

## Data and files

| Where | What |
|---|---|
| `database.sqlite.path` | Inventory, scripts, templates, process history and output, settings, API token hashes. |
| `storage.files_dir` | Library files, under random names. |
| `storage.temp_dir` | Downloads for running uploads. It is emptied on startup. |
| `storage.backups_dir` | Encrypted backups, a restore being applied, and the data a restore replaced (`.previous`). |
| `logging.output` | SSHCab's JSON log, if it is a file. |
| On servers | Commands and scripts run from private temporary files under `$TMPDIR` or `/tmp`, removed when the run ends. Nothing stays installed. |

## Limits and performance

- Every SSH connection counts toward `ssh.max_connections`: processes,
  terminals, monitoring, the file manager and the Cluster Terminal. A
  connection waits when the cap is reached.
- A restore upload is limited by `server.body_limit` (2 GiB by default).
- Output is saved every few seconds while a process runs. It is cut at the
  output limit per server (Settings → Processes).
- Uploads and downloads are streamed, not buffered in memory.
