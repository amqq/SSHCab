# SSHCab

SSHCab is a self-hosted web panel for managing Linux servers over SSH. It needs no agent: nothing is installed on your servers. SSHCab connects with the SSH credentials you give it to run commands, scripts and templates on many servers at once, open browser terminals, transfer files and show live metrics.

It ships as a single binary with the admin panel built in and keeps its data in a local SQLite database.

## Features

- **Server inventory:** groups, single servers or TXT imports, a connection test when a server is added, ISP and location lookup, password or private-key login (OpenSSH, PEM or PuTTY keys), and host keys trusted on first use.
- **Processes:** run on many servers at once with a concurrency limit. A process can stop or continue after an error and can be cancelled. Each process has live output, grouped unique outputs and errors, and history.
  - **Command Runner:** shell commands, stopping at the first failure.
  - **Script Runner:** saved scripts with pre- and post-install commands and answers for interactive prompts.
  - **File Uploader:** send a file from the library or an HTTP URL over SFTP.
  - **Template Runner:** multi-step workflows with conditional branches, built in a visual flowchart editor.
- **Live terminal:** an interactive SSH terminal in the browser. Credentials never reach the browser.
- **Cluster terminal:** type once and the keystrokes go to every attached server. Differences in exit codes and output are reported.
- **File manager:** browse a server over SFTP, and upload, download, rename, delete and create folders.
- **Monitoring:** CPU, memory, network, load and disk usage of a server, read over SSH while you watch, plus the SSHCab host's own metrics on the dashboard.
- **Library:** files used by processes and templates, with where each one is used, and the encrypted backups.
- **Backup and restore:** the database, optionally with the library files, in one password-encrypted archive.
- **Telegram bot:** run tasks, follow processes and get notifications in a private chat.
- **HTTP API:** everything in the panel is available with API tokens. An OpenAPI spec and a Postman collection are in [`docs/api/`](docs/api/README.md).
- **Admin panel:** light and dark themes and a layout that works on phones.

## Screenshots

| | |
|---|---|
| ![Dashboard](screenshot/dashboard.png) Dashboard | ![Servers](screenshot/servers.png) Server inventory |
| ![Server information](screenshot/server-detail.png) Server information | ![Monitoring](screenshot/server-monitoring.png) Live monitoring |
| ![Live terminal](screenshot/live-terminal.png) Live terminal | ![Cluster terminal](screenshot/cluster-terminal.png) Cluster terminal |
| ![New process](screenshot/new-process.png) Starting a process | ![Process result](screenshot/process-detail.png) Process result |
| ![Template editor](screenshot/template-editor.png) Template editor | ![Library](screenshot/library.png) Library |
| ![Backup and restore](screenshot/settings-backup.png) Backup and restore | ![Dark theme](screenshot/servers-dark.png) Dark theme |

## Installation and Setup

Ready-made binaries are on the [GitHub Releases](https://github.com/amqq/SSHCab/releases) page. Each release has one binary per platform and `config.example.yaml`:

| Platform | File |
|---|---|
| Linux x86-64 / ARM64 | `sshcab_linux_amd64`, `sshcab_linux_arm64` |
| macOS Intel / Apple silicon | `sshcab_darwin_amd64`, `sshcab_darwin_arm64` |
| Windows x86-64 / ARM64 | `sshcab_windows_amd64.exe`, `sshcab_windows_arm64.exe` |

### Linux

```sh
sudo mkdir -p /opt/sshcab && cd /opt/sshcab
sudo curl -fLo sshcab https://github.com/amqq/SSHCab/releases/latest/download/sshcab_linux_amd64
sudo curl -fLo config.yaml https://github.com/amqq/SSHCab/releases/latest/download/config.example.yaml
sudo chmod 755 sshcab && sudo chmod 600 config.yaml
sudo nano config.yaml      # set auth.username and auth.password
sudo ./sshcab --config config.yaml
```

Open `http://<host>:8080` and sign in with the username and password from `config.yaml`. The database, library files, backups and log are created in `./data` next to `config.yaml`.

To run SSHCab as a service, create `/etc/systemd/system/sshcab.service`:

```ini
[Unit]
Description=SSHCab
After=network-online.target
Wants=network-online.target

[Service]
User=sshcab
WorkingDirectory=/opt/sshcab
ExecStart=/opt/sshcab/sshcab --config /opt/sshcab/config.yaml
Restart=on-failure

[Install]
WantedBy=multi-user.target
```

```sh
sudo useradd --system --home /opt/sshcab --shell /usr/sbin/nologin sshcab
sudo chown -R sshcab:sshcab /opt/sshcab
sudo systemctl daemon-reload && sudo systemctl enable --now sshcab
```

### macOS and Windows

Download the binary for your platform and `config.example.yaml` into one folder, rename the config to `config.yaml`, set `auth.username` and `auth.password`, then run `./sshcab --config config.yaml` (or `sshcab_windows_amd64.exe --config config.yaml` on Windows).

### First steps

1. Add servers under **Servers** with their SSH login, or import a TXT file (see [Notes](#notes)). A server is added only if SSHCab can connect to it.
2. Run commands, scripts or templates under **Processes → New process**.
3. Review **Settings**: SSH defaults, timeouts, concurrency, security limits and backups.

## Configuration

There are two kinds of options:

| Where | What | Applies |
|---|---|---|
| `config.yaml` | Listen address, TLS, admin login, proxy/CDN trust, database, storage paths, global SSH connection limit, logging | On restart |
| Panel → Settings | SSH defaults, timeouts, concurrency, rate limits, session lifetime, monitoring intervals, retention, Telegram, backups | Immediately |

Every `config.yaml` key is documented in [`docs/config.yaml`](docs/config.yaml), which is the same file as `config.example.yaml`. SSHCab refuses to start, with a clear message, if a key is missing, unknown or invalid. Relative paths are resolved from the folder that contains `config.yaml`.

Use TLS in production, either with `server.tls` or a TLS-terminating reverse proxy or CDN. Behind a proxy, set `cdn.enabled` and list the proxy's ranges in `cdn.trusted_ranges` so that SSHCab sees real client IPs.

## Build from Source

Requirements: Go 1.27+, Node.js 22+ and GNU Make 4+. The Makefile works on Linux, macOS and Windows. On Windows, install GNU Make (for example `winget install ezwinports.make`) and run `make` from PowerShell, cmd or Git Bash.

```sh
git clone https://github.com/amqq/SSHCab.git
cd SSHCab
make build                       # panel and binary: bin/sshcab
cp docs/config.yaml config.yaml  # then set auth.username and auth.password
./bin/sshcab --config config.yaml
```

| Command | Output |
|---|---|
| `make build` | Panel and binary for this machine: `bin/sshcab` (`bin\sshcab.exe` on Windows) |
| `make build-all` | Binaries for Linux, macOS and Windows on amd64 and arm64 in `bin/dist/`, named like the release files |
| `make build-linux-arm64` | One platform (any `OS-ARCH` pair from `go tool dist list`) |
| `make test` | Go tests with the race detector (`RACE=0` to turn it off) |
| `make lint` | golangci-lint and the panel's type check |
| `make help` | All targets |

Every binary includes the admin panel and needs no C compiler (`CGO_ENABLED=0`). For panel development, run `cd web && npm run dev`: it serves the panel on port 5173 and forwards `/api` to `127.0.0.1:8080`.

## Notes

- **Server requirements:** an SSH server and a POSIX shell (`bash`, or `sh` when bash is missing). Uploads and the file manager need SFTP. Monitoring and Server Info need Linux.
- **Secrets:** the admin password is stored in plain text in `config.yaml`, so keep it at `chmod 600`. SSH passwords, keys and the Telegram bot token are stored unencrypted in the database, so protect the `data` folder. Backups made in the panel are encrypted with their password, and a lost password cannot be recovered.
- **Access:** there is one admin account. API tokens have full admin access until they expire or are deleted. Tokens, backups and server passwords are only available after a panel login.
- **Blocking:** repeated failed logins and rejected tokens block the client IP for a while (Settings → Security).
- **HTTP URL downloads** in the File Uploader can reach any address the SSHCab host can reach, including internal ones. Only the admin can start them.
- **TXT import:** one server per line as `host,port,username,password,name`. Only `host` is required, empty fields use the defaults from the import dialog, `#` starts a comment, and a field that contains a comma is wrapped in double quotes:

  ```
  # host,port,username,password,name
  10.0.0.5
  10.0.0.6,2222
  10.0.0.7,,deploy,,web-3
  10.0.0.8,22,root,"pa,ss""word",db-1
  ```

- More detail on how SSHCab works, its security model and its limits is in [`docs/readme.md`](docs/readme.md).

## License

[MIT](LICENSE)
