# smsapi

A small REST API, written in Go, that sends SMS messages through the web
interface of a Huawei-based 5G router ("flybox" style CPE), using the
router's own SIM card instead of a paid SMS gateway.

## Supported hardware

Developed and tested against the **Huawei H153-381** 5G CPE, sold by
[Orange in Spain](https://ayuda.orange.es/dispositivos-y-routers/routers-de-internet-5g-y-4g/3288-flybox-5g-h153-381)
as the "Flybox 5G" and also available
[on Amazon](https://www.amazon.es/5G-CPE-5s-Diagn%C3%B3stico-visualizado/dp/B0DQDLHP42/).
Other Huawei LTE/5G routers that
expose the same web API — in particular the two-step challenge/response
login (`/api/user/challenge_login` + `/api/user/authentication_login`) —
are likely to work too, but have not been tested. Reports and patches for
other models are welcome.

> Note: routers using the older single-step `password_type=4` login (the
> one supported by libraries like `huawei-lte-api`) use a different
> authentication flow and are **not** supported by this client.

## How it works

The service logs in to the router's web API and calls the same endpoint
the router's own admin UI uses to send SMS (`/api/sms/send-sms`). It keeps
a session alive, rotates the CSRF tokens the router issues on every
response, and automatically re-authenticates once if the router reports an
expired session.

It exposes two endpoints:

| Method | Path      | Description                                  |
|--------|-----------|----------------------------------------------|
| `GET`  | `/health` | Health check, returns `{"status":"ok"}`      |
| `POST` | `/sms`    | Sends an SMS through the router              |

Interactive API documentation (Swagger UI) is served at `/docs`, and the
OpenAPI spec at `/openapi.yaml`.

> **Security note:** the API itself has no authentication. It is designed
> to run on a trusted LAN. Do not expose it directly to the internet; put
> it behind a reverse proxy with authentication if you need remote access.

## Installation

### Pre-built binaries

Download the archive for your platform from the
[Releases page](https://github.com/pmoncadaisla/huawei-flybox-sms-api/releases), extract it
and run the binary:

```sh
tar -xzf smsapi_<version>_linux_amd64.tar.gz   # .zip on Windows
export ROUTER_PASSWORD='your-router-admin-password'
./smsapi
```

The binary is fully self-contained (the OpenAPI spec is embedded), so no
extra files are needed.

### Docker

A minimal (scratch-based) multi-arch image is published to GitHub
Container Registry:

```sh
docker run -d --name smsapi \
  -p 8080:8080 \
  -e ROUTER_PASSWORD='your-router-admin-password' \
  ghcr.io/pmoncadaisla/huawei-flybox-sms-api:latest
```

Use `-e ROUTER_BASE_URL=...` if your router is not at the default address.

### From source

Requires Go 1.25+:

```sh
go install github.com/pmoncadaisla/huawei-flybox-sms-api/cmd/smsapi@latest
```

or clone the repo and `go build ./cmd/smsapi`.

## Configuration

All configuration is via environment variables:

| Variable            | Default               | Description                                    |
|---------------------|-----------------------|------------------------------------------------|
| `ROUTER_PASSWORD`   | — (**required**)      | Password of the router's admin user            |
| `ROUTER_BASE_URL`   | `http://192.168.10.1` | Base URL of the router's web interface         |
| `ROUTER_USERNAME`   | `admin`               | Router admin username                          |
| `LISTEN_ADDR`       | `:8080`               | Address/port the API listens on                |
| `OPENAPI_SPEC_PATH` | — (embedded spec)     | Optional path to an OpenAPI spec file to serve |

## Usage

Send an SMS:

```sh
curl -X POST http://localhost:8080/sms \
  -H "Content-Type: application/json" \
  -d '{"phone":"+34600000000","message":"Hello from the API"}'
```

Response:

```json
{"status":"sent"}
```

A `502` response means the router rejected the request (or the login
failed); the response body contains the router's error code.

## Running as a systemd service

Example unit file (`/etc/systemd/system/smsapi.service`):

```ini
[Unit]
Description=SMS REST API (Huawei router gateway)
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
DynamicUser=yes
Environment=GIN_MODE=release
Environment=ROUTER_PASSWORD=your-router-admin-password
ExecStart=/usr/local/bin/smsapi
Restart=on-failure
RestartSec=5

[Install]
WantedBy=multi-user.target
```

Then `sudo systemctl daemon-reload && sudo systemctl enable --now smsapi`.

## Troubleshooting

### The API returns 200 but the SMS never arrives

A `200 OK` means the router accepted and **queued** the message — the
actual radio transmission happens afterwards and can still fail. To check
the real delivery status, look at the outbox in the router's web UI, or
query `GET /api/sms/send-status` on the router directly.

If messages consistently fail with `SendFailCode` values in the `113xxx`
range (e.g. `113049`) — and sending manually from the router's own web UI
fails the same way — the problem is not this client: those codes come
from the modem/baseband, and usually indicate that your carrier has
outbound SMS (MO-SMS) disabled for that SIM/line, which is common on
data-only plans. Contact your carrier and ask explicitly whether
*sending* SMS (not just receiving) is enabled for the line.

### Login fails

- Double-check `ROUTER_USERNAME` / `ROUTER_PASSWORD` — they are the same
  credentials you use for the router's web admin page.
- Log out of the router's web UI: many Huawei routers only allow one
  admin session at a time.
- Verify `ROUTER_BASE_URL` is reachable from where the service runs.

## Development

See [docs/DEVELOPMENT.md](docs/DEVELOPMENT.md) for architecture notes
(including a description of the router's SCRAM-like login protocol), build
instructions and the release process.

## License

[MIT](LICENSE)
